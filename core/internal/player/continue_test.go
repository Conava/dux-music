package player

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func queueIDs(t testing.TB, ctx context.Context, p *Player) []string {
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	out := []string{}
	for _, it := range q.Items {
		out = append(out, it.Track.ID)
	}
	return out
}

// queued is the queue's length, or -1 when it can't be read. Unlike queueIDs
// it doesn't fail the test, so it can run inside Eventually.
func queued(ctx context.Context, p *Player) int {
	q, err := p.Queue(ctx)
	if err != nil {
		return -1
	}
	return len(q.Items)
}

// A queue [a b] plays its last track; continuing offers a, b and c, of which
// only c is new.
func TestQueueContinues(t *testing.T) {
	cases := []struct {
		name string
		auto string
		act  func(context.Context, *Player) error
		want []string
		cur  string
	}{
		{name: "auto-continue appends only tracks not queued", auto: ContinueSimilar, want: []string{"a", "b", "c"}, cur: "b"},
		{name: "without continuing the queue ends", auto: ContinueOff, want: []string{"a", "b"}, cur: "b"},
		// playing c, the last of all there is, the others come round again
		{name: "next at the end continues and plays on", auto: ContinueOff, cur: "c", want: []string{"a", "b", "c", "a", "b"},
			act: func(ctx context.Context, p *Player) error { return p.Next(ctx) }},
		{name: "turning auto-continue on applies to the running queue", auto: ContinueOff, want: []string{"a", "b", "c"}, cur: "b",
			act: func(ctx context.Context, p *Player) error {
				o := DefaultOptions()
				o.AutoContinue = ContinueRandom
				return p.Configure(ctx, o)
			}},
		{name: "continue turns it on for this queue", auto: ContinueOff, want: []string{"a", "b", "c"}, cur: "b",
			act: func(ctx context.Context, p *Player) error { return p.Continue(ctx, ContinueSimilar) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.AutoContinue = tc.auto
			p, ctx := castPlayer(t, Config{Options: opts,
				Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
					return tracks("a", "b", "c"), nil, nil
				}})
			require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
			if tc.act != nil {
				require.NoError(t, tc.act(ctx, p))
			}
			if len(tc.want) > 2 {
				require.Eventually(t, func() bool { return queued(ctx, p) >= len(tc.want) }, testenv.Wait, 5*time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			assert.Equal(t, tc.want, queueIDs(t, ctx, p))
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.cur, st.Track.ID)
			assert.Equal(t, len(tc.want) > 2, st.Continuing)
		})
	}
}

// The queue moves on to another last track while Next waits for more: it asks
// again for the new end instead of finding nothing.
func TestNextAsksAgainWhenTheQueueMovedOn(t *testing.T) {
	var asked atomic.Int32
	var p *Player
	var ctx context.Context
	p, ctx = castPlayer(t, Config{Options: DefaultOptions(),
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			if asked.Add(1) == 1 {
				assert.NoError(t, p.Enqueue(ctx, tracks("c"), false))
				assert.NoError(t, p.Next(ctx))
				return tracks("x"), nil, nil
			}
			return tracks("d"), nil, nil
		}})
	require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	require.NoError(t, p.Next(ctx))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, "d", st.Track.ID)
	assert.Equal(t, []string{"a", "b", "c", "d"}, queueIDs(t, ctx, p))
}

// A continue that fails is asked again on the next queue change; one that
// found nothing new isn't.
func TestFailedContinueIsRetried(t *testing.T) {
	cases := []struct {
		name  string
		first error
		want  []string
	}{
		{"after a failure", errors.New("server down"), []string{"a", "b", "c"}},
		{"after nothing new", nil, []string{"a", "b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			opts := DefaultOptions()
			opts.AutoContinue = ContinueSimilar
			p, ctx := castPlayer(t, Config{Options: opts,
				Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
					// One try is two asks, the second one for what was heard a
					// while ago too.
					if calls.Add(1) <= 2 {
						return nil, nil, tc.first
					}
					return tracks("c"), nil, nil
				}})
			require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
			require.Eventually(t, func() bool {
				var feeding bool
				err := p.do(ctx, func(context.Context) error { feeding = p.feeding; return nil })
				return err == nil && calls.Load() >= 2 && !feeding
			}, testenv.Wait, 5*time.Millisecond)
			require.NoError(t, p.SetRepeat(ctx, RepeatOff))
			if len(tc.want) > 2 {
				require.Eventually(t, func() bool { return queued(ctx, p) >= len(tc.want) }, testenv.Wait, 5*time.Millisecond)
			} else {
				time.Sleep(50 * time.Millisecond)
			}
			assert.Equal(t, tc.want, queueIDs(t, ctx, p))
		})
	}
}

