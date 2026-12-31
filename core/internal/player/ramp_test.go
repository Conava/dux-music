package player

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type rampRig struct{ *glideRig }

func newRampRig(t *testing.T, fade bool, step time.Duration) rampRig {
	t.Helper()
	old := rampStep
	rampStep = step
	t.Cleanup(func() { rampStep = old })
	r := rampRig{newGlideRig(t, time.Hour)}
	o := DefaultOptions()
	o.FadePause = fade
	require.NoError(t, r.p.Configure(r.ctx, o))
	r.play(t, "a", "b")
	require.NoError(t, r.p.SetVolume(r.ctx, 70, false))
	return r
}

// trace is what reached mpv about pausing and the gain: numbers, "pause" and
// "play".
func (r rampRig) trace() []any {
	var out []any
	for _, c := range r.commands() {
		if len(c) != 3 || c[0] != "set_property" {
			continue
		}
		switch c[1] {
		case "volume-gain":
			out = append(out, c[2])
		case "pause":
			out = append(out, map[any]string{true: "pause", false: "play"}[c[2]])
		}
	}
	return out
}

func (r rampRig) state(t *testing.T) Status {
	t.Helper()
	st, err := r.p.Status(r.ctx)
	require.NoError(t, err)
	return st
}

// settled waits until no fade runs and returns the trace, the play that loaded
// the track left out.
func (r rampRig) settled(t *testing.T, skip int) []any {
	t.Helper()
	require.Eventually(t, func() bool {
		var idle bool
		_ = r.p.do(r.ctx, func(context.Context) error { idle = r.p.rampDir == 0 && r.p.sleepTimer == nil; return nil })
		return idle
	}, testenv.Wait, 5*time.Millisecond)
	return r.trace()[skip:]
}

func gains(trace []any) (out []float64) {
	for _, v := range trace {
		if g, ok := v.(float64); ok {
			out = append(out, g)
		}
	}
	return out
}

func TestPauseFade(t *testing.T) {
	t.Run("off by default", func(t *testing.T) {
		r := newRampRig(t, false, time.Millisecond)
		n := len(r.trace())
		require.NoError(t, r.p.Pause(r.ctx))
		require.NoError(t, r.p.Toggle(r.ctx))
		assert.Equal(t, []any{"pause", "play"}, r.settled(t, n))
	})

	t.Run("pause fades out, then pauses", func(t *testing.T) {
		r := newRampRig(t, true, 2*time.Millisecond)
		n := len(r.trace())
		require.NoError(t, r.p.Pause(r.ctx))
		assert.Equal(t, StatePaused, r.state(t).State, "paused at once for every client")
		got := r.settled(t, n)
		require.Greater(t, len(got), 4)
		assert.Equal(t, []any{"pause", 0.0}, got[len(got)-2:])
		down := gains(got[:len(got)-2])
		assert.IsDecreasing(t, down)
		assert.Equal(t, 70.0, r.state(t).Volume, "the saved volume stays")
	})

	t.Run("resume fades in from the bottom", func(t *testing.T) {
		r := newRampRig(t, true, 2*time.Millisecond)
		require.NoError(t, r.p.Pause(r.ctx))
		n := len(r.trace()) + 0
		r.settled(t, 0)
		n = len(r.trace())
		require.NoError(t, r.p.Resume(r.ctx))
		got := r.settled(t, n)
		require.Greater(t, len(got), 3)
		assert.Equal(t, []any{rampFloor, "play"}, got[:2])
		assert.IsIncreasing(t, gains(got))
		assert.Equal(t, 0.0, got[len(got)-1])
		assert.Equal(t, StatePlaying, r.state(t).State)
	})

	// each act comes while the fade out runs
	for _, tc := range []struct {
		name  string
		act   func(ctx context.Context, p *Player) error
		want  State
		index int
		pos   float64
	}{
		{"second press plays on", func(ctx context.Context, p *Player) error { return p.Toggle(ctx) }, StatePlaying, 0, -1},
		{"seek pauses there", func(ctx context.Context, p *Player) error { return p.Seek(ctx, 30, false) }, StatePaused, 0, 30},
		{"skip pauses on the next", func(ctx context.Context, p *Player) error { return p.Next(ctx) }, StatePaused, 1, -1},
		{"stop", func(ctx context.Context, p *Player) error { return p.Stop(ctx) }, StateStopped, 0, -1},
		{"pause again changes nothing", func(ctx context.Context, p *Player) error { return p.Pause(ctx) }, StatePaused, 0, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRampRig(t, true, 20*time.Millisecond)
			require.NoError(t, r.p.Pause(r.ctx))
			require.Eventually(t, func() bool { return len(gains(r.trace())) > 1 }, testenv.Wait, time.Millisecond)
			require.NoError(t, tc.act(r.ctx, r.p))
			got := r.settled(t, 0)
			require.Eventually(t, func() bool { return r.state(t).State == tc.want }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, tc.index, r.state(t).Index)
			if tc.pos >= 0 {
				require.Eventually(t, func() bool { return r.state(t).Position == tc.pos }, testenv.Wait, 5*time.Millisecond)
			}
			g := gains(got)
			assert.Equal(t, 0.0, g[len(g)-1], "full level is left behind")
		})
	}
}

