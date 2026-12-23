package player

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func queueIDs(t *testing.T, ctx context.Context, p *Player) []string {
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
		{name: "next at the end continues and plays on", auto: ContinueOff, cur: "c", want: []string{"a", "b", "c"},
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
				Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
					return tracks("a", "b", "c"), nil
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

// Continuing turned on for a queue ends with it.
func TestContinueBelongsToTheQueue(t *testing.T) {
	p, ctx := castPlayer(t, Config{Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
		return nil, nil
	}})
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(t, p.Continue(ctx, ContinueRandom))
	st, _ := p.Status(ctx)
	assert.True(t, st.Continuing)
	require.NoError(t, p.Play(ctx, tracks("b"), 0, Origin{}))
	st, _ = p.Status(ctx)
	assert.False(t, st.Continuing)
}

// Off stops an automatic continue for the queue playing now; a new queue
// follows the setting again.
func TestContinueOffStopsAutoContinue(t *testing.T) {
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	p, ctx := castPlayer(t, Config{Options: opts,
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
			return tracks("x"), nil
		}})
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	st, _ := p.Status(ctx)
	require.True(t, st.Continuing)
	require.NoError(t, p.Continue(ctx, ContinueOff))
	require.NoError(t, p.Jump(ctx, 2))
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, []string{"a", "b", "c"}, queueIDs(t, ctx, p))
	st, _ = p.Status(ctx)
	assert.False(t, st.Continuing)

	require.NoError(t, p.Play(ctx, tracks("d"), 0, Origin{}))
	st, _ = p.Status(ctx)
	assert.True(t, st.Continuing)
}

func TestContinueRejectsAnUnknownMode(t *testing.T) {
	p, ctx := castPlayer(t, Config{})
	err := p.Continue(ctx, "sometimes")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "similar")
	assert.Contains(t, err.Error(), "off")
}

// Real mpv: Next after the queue played out continues it and plays.
func TestNextAfterTheEndContinues(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range []string{"a", "b"} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], 0.4)
	}
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res,
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
			return tracks("b"), nil
		}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{Kind: "track"}))
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.State == StateStopped
	}, testenv.Wait, 20*time.Millisecond, "the queue did not end")
	require.NoError(t, p.Next(ctx))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, "b", st.Track.ID)
	assert.Equal(t, StatePlaying, st.State)
	assert.True(t, st.Continuing)
}

// A continue that answers after the queue was replaced leaves the new queue
// alone.
func TestLateContinueLeavesANewQueueAlone(t *testing.T) {
	release := make(chan struct{})
	p, ctx := castPlayer(t, Config{Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
		<-release
		return tracks("x", "y"), nil
	}})
	require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	done := make(chan error, 1)
	go func() { done <- p.Next(ctx) }()
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.Continuing
	}, testenv.Wait, 5*time.Millisecond)
	require.NoError(t, p.Play(ctx, tracks("c", "d", "e"), 0, Origin{}))
	close(release)
	require.NoError(t, <-done)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, "c", st.Track.ID)
	assert.Equal(t, []string{"c", "d", "e"}, queueIDs(t, ctx, p))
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
				Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
					if calls.Add(1) == 1 {
						return nil, tc.first
					}
					return tracks("c"), nil
				}})
			require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
			require.Eventually(t, func() bool {
				var feeding bool
				err := p.do(ctx, func(context.Context) error { feeding = p.feeding; return nil })
				return err == nil && calls.Load() >= 1 && !feeding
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

// A background continue still fetching when continuing is switched off adds
// nothing to the queue.
func TestContinueOffDuringAFetchAddsNothing(t *testing.T) {
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	started := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	p, ctx := castPlayer(t, Config{Options: opts,
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
			if once.CompareAndSwap(false, true) {
				close(started)
			}
			<-release
			return tracks("x"), nil
		}})
	require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	select {
	case <-started:
	case <-time.After(testenv.Wait):
		t.Fatal("the continue never started")
	}
	require.NoError(t, p.Continue(ctx, ContinueOff))
	close(release)
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, []string{"a", "b"}, queueIDs(t, ctx, p))
}

// A library removed while a continue is being fetched adds none of its tracks.
func TestContinueSkipsALibraryRemovedMeanwhile(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	p, ctx := castPlayer(t, Config{Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
		close(started)
		<-release
		return []source.Track{{Library: "gone", ID: "x"}, {Library: "l", ID: "y"}}, nil
	}})
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(t, p.Continue(ctx, ContinueRandom))
	<-started
	require.NoError(t, p.DropLibrary(ctx, "gone"))
	close(release)
	require.Eventually(t, func() bool { return queued(ctx, p) == 2 }, testenv.Wait, 10*time.Millisecond)
	assert.Equal(t, []string{"a", "y"}, queueIDs(t, ctx, p))
}

// Clear leaves the queue empty and turns continuing off for it, whatever was
// being fetched; Undo brings both back, and a new queue follows the setting.
func TestClearStopsContinuing(t *testing.T) {
	setup := func(t *testing.T, mode string, continues func() []source.Track) (*Player, context.Context) {
		opts := DefaultOptions()
		opts.AutoContinue = mode
		p, ctx := castPlayer(t, Config{Options: opts,
			Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
				return continues(), nil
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