// Clear leaves the queue empty and turns continuing off for it, whatever was
// being fetched; Undo brings both back, and a new queue follows the setting.
func TestClearStopsContinuing(t *testing.T) {
	setup := func(t *testing.T, mode string, continues func() []source.Track) (*Player, context.Context) {
		opts := DefaultOptions()
		opts.AutoContinue = mode
		p, ctx := castPlayer(t, Config{Options: opts,
			Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				return continues(), nil, nil
			}})
		return p, ctx
	}
	x := func() []source.Track { return tracks("x") }
	continuing := func(t *testing.T, ctx context.Context, p *Player) bool {
		st, err := p.Status(ctx)
		require.NoError(t, err)
		return st.Continuing
	}
	for _, keep := range []bool{true, false} {
		t.Run(fmt.Sprintf("keepCurrent %v", keep), func(t *testing.T) {
			p, ctx := setup(t, ContinueSimilar, x)
			require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
			require.NoError(t, p.Clear(ctx, keep))
			time.Sleep(50 * time.Millisecond)
			want := []string{}
			if keep {
				want = []string{"b"}
			}
			assert.Equal(t, want, queueIDs(t, ctx, p))
			assert.False(t, continuing(t, ctx, p))
			// emptying the queue ended the cast
			require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
			require.NoError(t, p.Play(ctx, tracks("d", "e"), 0, Origin{}))
			assert.True(t, continuing(t, ctx, p))
		})
	}
	t.Run("adding to the emptied queue", func(t *testing.T) {
		p, ctx := setup(t, ContinueSimilar, x)
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
		require.NoError(t, p.Clear(ctx, false))
		require.NoError(t, p.Enqueue(ctx, tracks("d"), false))
		assert.True(t, continuing(t, ctx, p))
	})
	t.Run("adding after the kept track went too", func(t *testing.T) {
		p, ctx := setup(t, ContinueSimilar, func() []source.Track { return nil })
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		require.NoError(t, p.Clear(ctx, true))
		require.NoError(t, p.Remove(ctx, 0))
		assert.False(t, continuing(t, ctx, p))
		require.NoError(t, p.Enqueue(ctx, tracks("d"), false))
		assert.True(t, continuing(t, ctx, p))
	})
	t.Run("adding to the kept track", func(t *testing.T) {
		p, ctx := setup(t, ContinueSimilar, x)
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
		require.NoError(t, p.Clear(ctx, true))
		require.NoError(t, p.Enqueue(ctx, tracks("b"), false))
		assert.False(t, continuing(t, ctx, p))
	})
	t.Run("one cleared track put back by hand", func(t *testing.T) {
		p, ctx := setup(t, ContinueSimilar, x)
		require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "b"), 0, Origin{}))
		require.NoError(t, p.Clear(ctx, true))
		require.NoError(t, p.Insert(ctx, tracks("b"), 1))
		time.Sleep(20 * time.Millisecond)
		assert.False(t, continuing(t, ctx, p))
		assert.Equal(t, []string{"a", "b"}, queueIDs(t, ctx, p))
		// Undo still works after that
		require.NoError(t, p.Insert(ctx, tracks("b", "c", "b"), 1))
		assert.True(t, continuing(t, ctx, p))
	})
	t.Run("tracks put back after Next continued the queue", func(t *testing.T) {
		p, ctx := setup(t, ContinueOff, x)
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
		require.NoError(t, p.Clear(ctx, true))
		require.NoError(t, p.Next(ctx))
		require.True(t, continuing(t, ctx, p))
		require.NoError(t, p.Insert(ctx, tracks("b"), 1))
		assert.True(t, continuing(t, ctx, p))
	})
	for name, start := range map[string]func(context.Context, *Player) error{
		"an automatic fetch": func(ctx context.Context, p *Player) error { return p.Play(ctx, tracks("a"), 0, Origin{}) },
		"a Next's fetch": func(ctx context.Context, p *Player) error {
			if err := p.Play(ctx, tracks("a"), 0, Origin{}); err != nil {
				return err
			}
			go func() { _ = p.Next(ctx) }()
			return nil
		},
	} {
		t.Run(name+" finishing after it", func(t *testing.T) {
			asked, release := make(chan struct{}, 4), make(chan struct{})
			mode := ContinueSimilar
			if name == "a Next's fetch" {
				mode = ContinueOff
			}
			p, ctx := setup(t, mode, func() []source.Track { asked <- struct{}{}; <-release; return tracks("x") })
			require.NoError(t, start(ctx, p))
			<-asked
			require.NoError(t, p.Clear(ctx, true))
			close(release)
			time.Sleep(50 * time.Millisecond)
			assert.Equal(t, []string{"a"}, queueIDs(t, ctx, p))
			assert.False(t, continuing(t, ctx, p))
		})
	}
	for _, tt := range []struct {
		name          string
		mode          string
		index         int
		before, after []source.Track
		want          bool
	}{
		{"undo around the current track", "", 1, tracks("a"), tracks("c"), true},
		{"undo after it only", "", 0, nil, tracks("b", "c"), true},
		{"undo with continuing off before", ContinueOff, 1, tracks("a"), tracks("c"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var asked atomic.Int32
			p, ctx := setup(t, ContinueSimilar, func() []source.Track { asked.Add(1); return tracks("x") })
			require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), tt.index, Origin{}))
			if tt.mode != "" {
				require.NoError(t, p.Continue(ctx, tt.mode))
			}
			require.NoError(t, p.Clear(ctx, true))
			if tt.before != nil {
				require.NoError(t, p.Insert(ctx, tt.before, 0))
				time.Sleep(20 * time.Millisecond)
			}
			require.NoError(t, p.Insert(ctx, tt.after, tt.index+1))
			time.Sleep(20 * time.Millisecond)
			assert.Equal(t, []string{"a", "b", "c"}, queueIDs(t, ctx, p))
			assert.Equal(t, tt.want, continuing(t, ctx, p))
			assert.Zero(t, asked.Load())
		})
	}
}