func TestSleepTimerFades(t *testing.T) {
	old := sleepStep
	sleepStep = 50 * time.Millisecond
	t.Cleanup(func() { sleepStep = old })

	t.Run("fades over the last stretch, pauses, restores", func(t *testing.T) {
		r := newRampRig(t, false, time.Millisecond)
		n := len(r.trace())
		require.NoError(t, r.p.SetSleep(r.ctx, SleepTimer, 2*time.Second))
		got := r.settled(t, n)
		require.Greater(t, len(got), 4)
		assert.Equal(t, []any{"pause", 0.0}, got[len(got)-2:])
		assert.IsDecreasing(t, gains(got[:len(got)-2]))
		assert.Equal(t, 70.0, r.state(t).Volume)
	})

	t.Run("a cancelled timer gives the level back", func(t *testing.T) {
		r := newRampRig(t, false, time.Millisecond)
		require.NoError(t, r.p.SetSleep(r.ctx, SleepTimer, 3*time.Second))
		require.Eventually(t, func() bool { return len(gains(r.trace())) > 0 }, testenv.Wait, 5*time.Millisecond)
		require.NoError(t, r.p.SetSleep(r.ctx, SleepOff, 0))
		g := gains(r.settled(t, 0))
		assert.Equal(t, 0.0, g[len(g)-1])
		assert.NotContains(t, r.trace(), "pause")
	})
}

// Both real backends take the gain, pause at the end of the fade and play on.
func TestPauseFadeOnTheBackends(t *testing.T) {
	mpv, mpvErr := exec.LookPath("mpv")
	for _, backend := range []string{"mpv", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			bin := mpv
			switch {
			case backend == "builtin":
				useNull(t)
				bin = filepath.Join(t.TempDir(), "no-mpv")
			case mpvErr != nil:
				t.Skip("mpv not installed")
			}
			dir := t.TempDir()
			res := pathResolver{"a": filepath.Join(dir, "a.wav")}
			writeWAV(t, res["a"], 30)
			opts := DefaultOptions()
			opts.FadePause = true
			p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: opts})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			run(t, ctx, p)
			require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{Kind: "adhoc"}))
			playing := func() bool {
				var ok bool
				_ = p.do(ctx, func(context.Context) error { ok = p.loaded && !p.paused && p.rampDir == 0; return nil })
				return ok
			}
			require.Eventually(t, playing, testenv.Wait, 10*time.Millisecond)
			gain := func() (v float64) {
				require.NoError(t, p.do(ctx, func(ctx context.Context) error {
					data, err := p.cmd(ctx, "get_property", "volume-gain")
					if err == nil {
						err = json.Unmarshal(data, &v)
					}
					return err
				}))
				return v
			}
			require.NoError(t, p.Pause(ctx))
			require.Eventually(t, func() bool {
				var done bool
				_ = p.do(ctx, func(context.Context) error { done = p.paused && p.rampDir == 0; return nil })
				return done
			}, testenv.Wait, 10*time.Millisecond)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.True(t, st.CanFade)
			assert.Equal(t, StatePaused, st.State)
			assert.Equal(t, 0.0, gain())
			require.NoError(t, p.Resume(ctx))
			require.Eventually(t, playing, testenv.Wait, 10*time.Millisecond)
			assert.Equal(t, 0.0, gain())
		})
	}
}

func TestOnlyAMissingPropertyEndsFading(t *testing.T) {
	t.Run("an mpv started mid-fade joins it", func(t *testing.T) {
		r := newRampRig(t, false, time.Millisecond)
		var got []prop
		require.NoError(t, r.p.do(r.ctx, func(context.Context) error {
			r.p.sleepDB = -12
			got = r.p.optionProps()
			r.p.sleepDB = 0
			return nil
		}))
		assert.Contains(t, got, prop{propGain, -12.0})
	})
	for _, tc := range []struct {
		name, reply string
		canFade     bool
	}{
		{"one failed write", "error running command", true},
		{"mpv has no volume-gain", "property not found", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRampRig(t, true, time.Millisecond)
			t.Cleanup(func() { gainError.Store("") })
			gainError.Store(tc.reply)
			require.NoError(t, r.p.do(r.ctx, func(ctx context.Context) error {
				r.p.rampDB = -8
				r.p.writeVolumeGain(ctx)
				r.p.rampDB = 0
				r.p.writeVolumeGain(ctx)
				return nil
			}))
			assert.Equal(t, []float64{-8, 0}, gains(r.trace()), "the way back is always tried")
			assert.Equal(t, tc.canFade, r.state(t).CanFade)
		})
	}
}

func TestAPauseAtTheEndOfATrackHolds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		halt    func(p *Player)
		playing bool
	}{
		{"playing", func(*Player) {}, true},
		{"paused", func(p *Player) { p.paused = true }, false},
		{"fading out", func(p *Player) { p.rampDir = -1 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRampRig(t, true, time.Hour)
			require.NoError(t, r.p.do(r.ctx, func(context.Context) error {
				r.p.nextEntry = 0
				tc.halt(r.p)
				r.p.onEndFile(message{Event: "end-file", EntryID: r.p.curEntry, Reason: "eof"})
				return nil
			}))
			want := "paused"
			if tc.playing {
				want = "playing"
			}
			require.Eventually(t, func() bool {
				st := r.state(t)
				return st.Index == 1 && !st.Loading && string(st.State) == want
			}, testenv.Wait, 5*time.Millisecond, "the next track, %s", want)
		})
	}
}
