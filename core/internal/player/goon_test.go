package player

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

type continueFunc = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error)

// slowly answers a continue with these tracks after d.
func slowly(d time.Duration, ids ...string) continueFunc {
	return func(ctx context.Context, _ string, _ []source.Track, _ map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
		select {
		case <-time.After(d):
			return tracks(ids...), nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

// Next on the last track looks for more, which takes a while. What the user
// decides meanwhile holds; the songs found are only added.
func TestNextAtTheEndGivesWayToWhatTheUserDoesMeanwhile(t *testing.T) {
	cases := map[string]struct {
		act   func(context.Context, *Player) error
		state State
		plays string
	}{
		"jump":     {func(ctx context.Context, p *Player) error { return p.Jump(ctx, 0) }, StatePlaying, "a"},
		"previous": {func(ctx context.Context, p *Player) error { return p.Previous(ctx) }, StatePlaying, "a"},
		"nothing":  {func(context.Context, *Player) error { return nil }, StatePlaying, "c"},
	}
	for name, act := range quiet {
		state := StatePaused
		if name == "stop" {
			state = StateStopped
		}
		cases[name] = struct {
			act   func(context.Context, *Player) error
			state State
			plays string
		}{act, state, "b"}
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b", "c"), func(p *Player) { p.cfg.Continue = slowly(10*time.Second, "c") })
				require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
				next := make(chan error, 1)
				go func() { next <- p.Next(ctx) }()
				time.Sleep(2 * time.Second)
				require.NoError(t, tt.act(ctx, p))
				time.Sleep(20 * time.Second)
				require.NoError(t, <-next)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.state, st.State)
				assert.Equal(t, tt.plays, st.Track.ID)
				assert.Equal(t, []string{"a", "b", "c"}, queueIDs(t, ctx, p))
			})
		})
	}
}

// A song added meanwhile that the track before it leads into is the next one.
func TestNextAtTheEndIsOverOnceTheQueueWentOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, ctx := startBuiltinPlayer(t, wavs(t, 60, "a", "b", "c"), func(p *Player) { p.cfg.Continue = slowly(20*time.Second, "c") })
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		require.NoError(t, p.Seek(ctx, 55, false))
		go func() { _ = p.Next(ctx) }()
		time.Sleep(time.Second)
		require.NoError(t, p.Enqueue(ctx, tracks("b"), false))
		time.Sleep(40 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, "b", st.Track.ID)
		assert.Greater(t, st.Position, 20.0)
	})
}

// away fails the first n rounds of a continue, then finds these tracks. One
// round asks twice.
func away(n int, take time.Duration, ids ...string) (continueFunc, *atomic.Int32) {
	calls := &atomic.Int32{}
	found := slowly(take, ids...)
	return func(ctx context.Context, mode string, seeds []source.Track, queued map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
		if int(calls.Add(1)) <= 2*n {
			return nil, nil, errors.New("server away")
		}
		return found(ctx, mode, seeds, queued)
	}, calls
}