func TestContinuingBelongsToItsQueue(t *testing.T) {
	s := testenv.NewSteps(t)
	opts := DefaultOptions()
	p, ctx := castPlayer(s.T, Config{Options: opts,
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			return nil, nil, nil
		}})
	continuing := func() bool {
		s.Helper()
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st.Continuing
	}

	s.Step("continue turned on for a queue ends with it")
	require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(s, p.Continue(ctx, ContinueRandom))
	assert.True(s, continuing())
	require.NoError(s, p.Play(ctx, tracks("b"), 0, Origin{}))
	assert.False(s, continuing())

	s.Step("an unknown mode is refused and changes nothing")
	require.NoError(s, p.Continue(ctx, ContinueSimilar))
	err := p.Continue(ctx, "sometimes")
	require.Error(s, err)
	assert.Contains(s, err.Error(), "similar")
	assert.Contains(s, err.Error(), "off")
	assert.True(s, continuing())

	s.Step("off stops auto-continue for this queue only")
	opts.AutoContinue = ContinueSimilar
	require.NoError(s, p.Configure(ctx, opts))
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	require.True(s, continuing())
	require.NoError(s, p.Continue(ctx, ContinueOff))
	require.NoError(s, p.Jump(ctx, 2))
	time.Sleep(50 * time.Millisecond)
	assert.Equal(s, []string{"a", "b", "c"}, queueIDs(s, ctx, p))
	assert.False(s, continuing())
	require.NoError(s, p.Play(ctx, tracks("d"), 0, Origin{}))
	assert.True(s, continuing())
}

func TestALateContinueAddsNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	asked, release := make(chan struct{}, 8), make(chan struct{}, 8)
	p, ctx := castPlayer(s.T, Config{Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
		asked <- struct{}{}
		<-release
		return tracks("x", "y"), nil, nil
	}})
	t.Cleanup(func() { close(release) })
	feeding := func() bool {
		var on bool
		_ = p.do(ctx, func(context.Context) error { on = p.feeding; return nil })
		return on
	}

	s.Step("a next waiting at the end leaves the queue that replaced it alone")
	require.NoError(s, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	done := make(chan error, 1)
	go func() { done <- p.Next(ctx) }()
	within(s, asked, "no continue")
	require.NoError(s, p.Play(ctx, tracks("c", "d", "e"), 0, Origin{}))
	release <- struct{}{}
	require.NoError(s, within(s, done, "next never answered"))
	assert.Equal(s, "c", playing(s, ctx, p))
	assert.Equal(s, []string{"c", "d", "e"}, queueIDs(s, ctx, p))

	s.Step("a fetch still running when continuing is turned off adds nothing")
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	require.NoError(s, p.Configure(ctx, opts))
	require.NoError(s, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	within(s, asked, "the continue never started")
	require.NoError(s, p.Continue(ctx, ContinueOff))
	release <- struct{}{}
	require.Eventually(s, func() bool { return !feeding() }, testenv.Wait, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(s, []string{"a", "b"}, queueIDs(s, ctx, p))
}

func TestContinueSeeds(t *testing.T) {
	s := testenv.NewSteps(t)
	var mu sync.Mutex
	var seeds [][]string
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	p, ctx := castPlayer(s.T, Config{Options: opts,
		Continue: func(_ context.Context, _ string, from []source.Track, _ map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			mu.Lock()
			defer mu.Unlock()
			var got []string
			for _, t := range from {
				got = append(got, t.ID)
			}
			seeds = append(seeds, got)
			return tracks(fmt.Sprintf("c%d", len(seeds))), nil, nil
		}})
	calls := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(seeds)
	}

	s.Step("every track of the session seeds it, and a new play starts a new session")
	require.NoError(s, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	require.Eventually(s, func() bool { return queued(ctx, p) == 3 }, testenv.Wait, 5*time.Millisecond)
	require.NoError(s, p.Next(ctx))
	require.Eventually(s, func() bool { return calls() == 2 }, testenv.Wait, 5*time.Millisecond)
	require.NoError(s, p.Play(ctx, tracks("x"), 0, Origin{}))
	require.Eventually(s, func() bool { return calls() == 3 }, testenv.Wait, 5*time.Millisecond)
	mu.Lock()
	assert.Equal(s, [][]string{{"a", "b"}, {"a", "b", "c1"}, {"x"}}, seeds)
	mu.Unlock()

	s.Step("shuffled, the newest seeds are the tracks played last")
	require.NoError(s, p.PlayShuffled(ctx, tracks("a", "b", "c", "d", "e", "f", "g", "h"), Origin{}, StartPlaying))
	played := []string{playing(s, ctx, p)}
	for len(played) < 8 {
		require.NoError(s, p.Next(ctx))
		played = append(played, playing(s, ctx, p))
	}
	require.Eventually(s, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seeds[len(seeds)-1]) == 8
	}, testenv.Wait, 5*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(s, played, seeds[len(seeds)-1])
}

func TestRealMPVContinuesTheQueue(t *testing.T) {
	t.Parallel()
	bin := realMPV(t)
	s := testenv.NewSteps(t)
	res := wavs(s, 0.6, "a", "b")
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res,
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			return tracks("b"), nil, nil
		}})
	ctx := run(s.T, context.Background(), p)

	s.Step("next after the queue played out continues it and plays")
	require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{Kind: "track"}))
	require.Eventually(s, func() bool {
		st, _ := p.Status(ctx)
		return st.State == StateStopped
	}, testenv.Wait, 20*time.Millisecond, "the queue did not end")
	require.NoError(s, p.Next(ctx))
	st, err := p.Status(ctx)
	require.NoError(s, err)
	assert.Equal(s, "b", st.Track.ID)
	assert.Equal(s, StatePlaying, st.State)
	assert.True(s, st.Continuing)

	s.Step("with auto-continue on, the last track gets more behind it and playback goes on")
	opts := DefaultOptions()
	opts.AutoContinue = ContinueRandom
	require.NoError(s, p.Configure(ctx, opts))
	require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{Kind: "track"}))
	require.Eventually(s, func() bool {
		st, _ := p.Status(ctx)
		return st.Track != nil && st.Track.ID == "b"
	}, testenv.Wait, 20*time.Millisecond, "the queue did not continue")
}

