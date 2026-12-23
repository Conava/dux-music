package player

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/shuffle"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

type skipper map[string]bool

func (s skipper) Stream(_ context.Context, _ source.Ref) (Stream, error) { return Stream{}, nil }
func (s skipper) Skip(ref source.Ref) bool                               { return s[ref.ID] }
func (s skipper) Failed(source.Ref, func())                              {}

func TestQueueSkipsUnavailable(t *testing.T) {
	tests := []struct {
		name   string
		skip   skipper
		repeat string
		want   []string // current after each Advance, until it fails
	}{
		{"passes over", skipper{"b": true, "c": true}, RepeatOff, []string{"d"}},
		{"end", skipper{"b": true, "c": true, "d": true}, RepeatOff, nil},
		{"wraps with repeat all", skipper{"c": true, "d": true}, RepeatAll, []string{"b", "a", "b"}},
		{"nothing playable", skipper{"a": true, "b": true, "c": true, "d": true}, RepeatAll, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := newQueue(tt.skip)
			q.Replace(tracks("a", "b", "c", "d"), 0, Origin{})
			_ = q.SetRepeat(tt.repeat)
			var got []string
			for len(got) < len(tt.want) && q.Advance() {
				got = append(got, current(q))
			}
			assert.Equal(t, tt.want, got)
			if len(tt.want) == 0 {
				assert.False(t, q.Advance())
			}
		})
	}
}

// failer is a library whose server turns out to be down once a track fails.
type failer struct {
	mu   sync.Mutex
	down bool
}

func (f *failer) Stream(context.Context, source.Ref) (Stream, error) { return Stream{}, nil }
func (f *failer) Skip(ref source.Ref) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.down && ref.ID != "c"
}
func (f *failer) Failed(_ source.Ref, recheck func()) {
	go func() {
		f.mu.Lock()
		f.down = true
		f.mu.Unlock()
		recheck()
	}()
}

// A track that fails to load has its library checked; once that says the
// library is down, the queue moves past its tracks instead of trying each.
func TestFailedTrackRechecksTheQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &failer{}
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: f})
	run(t, ctx, p)
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	require.NoError(t, p.do(ctx, func(context.Context) error {
		// mpv reports the current entry failed and moves on to the next.
		p.curEntry, p.nextEntry = 7, 8
		p.onEndFile(message{Event: "end-file", EntryID: 7, Reason: "error"})
		return nil
	}))
	assert.Eventually(t, func() bool {
		st, err := p.Status(ctx)
		return err == nil && st.Track != nil && st.Track.ID == "c"
	}, testenv.Wait, 5*time.Millisecond)
}

// Plain play puts the list in order and turns shuffle off; PlayShuffled turns it on.
func TestPlayTurnsShuffleOff(t *testing.T) {
	tests := []struct {
		name     string
		before   bool
		shuffled bool
		want     bool
	}{
		{"play after shuffle", true, false, false},
		{"play without shuffle", false, false, false},
		{"shuffled play", false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{}})
			run(t, ctx, p)
			require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
			require.NoError(t, p.SetShuffle(ctx, tt.before))
			if tt.shuffled {
				require.NoError(t, p.PlayShuffled(ctx, tracks("a", "b", "c"), Origin{}))
			} else {
				require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
			}
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.want, st.Shuffle)
			if !tt.shuffled {
				q, err := p.Queue(ctx)
				require.NoError(t, err)
				assert.Equal(t, "b", st.Track.ID)
				assert.Len(t, q.Items, 3)
			}
		})
	}
}

// A stop-after rule on an entry the queue passes over still stops playback
// at that place.
func TestStopAfterAPassedOverEntry(t *testing.T) {
	tests := []struct {
		name string
		skip skipper
		cur  int
		rule string
		want bool
	}{
		{"entry skipped ahead", skipper{"c": true}, 1, "c", true},
		{"entry playable ahead", skipper{}, 1, "c", false},
		{"other entry skipped", skipper{"c": true}, 1, "d", false},
		{"skipped entry behind", skipper{"a": true}, 1, "a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: tt.skip})
			items := tracks("a", "b", "c", "d")
			p.queue.Replace(items, tt.cur, Origin{})
			var uid uint64
			for _, it := range p.queue.Items() {
				if it.Track.ID == tt.rule {
					uid = it.UID
				}
			}
			p.setSleep(Sleep{Mode: SleepAfterEntry, Entry: uid})
			assert.Equal(t, tt.want, p.stopsAtEnd())
		})
	}
}

// A play whose tracks can't play now is refused before the queue that is
// playing is replaced.
func TestPlayRefusedKeepsTheQueue(t *testing.T) {
	tests := []struct {
		name string
		play func(p *Player) error
	}{
		{"play", func(p *Player) error {
			return p.Play(context.Background(), tracks("x", "y"), 0, Origin{})
		}},
		{"shuffled", func(p *Player) error {
			return p.PlayShuffled(context.Background(), tracks("x", "y"), Origin{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{"x": true, "y": true}})
			run(t, ctx, p)
			require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
			require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
			before, err := p.Queue(ctx)
			require.NoError(t, err)

			require.Error(t, tt.play(p))

			after, err := p.Queue(ctx)
			require.NoError(t, err)
			assert.Equal(t, before.Items, after.Items)
			assert.Equal(t, before.Index, after.Index)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, "b", st.Track.ID)
		})
	}
}