func TestKeepPlayingOutlivesAnOutage(t *testing.T) {
	for _, tt := range []struct {
		name string
		// rounds is how many of them fail, take how long the first good one takes.
		rounds int
		take   time.Duration
		from   float64
		act    func(context.Context, *Player) error
		want   State
		plays  string
		ended  bool
		told   []string
		// late has the act show only once the fetch has ended.
		late bool
	}{
		{name: "the first try fails", rounds: 1, want: StatePlaying, plays: "b"},
		{name: "an answer after the last song ended", take: 25 * time.Second, from: 50, want: StatePlaying, plays: "b"},
		{name: "tries that go on after it", rounds: 4, from: 50, want: StatePlaying, plays: "b"},
		{name: "nothing ever comes", rounds: 1000, from: 50, want: StateStopped, plays: "a", ended: true, told: []string{""}},
		{name: "paused while it waits", take: 25 * time.Second, from: 50, want: StateStopped, plays: "a", ended: true, act: func(ctx context.Context, p *Player) error { return p.Toggle(ctx) }},
		{name: "stopped while it waits", take: 25 * time.Second, from: 50, want: StateStopped, plays: "a", ended: true, act: func(ctx context.Context, p *Player) error { return p.Stop(ctx) }},
		{name: "another song picked while it waits", take: 25 * time.Second, from: 50, want: StatePlaying, plays: "long", act: func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("long"), 0, Origin{})
		}},
		{name: "keep playing turned off in the settings while it waits", take: 25 * time.Second, from: 50, want: StateStopped, plays: "a", ended: true, late: true,
			act: func(ctx context.Context, p *Player) error { return p.Configure(ctx, DefaultOptions()) }},
		{name: "the rest of the queue cleared while it waits", take: 25 * time.Second, from: 50, want: StateStopped, plays: "a", ended: true,
			act: func(ctx context.Context, p *Player) error { return p.Clear(ctx, true) }},
		{name: "keep playing turned off while it waits", rounds: 1000, from: 50, want: StateStopped, plays: "a", ended: true,
			act: func(ctx context.Context, p *Player) error { return p.Continue(ctx, ContinueOff) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				res := wavs(t, 60, "a", "b")
				res["long"] = wavs(t, 900, "long")["long"]
				p, f, ctx := watched(t, res)
				cont, _ := away(tt.rounds, tt.take, "b")
				require.NoError(t, p.do(ctx, func(context.Context) error {
					p.opts.AutoContinue, p.cfg.Continue = ContinueSimilar, cont
					return nil
				}))
				require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
				require.NoError(t, p.Seek(ctx, tt.from, false))
				time.Sleep(time.Duration(62-tt.from) * time.Second)
				if tt.act != nil {
					st, err := p.Status(ctx)
					require.NoError(t, err)
					require.True(t, st.Loading && st.State == StatePlaying && !st.Ended, "waiting shows as loading: %+v", st)
					require.NoError(t, tt.act(ctx, p))
					st, err = p.Status(ctx)
					require.NoError(t, err)
					require.Equal(t, tt.late, st.Loading)
				}
				// b lasts a minute.
				for wait := 0; tt.want == StatePlaying && tt.act == nil; wait++ {
					if st, _ := p.Status(ctx); st.Track.ID == tt.plays && !st.Loading {
						break
					}
					require.Less(t, wait, 100, "it never went on")
					time.Sleep(time.Second)
				}
				if tt.want != StatePlaying || tt.act != nil {
					time.Sleep(5 * time.Minute)
				}
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				assert.Equal(t, tt.plays, st.Track.ID)
				assert.Equal(t, tt.ended, st.Ended)
				assert.False(t, st.Loading)
				assert.ElementsMatch(t, tt.told, f.codes())
			})
		})
	}
}

// waitingFor starts a and lets it end while the next songs are still fetched.
func waitingFor(t *testing.T, cont continueFunc) (*Player, *failures, context.Context) {
	t.Helper()
	p, f, ctx := watched(t, wavs(t, 60, "a", "b"))
	require.NoError(t, p.do(ctx, func(context.Context) error {
		p.opts.AutoContinue, p.cfg.Continue = ContinueSimilar, cont
		return nil
	}))
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(t, p.Seek(ctx, 59, false))
	time.Sleep(2 * time.Second)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	require.True(t, st.Loading && st.State == StatePlaying, "%+v", st)
	return p, f, ctx
}

func TestPreviousWhileItWaitsPlaysTheSongAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, ctx := waitingFor(t, slowly(20*time.Second, "b"))
		require.NoError(t, p.Previous(ctx))
		time.Sleep(5 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StatePlaying, st.State)
		assert.False(t, st.Loading)
		assert.InDelta(t, 5, st.Position, 1)
	})
}

func TestRemovingTheLastSongEndsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, ctx := waitingFor(t, slowly(20*time.Second, "b"))
		require.NoError(t, p.Remove(ctx, 0))
		for range 2 {
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, StateStopped, st.State)
			assert.False(t, st.Loading)
			time.Sleep(time.Minute)
		}
	})
}

// A Next given up by Clear doesn't come back with the next songs added.
func TestClearEndsANextThatLooksForMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b"), func(p *Player) { p.cfg.Continue = slowly(5*time.Second, "b") })
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		go func() { _ = p.Next(ctx) }()
		time.Sleep(time.Second)
		require.NoError(t, p.Clear(ctx, true))
		time.Sleep(10 * time.Second)
		require.NoError(t, p.Continue(ctx, ContinueSimilar))
		time.Sleep(10 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, "a", st.Track.ID)
		assert.Equal(t, []string{"a", "b"}, queueIDs(t, ctx, p))
	})
}

