package player

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// libraryOf continues with up to five of its n tracks that aren't to be
// avoided, as the daemon's picking does.
func libraryOf(n int) func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
	all := []string{}
	for i := range n {
		all = append(all, fmt.Sprintf("s%02d", i))
	}
	return func(_ context.Context, _ string, _ []source.Track, avoid map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
		var out []source.Track
		for _, t := range tracks(all...) {
			if !avoid[t.Ref()] && len(out) < 5 {
				out = append(out, t)
			}
		}
		return out, nil, nil
	}
}

// Keep playing goes on round after round, from every way of starting a queue,
// without a song just heard while the library has others.
func TestTheQueueGoesOnAgainAndAgain(t *testing.T) {
	cases := []struct {
		name  string
		songs int
		start func(context.Context, *Player) error
	}{
		{"one song", 30, func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("s00"), 0, Origin{Kind: "track"})
		}},
		{"an album", 30, func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("s00", "s01", "s02", "s03"), 0, Origin{Kind: "album"})
		}},
		{"a playlist", 30, func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("s07", "s03", "s11"), 1, Origin{Kind: "playlist"})
		}},
		{"filled again after Clear queue", 30, func(ctx context.Context, p *Player) error {
			if err := p.Play(ctx, tracks("s00", "s01"), 0, Origin{}); err != nil {
				return err
			}
			if err := p.Clear(ctx, false); err != nil {
				return err
			}
			// emptying the queue ended the cast
			if err := p.SetRemote(ctx, &fakeRemote{}, false); err != nil {
				return err
			}
			return p.Play(ctx, tracks("s05"), 0, Origin{})
		}},
		{"a library smaller than what was queued", 7, func(ctx context.Context, p *Player) error { return p.Play(ctx, tracks("s00"), 0, Origin{}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.AutoContinue = ContinueSimilar
			p, ctx := castPlayer(t, Config{Options: opts, Continue: libraryOf(tc.songs)})
			require.NoError(t, tc.start(ctx, p))
			heard := []string{playing(t, ctx, p)}
			for step := range 4 * tc.songs {
				require.Eventually(t, func() bool {
					q, err := p.Queue(ctx)
					return err == nil && q.Index < len(q.Items)-1
				}, testenv.Wait, time.Millisecond, "nothing follows after %d songs: %v", step, heard)
				require.NoError(t, p.Next(ctx))
				now := playing(t, ctx, p)
				// Half of what the library has to offer counts as just heard.
				recent := heard[max(0, len(heard)-tc.songs/3):]
				assert.False(t, slices.Contains(recent, now), "%s again right after %v", now, recent)
				heard = append(heard, now)
			}
		})
	}
}

// What Keep playing does to the queue that runs: it lifts the queue's own
// choice, and so does a change of the setting.
func TestKeepPlayingLiftsTheQueuesOwnChoice(t *testing.T) {
	cases := []struct {
		name string
		auto string
		act  func(context.Context, *Player, Options) error
		want bool
	}{
		{"after Clear queue kept the current track", ContinueSimilar, func(ctx context.Context, p *Player, _ Options) error {
			if err := p.Clear(ctx, true); err != nil {
				return err
			}
			return p.FollowSetting(ctx)
		}, true},
		{"after continuing was turned off for the queue", ContinueRandom, func(ctx context.Context, p *Player, _ Options) error {
			if err := p.Continue(ctx, ContinueOff); err != nil {
				return err
			}
			return p.FollowSetting(ctx)
		}, true},
		{"switched off while the queue had it on", ContinueOff, func(ctx context.Context, p *Player, _ Options) error {
			if err := p.Continue(ctx, ContinueSimilar); err != nil {
				return err
			}
			return p.FollowSetting(ctx)
		}, false},
		{"the setting changes", ContinueOff, func(ctx context.Context, p *Player, o Options) error {
			if err := p.Continue(ctx, ContinueOff); err != nil {
				return err
			}
			o.AutoContinue = ContinueSimilar
			return p.Configure(ctx, o)
		}, true},
		{"another setting changes", ContinueSimilar, func(ctx context.Context, p *Player, o Options) error {
			if err := p.Continue(ctx, ContinueOff); err != nil {
				return err
			}
			o.Gapless = "no"
			return p.Configure(ctx, o)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.AutoContinue = tc.auto
			p, ctx := castPlayer(t, Config{Options: opts, Continue: libraryOf(20)})
			require.NoError(t, p.Play(ctx, tracks("s00", "s01"), 0, Origin{}))
			require.NoError(t, tc.act(ctx, p, opts))
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, st.Continuing)
		})
	}
}

// With repeat on, the queue comes round again and nothing is added to it.
func TestNothingIsAddedWithRepeatOn(t *testing.T) {
	for _, mode := range []string{RepeatOne, RepeatAll} {
		t.Run(mode, func(t *testing.T) {
			opts := DefaultOptions()
			p, ctx := castPlayer(t, Config{Options: opts, Continue: libraryOf(20)})
			require.NoError(t, p.Play(ctx, tracks("s00"), 0, Origin{}))
			require.NoError(t, p.SetRepeat(ctx, mode))
			opts.AutoContinue = ContinueSimilar
			require.NoError(t, p.Configure(ctx, opts))
			time.Sleep(50 * time.Millisecond)
			assert.Equal(t, []string{"s00"}, queueIDs(t, ctx, p))
		})
	}
}
