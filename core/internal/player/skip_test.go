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

	"github.com/duxlabs-dev/dux-music/core/internal/shuffle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type skipper map[string]bool

func (s skipper) Stream(_ context.Context, _ source.Ref) (Stream, error) { return Stream{}, nil }
func (s skipper) Skip(ref source.Ref) bool                               { return s[ref.ID] }
func (s skipper) Failed(source.Ref, func()) bool                         { return false }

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
				require.NoError(t, p.PlayShuffled(ctx, tracks("a", "b", "c"), Origin{}, StartPlaying))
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

// outage is a library that can't play the ids in down. A track that fails to
// load has its library checked, which finds what lost says.
type outage struct {
	mu         sync.Mutex
	down, lost map[string]bool
}

func idSet(list ...string) map[string]bool {
	out := map[string]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out
}

func (o *outage) set(down ...string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = idSet(down...)
}

func (o *outage) Stream(context.Context, source.Ref) (Stream, error) { return Stream{}, nil }

func (o *outage) Skip(ref source.Ref) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.down[ref.ID]
}

func (o *outage) Failed(_ source.Ref, recheck func()) bool {
	go func() {
		o.mu.Lock()
		o.down = o.lost
		o.mu.Unlock()
		recheck()
	}()
	return true
}

// outagePlayer casts to a fake remote from a library behind an outage.
func outagePlayer(t testing.TB, o *outage, publish func(string, any)) (*Player, *fakeRemote, context.Context) {
	t.Helper()
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: o, Publish: publish})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	return p, r, ctx
}

func playing(t testing.TB, ctx context.Context, p *Player) string {
	t.Helper()
	st, err := p.Status(ctx)
	require.NoError(t, err)
	require.NotNil(t, st.Track)
	return st.Track.ID
}

func TestAQueueOutlivesALibraryThatGoesDown(t *testing.T) {
	s := testenv.NewSteps(t)
	o := &outage{lost: idSet("a", "b")}
	p, r, ctx := outagePlayer(s, o, nil)
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))

	s.Step("a failed track has its library checked, and the queue passes over all of it")
	require.NoError(s, p.do(ctx, func(context.Context) error {
		// mpv reports the current entry failed and moves on to the next.
		p.curEntry, p.nextEntry = 7, 8
		p.onEndFile(message{Event: "end-file", EntryID: 7, Reason: "error"})
		return nil
	}))
	assert.Eventually(s, func() bool {
		st, err := p.Status(ctx)
		return err == nil && st.Track != nil && st.Track.ID == "c"
	}, testenv.Wait, 5*time.Millisecond)

	s.Step("previous goes back over the tracks that can't play")
	o.set("b")
	require.NoError(s, p.Previous(ctx))
	assert.Equal(s, "a", playing(s, ctx, p))

	s.Step("a jump with nothing playable from there is refused and changes nothing")
	o.set("b", "c")
	require.NoError(s, p.Enqueue(ctx, tracks("d"), true))
	o.set("b", "c", "d")
	r.take()
	require.ErrorIs(s, p.Jump(ctx, 2), errNoneCanPlay)
	assert.NotContains(s, r.take(), "stop")
	q, err := p.Queue(ctx)
	require.NoError(s, err)
	assert.Equal(s, 0, q.Index)
	assert.True(s, q.Items[1].Next, "a refused jump keeps the Play next picks waiting")
	assert.Equal(s, "a", playing(s, ctx, p))
}

func TestAPlayThatCannotStartChangesNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	o := &outage{down: idSet("x", "y")}
	p, _, ctx := outagePlayer(s, o, nil)
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
	before, err := p.Queue(ctx)
	require.NoError(s, err)
	unchanged := func(what string) {
		s.Helper()
		after, err := p.Queue(ctx)
		require.NoError(s, err)
		assert.Equal(s, before.Items, after.Items, what)
		assert.Equal(s, before.Index, after.Index, what)
		assert.Equal(s, "b", playing(s, ctx, p), what)
	}

	s.Step("a play of tracks that can't play now is refused")
	require.Error(s, p.Play(ctx, tracks("x", "y"), 0, Origin{}))
	unchanged("play")
	require.Error(s, p.PlayShuffled(ctx, tracks("x", "y"), Origin{}, StartPlaying))
	unchanged("shuffled")

	s.Step("so is a start outside the list")
	require.Error(s, p.Play(ctx, tracks("c", "d"), 7, Origin{}))
	unchanged("out of range")

	s.Step("and a start on a skipped last track")
	require.Error(s, p.Play(ctx, tracks("b", "x"), 1, Origin{}))
	unchanged("skipped last")

	s.Step("unless repeat all wraps round to one that can play")
	require.NoError(s, p.SetRepeat(ctx, RepeatAll))
	require.NoError(s, p.Play(ctx, tracks("b", "x"), 1, Origin{}))
}