// However long the fetches take, music doesn't start again long after it ended.
func TestTheWaitForSongsIsBounded(t *testing.T) {
	for name, cont := range map[string]continueFunc{
		"each fetch fails after a while": func(ctx context.Context, _ string, _ []source.Track, _ map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			_, _, _ = slowly(14*time.Second)(ctx, "", nil, nil)
			return nil, nil, errors.New("server away")
		},
		"each fetch hangs": slowly(time.Hour),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, f, ctx := waitingFor(t, cont)
				start := time.Now()
				for {
					st, err := p.Status(ctx)
					require.NoError(t, err)
					if st.State == StateStopped {
						break
					}
					require.Less(t, time.Since(start), 95*time.Second)
					time.Sleep(time.Second)
				}
				assert.Greater(t, time.Since(start), 40*time.Second)
				assert.Equal(t, []string{""}, f.codes())
				time.Sleep(10 * time.Minute)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StateStopped, st.State)
				assert.Equal(t, []string{""}, f.codes(), "told once")
			})
		})
	}
}

// While it is paused nothing is asked again.
func TestKeepPlayingAsksNothingWhilePaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cont, calls := away(3, 0, "b")
		p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b"), func(p *Player) { p.opts.AutoContinue, p.cfg.Continue = ContinueSimilar, cont })
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		time.Sleep(2 * time.Second)
		require.NoError(t, p.Pause(ctx))
		asked := calls.Load()
		time.Sleep(time.Hour)
		assert.Equal(t, asked, calls.Load())
		require.NoError(t, p.Resume(ctx))
		time.Sleep(time.Minute)
		assert.Equal(t, []string{"a", "b"}, queueIDs(t, ctx, p))
	})
}

// A library whose songs are all damaged isn't gone through without end.
func TestKeepPlayingGivesUpOnALibraryOfDamagedFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := []string{"a"}
		for i := range 400 {
			ids = append(ids, fmt.Sprintf("x%d", i))
		}
		asked := 0
		p, f, ctx := watched(t, withDamaged(t, 5, ids...))
		require.NoError(t, p.do(ctx, func(context.Context) error {
			p.opts.AutoContinue = ContinueSimilar
			p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				asked++
				return tracks(ids[1+5*asked : 6+5*asked]...), nil, nil
			}
			return nil
		}))
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		time.Sleep(time.Hour)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StateStopped, st.State)
		assert.True(t, st.Ended)
		assert.LessOrEqual(t, asked, 8)
		assert.Equal(t, []string{"trackFailed", ""}, f.codes())
	})
}

// A shuffle over whole libraries that can't be refilled in time goes on too.
func TestAShuffleOutlivesAnOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, ctx := startBuiltinPlayer(t, wavs(t, 5, "a", "b"))
		require.NoError(t, p.PlayFeed(ctx, &awayFeed{fails: 3}, Origin{Kind: "tracks"}, StartPlaying))
		time.Sleep(time.Minute)
		q, err := p.Queue(ctx)
		require.NoError(t, err)
		assert.Len(t, q.Items, 2)
		assert.Equal(t, 1, q.Index)
	})
}

// awayFeed gives first (a when unset), then fails a few times, then gives b and
// ends.
type awayFeed struct {
	first        []string
	asked, fails int
}

func (f *awayFeed) Next(context.Context, int) ([]source.Track, error) {
	f.asked++
	switch {
	case f.asked == 1 && f.first != nil:
		return tracks(f.first...), nil
	case f.asked == 1:
		return tracks("a"), nil
	case f.asked <= 1+f.fails:
		return nil, errors.New("server away")
	case f.asked == 2+f.fails:
		return tracks("b"), nil
	}
	return nil, nil
}

// Two fetches run when Next comes while the queue is being continued anyway.
// The one that fails doesn't end the Next.
func TestNextOutlivesTheFetchBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := &atomic.Int32{}
		p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b"), func(p *Player) {
			p.opts.AutoContinue = ContinueSimilar
			p.cfg.Continue = func(ctx context.Context, mode string, seeds []source.Track, queued map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				// The second is the Next's, the others the two asks of the first fetch.
				if asked.Add(1) != 2 {
					_, _, _ = slowly(3*time.Second)(ctx, mode, seeds, queued)
					return nil, nil, errors.New("server away")
				}
				return slowly(10*time.Second, "b")(ctx, mode, seeds, queued)
			}
		})
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		time.Sleep(time.Second)
		require.NoError(t, p.Next(ctx))
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, "b", st.Track.ID)
	})
}