// A track auto-continue added says why, to the history and after a restart.
func TestAutoTracksKeepWhyTheyWereChosen(t *testing.T) {
	why := Why{Mode: ContinueSimilar, Signal: "genre", Seed: source.Ref{Library: "l", ID: "a"}}
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "player-state.json")
		opts := DefaultOptions()
		opts.AutoContinue = ContinueSimilar
		r := newListenRig(t, Config{Options: opts, StatePath: path,
			Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				c := tracks("c")
				c[0].Duration = fakeDuration
				return c, map[source.Ref]Why{c[0].Ref(): why}, nil
			}})
		r.play("a")
		r.listen(5)
		r.ok(r.p.Next(r.ctx))
		r.listen(3)
		r.quit()

		require.Len(t, r.ended, 2)
		assert.Nil(t, r.ended[0].Why, "picked")
		assert.Equal(t, &why, r.ended[1].Why)

		p := New(Config{StatePath: path, Options: opts})
		p.restore()
		items := p.queue.Items()
		require.Len(t, items, 2)
		assert.Nil(t, items[0].Why)
		assert.Equal(t, &why, items[1].Why)
	})
}

// slowFeed hands out first, then answers the next fetch only once released.
type slowFeed struct {
	first    []source.Track
	asked    atomic.Int32
	entered  chan struct{}
	released chan struct{}
}

func (f *slowFeed) Next(context.Context, int) ([]source.Track, error) {
	if f.asked.Add(1) == 1 {
		return f.first, nil
	}
	f.entered <- struct{}{}
	<-f.released
	return nil, nil
}

// Keep playing skips a queue while its shuffle fetches, so the fetch's end has
// to ask for it.
func TestKeepPlayingFollowsAShuffleFetch(t *testing.T) {
	cases := []struct {
		name string
		// meanwhile runs while the shuffle's fetch is out.
		meanwhile func(context.Context, *Player) error
		want      []string
	}{
		{"the shuffle runs dry", func(context.Context, *Player) error { return nil }, []string{"a", "x"}},
		{"a new queue replaced the shuffle", func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("b"), 0, Origin{})
		}, []string{"b", "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.AutoContinue = ContinueSimilar
			p, ctx := castPlayer(t, Config{Options: opts, Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				return tracks("x"), nil, nil
			}})
			feed := &slowFeed{first: tracks("a"), entered: make(chan struct{}, 1), released: make(chan struct{})}
			release := sync.OnceFunc(func() { close(feed.released) })
			t.Cleanup(release)
			require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
			within(t, feed.entered, "the shuffle never fetched")
			require.NoError(t, tc.meanwhile(ctx, p))
			release()
			require.Eventually(t, func() bool { return queued(ctx, p) == len(tc.want) }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, tc.want, queueIDs(t, ctx, p))
		})
	}
}

// A restored shuffle that can't be rebuilt still continues.
func TestKeepPlayingFollowsAFailedRefill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, writeState(path, savedState{Version: stateVersion, Feed: true,
		Queue: QueueState{Items: []Item{{UID: 1, Track: source.Track{Library: "l", ID: "a"}}}, Index: 0, Origin: Origin{Kind: "tracks"}}}))
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	p, ctx := castPlayer(t, Config{Options: opts, StatePath: path,
		Refeed: func(context.Context, Origin) (Feed, error) { return nil, errors.New("gone") },
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			return tracks("x"), nil, nil
		}})
	require.NoError(t, p.Resume(ctx))
	require.Eventually(t, func() bool { return queued(ctx, p) == 2 }, testenv.Wait, 5*time.Millisecond)
}