func TestPlaybackStopsWhenNothingLeftCanPlay(t *testing.T) {
	for name, leave := range map[string]func(context.Context, *Player) error{
		"the current entry is removed": func(ctx context.Context, p *Player) error { return p.Remove(ctx, 0) },
		"its library is removed":       func(ctx context.Context, p *Player) error { return p.DropLibrary(ctx, "gone") },
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var published QueueSnapshot
			p, r, ctx := outagePlayer(t, &outage{down: idSet("b", "c")}, func(topic string, data any) {
				if q, ok := data.(QueueSnapshot); ok && topic == TopicQueue {
					mu.Lock()
					published = q
					mu.Unlock()
				}
			})
			list := tracks("a", "b", "c")
			list[0].Library = "gone"
			require.NoError(t, p.Play(ctx, list, 0, Origin{}))
			r.take()

			require.ErrorIs(t, leave(ctx, p), errNoneCanPlay)
			assert.Contains(t, r.take(), "stop")
			mu.Lock()
			defer mu.Unlock()
			require.Len(t, published.Items, 2)
			assert.Equal(t, "b", published.Items[0].Track.ID)
		})
	}
}

func TestARemovedLibraryAddsNothingMore(t *testing.T) {
	s := testenv.NewSteps(t)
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
	asked, answer := make(chan struct{}), make(chan struct{})
	p, ctx := castPlayer(s.T, Config{Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
		close(asked)
		<-answer
		return []source.Track{{Library: "gone", ID: "x"}, {Library: "l", ID: "y"}}, nil, nil
	}})
	noneGone := func(what string) {
		s.Helper()
		q, err := p.Queue(ctx)
		require.NoError(s, err)
		for _, it := range q.Items {
			assert.NotEqual(s, "gone", it.Track.Library, what)
		}
	}

	s.Step("a shuffle refill already fetching adds none of its tracks")
	require.NoError(s, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
	n := queued(ctx, p)
	armed.Store(true)
	require.NoError(s, p.Jump(ctx, n-1))
	within(s, started, "no refill")
	require.NoError(s, p.DropLibrary(ctx, "gone"))
	m := queued(ctx, p)
	close(release)
	require.Eventually(s, func() bool { return queued(ctx, p) > m }, testenv.Wait, 10*time.Millisecond, "the refill was not added")
	noneGone("the refill in flight brought the removed library")

	s.Step("the shuffle goes on from the other libraries only")
	// Dropping the playing track ends the cast.
	require.NoError(s, p.SetRemote(ctx, &fakeRemote{}, false))
	for range 4 {
		n := queued(ctx, p)
		require.NoError(s, p.Jump(ctx, n-1))
		require.Eventually(s, func() bool { return queued(ctx, p) > n }, testenv.Wait, 10*time.Millisecond, "the shuffle stopped growing")
	}
	noneGone("a later refill drew from the removed library")

	s.Step("a continue answering after the removal leaves its tracks out")
	require.NoError(s, p.SetRemote(ctx, &fakeRemote{}, false))
	require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(s, p.Continue(ctx, ContinueRandom))
	within(s, asked, "no continue")
	require.NoError(s, p.DropLibrary(ctx, "gone"))
	close(answer)
	require.Eventually(s, func() bool { return queued(ctx, p) == 2 }, testenv.Wait, 10*time.Millisecond)
	assert.Equal(s, []string{"a", "y"}, queueIDs(s, ctx, p))
}

func TestPreviousAndRemoveStartFromTheRightPlace(t *testing.T) {
	s := testenv.NewSteps(t)
	p, ctx := castPlayer(s.T, Config{})
	at := func(pos float64) {
		s.Helper()
		require.NoError(s, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
		q, err := p.Queue(ctx)
		require.NoError(s, err)
		require.NoError(s, p.RemoteUpdate(ctx, q.Items[1].UID, pos, false, -1))
	}

	s.Step("previous goes back within the first 3 s of a track")
	at(2.5)
	require.NoError(s, p.Previous(ctx))
	assert.Equal(s, "a", playing(s, ctx, p))

	s.Step("and restarts it after")
	at(3.5)
	require.NoError(s, p.Previous(ctx))
	assert.Equal(s, "b", playing(s, ctx, p))

	s.Step("removing the stopped current track starts the next from zero")
	at(12)
	require.NoError(s, p.Stop(ctx))
	require.NoError(s, p.Remove(ctx, 1))
	st, err := p.Status(ctx)
	require.NoError(s, err)
	assert.Equal(s, "a", st.Track.ID)
	assert.Zero(s, st.Position)
}
