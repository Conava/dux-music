package player

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// quiet are the ways playback is asked to be quiet while it isn't stopped by
// the end of the queue.
var quiet = map[string]func(context.Context, *Player) error{
	"pause":                func(ctx context.Context, p *Player) error { return p.Pause(ctx) },
	"play/pause":           func(ctx context.Context, p *Player) error { return p.Toggle(ctx) },
	"stop":                 func(ctx context.Context, p *Player) error { return p.Stop(ctx) },
	"headphones unplugged": func(ctx context.Context, p *Player) error { return p.PauseDisconnected(ctx) },
	"the sleep timer": func(ctx context.Context, p *Player) error {
		if err := p.SetSleep(ctx, SleepTimer, 5*time.Second); err != nil {
			return err
		}
		time.Sleep(6 * time.Second)
		return nil
	},
}

func TestATrackStillLoadingStaysQuietWhenAskedTo(t *testing.T) {
	for name, act := range quiet {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				res := newGate(wavs(t, 300, "a", "b"), "b")
				p, ctx := startBuiltinPlayer(t, res)
				require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
				go func() { _ = p.Jump(ctx, 1) }()
				time.Sleep(time.Second)
				require.NoError(t, act(ctx, p))
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.NotEqual(t, StatePlaying, st.State)
				assert.Equal(t, SleepOff, st.Sleep.Mode)
				close(res.release)
				time.Sleep(5 * time.Second)
				st, err = p.Status(ctx)
				require.NoError(t, err)
				assert.NotEqual(t, StatePlaying, st.State, "once it had loaded")
				assert.Zero(t, st.Position)
			})
		})
	}
}

// A list may take long to fetch. What is asked for meanwhile is newer than the
// play and holds; what was asked for before it isn't.
func TestAPlayStillFetchingItsListStaysQuietWhenAskedTo(t *testing.T) {
	for name, act := range quiet {
		for _, playing := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b"))
					require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
					if !playing {
						require.NoError(t, p.Stop(ctx))
					}
					if !playing && name == "play/pause" {
						return // it means play then
					}
					given := p.Given(ctx)
					require.NoError(t, act(ctx, p))
					require.NoError(t, p.Play(given, tracks("b"), 0, Origin{}))
					time.Sleep(5 * time.Second)
					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, StatePaused, st.State)
					assert.Equal(t, "b", st.Track.ID)

					require.NoError(t, p.PlayShuffled(p.Given(ctx), tracks("a"), Origin{}, StartPlaying))
					st, err = p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, StatePlaying, st.State)
				})
			})
		}
	}
}
