package player

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// seekStep is one step of a seek sequence: a seek to a position, by an
// offset, or a pause between seeks.
type seekStep struct {
	to, by float64
	wait   time.Duration
}

// positionLog keeps every position the player published, with when.
type positionLog struct {
	mu  sync.Mutex
	at  []time.Time
	pos []float64
}

func (l *positionLog) publish(topic string, data any) {
	var pos float64
	switch topic {
	case TopicPosition:
		pos = data.(Position).Position
	case TopicStatus:
		pos = data.(Status).Position
	default:
		return
	}
	l.mu.Lock()
	l.at, l.pos = append(l.at, time.Now()), append(l.pos, pos)
	l.mu.Unlock()
}

func (l *positionLog) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pos)
}

// Every backend merges seeks queued before it runs them and reports the
// position its own way. The same seek sequences through each must show the
// target at once, never a position from before the last seek, and then
// follow playback from the target instead of freezing.
func TestSeeksLandOnEveryBackend(t *testing.T) {
	old := seekLost
	seekLost = 400 * time.Millisecond
	t.Cleanup(func() { seekLost = old })
	useNull(t)

	dir := t.TempDir()
	wav := filepath.Join(dir, "a.wav")
	writeWAV(t, wav, fakeDuration)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unseekable.wav" {
			// Without ranges the stream can't seek.
			data, _ := os.ReadFile(wav)
			_, _ = w.Write(data)
			return
		}
		http.ServeFile(w, r, wav)
	}))
	t.Cleanup(srv.Close)

	backends := map[string]Config{
		"fake mpv": {},
		"builtin":  {Backend: BackendBuiltin},
	}
	if bin, err := exec.LookPath("mpv"); err == nil {
		backends["mpv"] = Config{Binary: bin, ExtraArgs: []string{"--ao=null"}}
	}
	tests := []struct {
		name       string
		steps      []seekStep
		unseekable bool
	}{
		{name: "absolute", steps: []seekStep{{to: 20}}},
		{name: "relative", steps: []seekStep{{by: 5}, {by: 5}}},
		{name: "back", steps: []seekStep{{to: 30}, {by: -10}}},
		{name: "mixed", steps: []seekStep{{to: 20}, {by: -5}, {to: 40}, {by: 3}}},
		{name: "near", steps: []seekStep{{by: 0.4}, {to: 30}}},
		{name: "near, then far", steps: []seekStep{{by: 0.4}, {wait: 20 * time.Millisecond}, {to: 30}}},
		{name: "near, then far later", steps: []seekStep{{by: 0.4}, {wait: 40 * time.Millisecond}, {to: 30}}},
		{name: "merged", steps: []seekStep{{to: 10}, {to: 20}, {to: 30}, {to: 40}}},
		{name: "spaced", steps: []seekStep{{to: 20}, {wait: 60 * time.Millisecond}, {to: 30}, {wait: 20 * time.Millisecond}, {by: -10}}},
		{name: "unseekable", steps: []seekStep{{to: 20}, {by: 5}}, unseekable: true},
	}
	for backend, base := range backends {
		for _, tt := range tests {
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				check := func(t *testing.T) {
					file := "a.wav"
					if tt.unseekable {
						file = "unseekable.wav"
					}
					cfg := base
					seen := &positionLog{}
					cfg.Socket = filepath.Join(testenv.SocketDir(t), "mpv.sock")
					cfg.Resolver = pathResolver{"a": srv.URL + "/" + file}
					cfg.Publish = seen.publish
					p := New(cfg)
					if backend == "fake mpv" {
						useFake(p, playingMPV(""))
					}
					ctx, cancel := context.WithCancel(context.Background())
					t.Cleanup(cancel)
					run(t, ctx, p)
					require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a", Duration: fakeDuration}}, 0, Origin{Kind: "track"}))
					require.Eventually(t, func() bool {
						st, _ := p.Status(ctx)
						return st.State == StatePlaying && st.Position > 0.2
					}, testenv.Wait, 10*time.Millisecond, "playback didn't start")

					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, !tt.unseekable, st.Seekable, "the status's seekable")
					want := st.Position
					for _, s := range tt.steps {
						var err error
						switch {
						case s.wait > 0:
							time.Sleep(s.wait)
							want += s.wait.Seconds()
						case s.by != 0:
							err = p.Seek(ctx, s.by, true)
							want = max(want+s.by, 0)
						default:
							err = p.Seek(ctx, s.to, false)
							want = s.to
						}
						if !tt.unseekable {
							require.NoError(t, err)
						}
					}
					mark, since := seen.len(), time.Now()
					st, err = p.Status(ctx)
					require.NoError(t, err)
					target := st.Position
					if tt.unseekable {
						// Whether the seek landed or was dropped, playback goes on.
						require.Eventually(t, func() bool {
							st, _ := p.Status(ctx)
							return math.Abs(st.Position-target) > 0.5
						}, testenv.Wait, 10*time.Millisecond, "the position froze at %.2f", target)
						return
					}
					assert.InDelta(t, want, target, 0.3, "the target")
					require.Eventually(t, func() bool {
						st, _ := p.Status(ctx)
						return st.Position > target+0.5
					}, testenv.Wait, 10*time.Millisecond, "the position froze at the target %.2f", target)

					seen.mu.Lock()
					defer seen.mu.Unlock()
					for i := mark; i < len(seen.pos); i++ {
						top := target + seen.at[i].Sub(since).Seconds() + 0.5
						assert.True(t, seen.pos[i] >= target-0.3 && seen.pos[i] <= top,
							fmt.Sprintf("showed %.2f after seeking to %.2f", seen.pos[i], target))
					}
				}
				// The fake needs no network, so it can run on the fake clock.
				if backend == "fake mpv" {
					synctest.Test(t, check)
					return
				}
				check(t)
			})
		}
	}
}
