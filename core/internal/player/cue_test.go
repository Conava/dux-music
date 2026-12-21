package player

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// cueResolver has b unavailable or failing its lookup.
type cueResolver struct {
	pathResolver
	down bool
	err  error
}

func (r cueResolver) Skip(ref source.Ref) bool  { return r.down && ref.ID == "b" }
func (r cueResolver) Failed(source.Ref, func()) {}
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
	for _, backend := range []string{BackendMPV, BackendBuiltin} {
		for _, tt := range tests {
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				bin, err := exec.LookPath("mpv")
				if backend == BackendMPV && err != nil {
					t.Skip("mpv not installed")
				}
				useNull(t)
				errs := make(chan any, 8)
				cfg := Config{Binary: bin, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(t.TempDir(), "mpv.sock"),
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
				require.Eventually(t, settled, 5*time.Second, 5*time.Millisecond)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				assert.Equal(t, wantIndex, st.Index)
				assert.InDelta(t, wantPos, st.Position, 1)
				assert.Empty(t, errs)
			})
		}
	}
}
