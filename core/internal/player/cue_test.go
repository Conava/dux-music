package player

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// cueResolver has b unavailable or failing its lookup.
type cueResolver struct {
	pathResolver
	down bool
	err  error
}

func (r cueResolver) Skip(ref source.Ref) bool       { return r.down && ref.ID == "b" }
func (r cueResolver) Failed(source.Ref, func()) bool { return false }
func (r cueResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if r.err != nil && ref.ID == "b" {
		return Stream{}, r.err
	}
	return r.pathResolver.Stream(ctx, ref)
}

// Cue restores the current track paused. One that can't load leaves the queue
// and the position alone and tells the user nothing, on either backend.
func TestCueNeverMovesTheQueue(t *testing.T) {
	dir := t.TempDir()
	good, missing := filepath.Join(dir, "a.wav"), filepath.Join(dir, "missing.wav")
	writeWAV(t, good, 30)
	files := func(b string) pathResolver { return pathResolver{"a": good, "b": b, "c": good} }
	tests := []struct {
		name  string
		res   cueResolver
		empty bool
		play  bool
		want  State
	}{
		{name: "loads", res: cueResolver{pathResolver: files(good)}, want: StatePaused},
		{name: "unavailable library", res: cueResolver{pathResolver: files(good), down: true}, want: StateStopped},
		{name: "failing lookup", res: cueResolver{pathResolver: files(good), err: source.ErrAgeRestricted}, want: StateStopped},
		{name: "file that won't open", res: cueResolver{pathResolver: files(missing)}, want: StateStopped},
		{name: "empty queue", empty: true, want: StateStopped},
		{name: "something already loaded", res: cueResolver{pathResolver: files(good)}, play: true, want: StatePlaying},
	}
	useNull(t)
	for _, backend := range []string{BackendMPV, BackendBuiltin} {
		for _, tt := range tests {
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				check := func(t *testing.T) {
					bin, err := exec.LookPath("mpv")
					if backend == BackendMPV && err != nil {
						t.Skip("mpv not installed")
					}
					errs := make(chan any, 8)
					cfg := Config{Binary: bin, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
						Resolver: tt.res, Options: DefaultOptions(), Publish: func(topic string, data any) {
							if topic == TopicError {
								errs <- data
							}
						}}
					if backend == BackendBuiltin {
						cfg.Backend = BackendBuiltin
					}
					p := New(cfg)
					wantIndex, wantPos := p.queue.Index(), 0.0
					if !tt.empty {
						p.queue.Replace(tracks("a", "b", "c"), 1, Origin{})
						p.pos, wantIndex, wantPos = 12, 1, 12
					}
					ctx := run(t, context.Background(), p)
					if tt.play {
						require.NoError(t, p.Resume(ctx))
					}
					err = p.Cue(ctx)
					assert.Equal(t, tt.res.down, err != nil, "%v", err)

					settled := func() bool {
						var ok bool
						_ = p.do(ctx, func(context.Context) error { ok = p.loading == nil && (p.loaded || !p.active); return nil })
						return ok
					}
					require.Eventually(t, settled, testenv.Wait, 5*time.Millisecond)
					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, tt.want, st.State)
					assert.Equal(t, wantIndex, st.Index)
					assert.InDelta(t, wantPos, st.Position, 1)
					assert.Empty(t, errs)
				}
				if backend == BackendBuiltin {
					synctest.Test(t, check)
					return
				}
				t.Parallel()
				check(t)
			})
		}
	}
}

// A backend goes on to the lined-up track by itself when the cued one won't
// open. What it reports of that track before it is stopped doesn't count.
func TestCueKeepsThePositionWhenTheBackendMovesOn(t *testing.T) {
	p := New(Config{Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), Resolver: pathResolver{"a": "/a.wav", "b": "/b.wav"}})
	useFake(p, func(c net.Conn) {
		enc := json.NewEncoder(c)
		entry := 0
		for req := range fakeRequests(c) {
			reply := map[string]any{"request_id": req.RequestID, "error": "success"}
			if req.Command[0] == "loadfile" {
				entry++
				reply["data"] = map[string]int{"playlist_entry_id": entry}
			}
			_ = enc.Encode(reply)
			if entry != 2 || req.Command[0] != "loadfile" {
				continue
			}
			for _, event := range []map[string]any{
				{"event": "end-file", "playlist_entry_id": 1, "reason": "error", "file_error": "loading failed"},
				{"event": "start-file", "playlist_entry_id": 2},
				{"event": "file-loaded"},
				{"event": "property-change", "name": "time-pos", "data": 0},
			} {
				_ = enc.Encode(event)
			}
		}
	})
	p.queue.Replace(tracks("a", "b"), 0, Origin{})
	p.pos = 12
	ctx := run(t, context.Background(), p)
	require.NoError(t, p.Cue(ctx))

	status := func() Status {
		st, err := p.Status(ctx)
		require.NoError(t, err)
		return st
	}
	require.Eventually(t, func() bool { return status().State == StateStopped }, testenv.Wait, time.Millisecond)
	// The events that came before the stop was answered are read by now.
	st := status()
	assert.Equal(t, 0, st.Index)
	assert.Equal(t, 12.0, st.Position)
}

// A new backend (another output, the equalizer) that replaces the one Cue used
// while the stream is still looked up loads the track paused as well.
func TestCueStaysPausedOnANewBackend(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, file, 30)
	useNull(t)
	for _, backend := range []string{BackendMPV, BackendBuiltin} {
		t.Run(backend, func(t *testing.T) {
			check := func(t *testing.T) {
				bin, err := exec.LookPath("mpv")
				if backend == BackendMPV && err != nil {
					t.Skip("mpv not installed")
				}
				res := newGate(pathResolver{"a": file}, "a")
				cfg := Config{Binary: bin, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
					Resolver: res, Options: DefaultOptions()}
				if backend == BackendBuiltin {
					cfg.Backend = BackendBuiltin
				}
				p := New(cfg)
				p.queue.Replace(tracks("a"), 0, Origin{})
				p.pos = 12
				ctx := run(t, context.Background(), p)
				require.NoError(t, p.Cue(ctx))
				require.NoError(t, p.SetAudioOutput(ctx, "auto", []string{"PIPEWIRE_PROPS={}"}))
				close(res.release)

				prop := func(name string) string {
					var out string
					require.NoError(t, p.do(ctx, func(ctx context.Context) error {
						data, _ := p.cmd(ctx, "get_property", name)
						out = string(data)
						return nil
					}))
					return out
				}
				require.Eventually(t, func() bool { return strings.HasPrefix(prop("time-pos"), "12") }, testenv.Wait, 20*time.Millisecond)
				assert.Equal(t, "true", prop("pause"))
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StatePaused, st.State)
				require.NoError(t, p.Resume(ctx))
				assert.Equal(t, "false", prop("pause"))
			}
			if backend == BackendBuiltin {
				synctest.Test(t, check)
				return
			}
			t.Parallel()
			check(t)
		})
	}
}