// Under repeat all the queue wraps, so a start on a skipped last track is
// accepted when an earlier one can play.
func TestPlayStartingOnSkippedTrackWraps(t *testing.T) {
	tests := []struct {
		name   string
		repeat string
		ok     bool
	}{
		{"repeat all", RepeatAll, true},
		{"repeat off", RepeatOff, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{"x": true}})
			run(t, ctx, p)
			require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
			require.NoError(t, p.SetRepeat(ctx, tt.repeat))
			err := p.Play(ctx, tracks("b", "x"), 1, Origin{})
			if tt.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

// A dropped current track with nothing playable after it stops playback
// instead of leaving the removed library's track playing.
func TestDropLibraryStopsWhenNothingCanPlay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{"b": true, "c": true}})
	run(t, ctx, p)
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	list := tracks("a", "b", "c")
	list[0].Library = "gone"
	require.NoError(t, p.Play(ctx, list, 0, Origin{}))
	r.take()

	require.ErrorIs(t, p.DropLibrary(ctx, "gone"), errNoneCanPlay)
	assert.Contains(t, r.take(), "stop")
}

// A shuffle over several libraries stops drawing from a removed one while
// the others keep it going.
func TestDropLibraryLeavesTheShuffleFeed(t *testing.T) {
	lib := func(id string) shuffle.Pool {
		return shuffle.Pool{Library: id, Name: id, Total: 5000, Fetch: func(_ context.Context, n int) ([]source.Track, error) {
			out := make([]source.Track, n)
			for i := range out {
				out[i] = source.Track{Library: id, ID: fmt.Sprint(rand.IntN(5000))}
			}
			return out, nil
		}}
	}
	feed := shuffle.New([]shuffle.Pool{lib("keep"), lib("gone")}, rand.New(rand.NewPCG(1, 2)))
	p, ctx := castPlayer(t, Config{})
	require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}))
	require.NoError(t, p.DropLibrary(ctx, "gone"))
	for range 4 {
		q, err := p.Queue(ctx)
		require.NoError(t, err)
		n := len(q.Items)
		require.NoError(t, p.Jump(ctx, n-1))
		require.Eventually(t, func() bool {
			q, _ := p.Queue(ctx)
			return len(q.Items) > n
		}, testenv.Wait, 10*time.Millisecond, "the shuffle stopped growing")
	}
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	for _, it := range q.Items {
		assert.NotEqual(t, "gone", it.Track.Library, "a refill drew from the removed library")
	}
}

// A refill already fetching when its library is removed adds none of the
// tracks that fetch brings.
func TestDropLibraryFiltersARefillInFlight(t *testing.T) {
	var armed atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	lib := func(id string, block bool) shuffle.Pool {
		return shuffle.Pool{Library: id, Name: id, Total: 5000, Fetch: func(_ context.Context, n int) ([]source.Track, error) {
			if block && armed.CompareAndSwap(true, false) {
				close(started)
				<-release
			}
			out := make([]source.Track, min(n, 5))
			for i := range out {
				out[i] = source.Track{Library: id, ID: fmt.Sprint(rand.IntN(5000))}
			}
			return out, nil
		}}
	}
	feed := shuffle.New([]shuffle.Pool{lib("keep", false), lib("gone", true)}, rand.New(rand.NewPCG(1, 2)))
	p, ctx := castPlayer(t, Config{})
	require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}))
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	n := len(q.Items)

	armed.Store(true)
	require.NoError(t, p.Jump(ctx, n-1))
	<-started
	require.NoError(t, p.DropLibrary(ctx, "gone"))
	m := queued(ctx, p)
	close(release)
	require.Eventually(t, func() bool { return queued(ctx, p) > m }, testenv.Wait, 10*time.Millisecond, "the refill was not added")
	q, err = p.Queue(ctx)
	require.NoError(t, err)
	for _, it := range q.Items {
		assert.NotEqual(t, "gone", it.Track.Library, "the refill in flight brought the removed library")
	}
}

func TestRemoveCurrentStopsWhenNothingCanPlay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var published QueueSnapshot
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{"b": true, "c": true},
		Publish: func(topic string, data any) {
			if q, ok := data.(QueueSnapshot); ok && topic == TopicQueue {
				mu.Lock()
				published = q
				mu.Unlock()
			}
		}})
	run(t, ctx, p)
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	r.take()

	require.ErrorIs(t, p.Remove(ctx, 0), errNoneCanPlay)
	assert.Contains(t, r.take(), "stop")
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, published.Items, 2)
	assert.Equal(t, "b", published.Items[0].Track.ID)
}

// A jump to a track with nothing playable from there on is refused and the
// current track keeps playing.
func TestJumpRefusedWhenNothingCanPlay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: skipper{"b": true, "c": true}})
	run(t, ctx, p)
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	require.NoError(t, p.Enqueue(ctx, tracks("d"), true))
	r.take()

	require.ErrorIs(t, p.Jump(ctx, 2), errNoneCanPlay)
	assert.NotContains(t, r.take(), "stop")
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, q.Index)
	assert.True(t, q.Items[1].Next, "a refused jump keeps the Play next picks waiting")
}
