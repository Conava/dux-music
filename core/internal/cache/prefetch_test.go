package cache

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func queueOf(lib, repeat string, ids ...string) player.QueueSnapshot {
	q := player.QueueSnapshot{Repeat: repeat}
	for i, id := range ids {
		q.Items = append(q.Items, player.Item{UID: uint64(i + 1), Track: source.Track{Library: lib, ID: id, Title: id}})
	}
	return q
}

func ids(tracks []source.Track) []string {
	out := []string{}
	for _, t := range tracks {
		out = append(out, t.ID)
	}
	return out
}

func TestUpcoming(t *testing.T) {
	tests := []struct {
		name   string
		repeat string
		queue  []string
		index  int
		n      int
		want   []string
		block  string
	}{
		{"next in order", player.RepeatOff, []string{"a", "b", "c", "d"}, 0, 2, []string{"b", "c"}, ""},
		{"stops at the end", player.RepeatOff, []string{"a", "b", "c"}, 1, 3, []string{"c"}, ""},
		{"last track", player.RepeatOff, []string{"a", "b"}, 1, 1, []string{}, ""},
		{"repeat all wraps", player.RepeatAll, []string{"a", "b", "c"}, 2, 2, []string{"a", "b"}, ""},
		{"repeat all never reaches the current", player.RepeatAll, []string{"a", "b"}, 0, 3, []string{"b"}, ""},
		{"repeat one plays the same file", player.RepeatOne, []string{"a", "b"}, 0, 1, []string{}, ""},
		{"off", player.RepeatOff, []string{"a", "b"}, 0, 0, []string{}, ""},
		{"index past the queue", player.RepeatOff, []string{"a"}, 3, 1, []string{}, ""},
		{"passes over blocked tracks and still counts n", player.RepeatAll, []string{"a", "x", "x", "b", "c"}, 0, 2, []string{"b", "c"}, "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := queueOf("L", tt.repeat, tt.queue...)
			q.Blocked = func(it player.Item) bool { return it.Track.ID == tt.block }
			assert.Equal(t, tt.want, ids(q.Upcoming(tt.index, tt.n)))
		})
	}
}

// pf runs the prefetch worker over a fake server library.
func pf(t *testing.T) (*env, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	e := setup(t, "", nil, nil)
	e.c.Spawn(func() { e.c.runPrefetch(e.c.ctx) })
	return e, ctx
}

func (e *env) at(ctx context.Context, state player.State, index int, q player.QueueSnapshot) {
	q.Index = index
	// Stopping is told first: the new queue alone would still count as playing,
	// and start a download before the stop arrives.
	if state != player.StateStopped {
		e.c.QueueChanged(ctx, q)
	}
	st := player.Status{State: state, Index: index}
	if index < len(q.Items) {
		st.Track = &q.Items[index].Track
	}
	e.c.PlayerChanged(ctx, st)
	if state == player.StateStopped {
		e.c.QueueChanged(ctx, q)
	}
}

// buffer waits until the buffer holds complete copies of want and its
// folder no other file.
func (e *env) buffer(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(want)
	var got []string
	var files []string
	ok := assert.Eventually(t, func() bool {
		e.c.mu.Lock()
		got = []string{}
		for ref, b := range e.c.pre.buf {
			if b.ready {
				got = append(got, ref.ID)
			}
		}
		e.c.mu.Unlock()
		slices.Sort(got)
		files, _ = filepath.Glob(filepath.Join(e.c.cfg.Dir, prefetchDir, "*"))
		return slices.Equal(want, got) && len(files) == len(want)
	}, testenv.Wait, 5*time.Millisecond)
	require.True(t, ok, "buffer %v, files %v, want %v", got, files, want)
}

// ahead is what the worker downloads next, in order.
func (e *env) ahead() []string {
	e.c.mu.Lock()
	defer e.c.mu.Unlock()
	out := []string{}
	for _, ref := range e.c.pre.ahead {
		out = append(out, ref.ID)
	}
	return out
}

func (e *env) hits(id string) int {
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	return e.cat.hits[id]
}

// The buffer follows the queue: the next three tracks are downloaded, the
// current one keeps its copy, and whatever leaves the window is deleted.
func TestPrefetchFollowsTheQueue(t *testing.T) {
	s := testenv.NewSteps(t)
	e, ctx := pf(t)
	e.c.SetPrefetch(ctx, false)
	q := queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d", "f")

	s.Step("a queue that comes before the first status fetches nothing")
	e.c.QueueChanged(ctx, q)
	assert.Empty(s, e.ahead())

	s.Step("nothing is fetched while nothing plays")
	e.at(ctx, player.StateStopped, 0, q)
	assert.Empty(s, e.ahead())

	s.Step("the next three are fetched and play from their copies")
	e.at(ctx, player.StatePlaying, 0, q)
	assert.Equal(s, []string{"b", "c", "d"}, e.ahead())
	e.buffer(s.T, "b", "c", "d")
	st, err := e.m.Stream(ctx, source.Ref{Library: e.lib, ID: "c"})
	require.NoError(s, err)
	assert.True(s, strings.HasPrefix(st.URL, filepath.Join(e.c.cfg.Dir, prefetchDir)))

	s.Step("the window moves with the queue")
	e.at(ctx, player.StatePlaying, 1, q)
	e.buffer(s.T, "b", "c", "d", "f")
	assert.Zero(s, e.hits("a"), "the track playing first streams")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "d", "c", "a"))
	e.buffer(s.T, "d", "c", "a")

	s.Step("stopping empties it, and nothing was fetched twice")
	e.at(ctx, player.StateStopped, 0, q)
	e.buffer(s.T)
	assert.Equal(s, 1, e.hits("b"))
	assert.Equal(s, 1, e.hits("c"))

	s.Step("copies further off don't keep the next track out of a full buffer")
	e.limitTo(120)
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "w", "y", "z"))
	e.buffer(s.T, "w", "y", "z")
	e.at(ctx, player.StatePlaying, 1, queueOf(e.lib, player.RepeatOff, "a", "w", "v", "y", "z"))
	e.buffer(s.T, "w", "v", "y")
	assert.Equal(s, 1, e.hits("z"), "the furthest copy went and isn't fetched again")
}

// A metered connection stops prefetching unless the user allowed it.
// Metered is NetworkManager's NMMetered: 0 unknown, 1 yes, 2 no, 3 guess
// yes, 4 guess no.
func TestPrefetchOnMetered(t *testing.T) {
	s := testenv.NewSteps(t)
	e, ctx := pf(t)
	var onChange func(bool)
	e.c.cfg.WatchMetered = func(_ context.Context, f func(bool)) bool { onChange = f; return true }

	s.Step("only a metered or guessed-metered connection without the setting fetches nothing")
	for _, tt := range []struct {
		onMetered bool
		nm        uint32
		want      int
	}{{false, 0, 3}, {false, 1, 0}, {false, 2, 3}, {false, 3, 0}, {false, 4, 3}, {true, 1, 3}, {true, 3, 3}} {
		assert.Equal(s, tt.want, prefetchCount(tt.onMetered, library.Metered(tt.nm)), "%+v", tt)
	}

	s.Step("on a metered connection nothing is fetched, until it no longer is")
	e.c.SetPrefetch(ctx, false)
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b"))
	assert.Empty(s, e.ahead())
	onChange(false)
	e.buffer(s.T, "b")

	s.Step("the player is told once the lined-up copy is gone")
	file := e.lined(s.T, "b")
	var gone atomic.Bool
	e.c.cfg.Prefetched = func(ref source.Ref) {
		if _, err := os.Stat(file); ref == e.ref("b") && errors.Is(err, fs.ErrNotExist) {
			gone.Store(true)
		}
	}
	onChange(true)
	e.buffer(s.T)
	assert.Eventually(s, gone.Load, testenv.Wait, 5*time.Millisecond)

	s.Step("the setting allows it")
	e.c.SetPrefetch(ctx, true)
	e.buffer(s.T, "b")
}

// A copy that leaves the buffer while an offline rule wants its track
// becomes a cached copy, without a second download, also under a rule that
// came while it was buffered.
func TestPrefetchedCopyGoesToTheCache(t *testing.T) {
	s := testenv.NewSteps(t)
	e, ctx := pf(t)
	e.setRules(s.T, album("A1"))
	e.c.Sync(ctx, e.lib, all)
	e.c.SetPrefetch(ctx, false)

	s.Step("an album rule takes the copy that leaves the buffer")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "x", "a"))
	e.buffer(s.T, "a")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "x"))
	e.buffer(s.T)
	require.Eventually(s, func() bool { return assert.ObjectsAreEqual([]string{"a"}, cached(s.T, e.c)) },
		testenv.Wait, 5*time.Millisecond)
	e.drain(s.T)
	assert.Equal(s, 1, e.hits("a"))
	assert.ElementsMatch(s, []string{"a", "b"}, cached(s.T, e.c))
	st, err := e.m.Stream(ctx, source.Ref{Library: e.lib, ID: "a"})
	require.NoError(s, err)
	_, err = os.Stat(st.URL)
	assert.NoError(s, err, "the cached copy outlives the buffer's")

	s.Step("a rule added while a copy is buffered takes it in as it leaves")
	q := queueOf(e.lib, player.RepeatOff, "x", "c")
	e.at(ctx, player.StatePlaying, 0, q)
	e.buffer(s.T, "c")
	e.setRules(s.T, album("A1"), played(Limit{Songs: 10}))
	e.at(ctx, player.StateStopped, 0, q)
	e.entries(s.T, "a", "b", "c")
	assert.Equal(s, 1, e.hits("c"))

	s.Step("a rule's download that comes up while the copy leaves waits for that copy")
	e.cat.set(func(c *catalog) { c.albums["A9"] = []string{"n"} })
	e.setRules(s.T, album("A9"))
	q = queueOf(e.lib, player.RepeatOff, "a", "n")
	e.at(ctx, player.StatePlaying, 0, q)
	e.buffer(s.T, "n")
	e.c.Sync(ctx, e.lib, all)

	// Keeps the cache from storing the copy.
	e.c.exMu.Lock()
	e.at(ctx, player.StateStopped, 0, q)
	e.c.Spawn(func() { e.c.run(e.c.ctx) })
	time.Sleep(100 * time.Millisecond)
	e.c.exMu.Unlock()
	e.entries(s.T, "a", "b", "c", "n")
	e.buffer(s.T)
	require.Eventually(s, func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		return len(e.c.queue) == 0 && e.c.current == nil && len(e.c.pre.leaving) == 0
	}, testenv.Wait, 5*time.Millisecond)
	assert.Equal(s, 1, e.hits("n"), "only the prefetch downloads it")
}

// A download that is no longer ahead stops: its track left the queue, or
// started playing and streams. While casting nothing is fetched. The tracks
// ahead come one at a time, in play order, and a refused one isn't asked for
// again while it stays further off.
func TestPrefetchStopsWhatIsNoLongerAhead(t *testing.T) {
	s := testenv.NewSteps(t)
	e, ctx := pf(t)
	e.c.SetPrefetch(ctx, false)
	e.cat.set(func(c *catalog) { c.hold["slow"], c.hold["b"] = make(chan struct{}), make(chan struct{}) })

	s.Step("a download that leaves the window stops and the next one starts")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "slow", "c"))
	require.Eventually(s, func() bool { return e.hits("slow") == 1 }, testenv.Wait, 5*time.Millisecond)
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "c"))
	e.buffer(s.T, "c")
	assert.Nil(s, e.c.buffered(source.Ref{Library: e.lib, ID: "slow"}))

	s.Step("a track that starts before its copy is finished is not fetched further")
	q := queueOf(e.lib, player.RepeatOff, "a", "b")
	e.at(ctx, player.StatePlaying, 0, q)
	require.Eventually(s, func() bool { return e.hits("b") == 1 }, testenv.Wait, 5*time.Millisecond)
	e.at(ctx, player.StatePlaying, 1, q)
	assert.Nil(s, e.c.buffered(source.Ref{Library: e.lib, ID: "b"}))
	e.buffer(s.T)

	s.Step("while casting nothing is fetched")
	q = queueOf(e.lib, player.RepeatOff, "a", "d")
	e.c.QueueChanged(ctx, q)
	st := player.Status{State: player.StatePlaying, Track: &q.Items[0].Track, Casting: true}
	e.c.PlayerChanged(ctx, st)
	assert.Empty(s, e.ahead())

	s.Step("taking playback back resumes it")
	st.Casting = false
	e.c.PlayerChanged(ctx, st)
	e.buffer(s.T, "d")
	assert.Zero(s, e.hits("a"))

	e.at(ctx, player.StateStopped, 0, q)
	e.buffer(s.T)
	e.cat.set(func(c *catalog) {
		clear(c.hits)
		c.hold["b"], c.hold["slow"] = make(chan struct{}), make(chan struct{})
	})
	s.Step("one download at a time, in play order")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b", "slow", "d"))
	require.Eventually(s, func() bool { return e.hits("b") == 1 }, testenv.Wait, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(s, e.hits("slow")+e.hits("d"))
	e.cat.set(func(c *catalog) { close(c.hold["b"]) })
	require.Eventually(s, func() bool { return e.hits("slow") == 1 }, testenv.Wait, 5*time.Millisecond)
	assert.Zero(s, e.hits("d"))

	s.Step("a new next track is fetched at once, cutting off one further off")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "x", "slow", "d"))
	require.Eventually(s, func() bool { return e.hits("x") == 1 }, testenv.Wait, 5*time.Millisecond)
	require.Eventually(s, func() bool { return e.hits("slow") == 2 }, testenv.Wait, 5*time.Millisecond, "the one it cut off is asked for again")

	s.Step("a refused track further off is asked for once")
	e.cat.set(func(c *catalog) { c.later = map[string]error{"f": source.ErrTooManyRequests} })
	q = queueOf(e.lib, player.RepeatOff, "a", "x", "f", "g")
	before := e.lookups()
	e.at(ctx, player.StatePlaying, 0, q)
	e.buffer(s.T, "x", "g")
	for range 3 {
		e.at(ctx, player.StatePlaying, 0, q)
	}
	time.Sleep(50 * time.Millisecond)
	assert.Equal(s, before+2, e.lookups(), "f once and g")

	s.Step("as the next track it gets one more try")
	e.cat.set(func(c *catalog) { c.later = nil })
	e.at(ctx, player.StatePlaying, 1, q)
	e.buffer(s.T, "x", "f", "g")
}

func (e *env) entries(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(want)
	var got []string
	require.Eventually(t, func() bool {
		got = cached(t, e.c)
		slices.Sort(got)
		return slices.Equal(want, got)
	}, testenv.Wait, 5*time.Millisecond, "kept %v, want %v", &got, want)
}

// A service that can refuse streams is asked for the tracks further off in
// turns, and not at all while it refuses; the next track waits for neither.
func TestPrefetchPacesTheTracksFurtherOff(t *testing.T) {
	const pause = 300 * time.Millisecond
	e, ctx := pf(t)
	e.c.pause, e.c.poll = pause, 10*time.Millisecond
	e.c.SetPrefetch(ctx, false)
	start := time.Now()
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d"))
	e.buffer(t, "b", "c", "d")
	assert.GreaterOrEqual(t, time.Since(start), pause, "the third waits its turn after the second")

	e.cat.set(func(c *catalog) { c.wait = time.Hour })
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "x", "y", "z"))
	require.Eventually(t, func() bool { return e.hits("x") == 1 }, pause, 5*time.Millisecond, "the next is asked at once")
	time.Sleep(2 * pause)
	assert.Zero(t, e.hits("y")+e.hits("z"))

	e.cat.set(func(c *catalog) { c.wait = 0 })
	e.buffer(t, "x", "y", "z")
}

// While a played rule covers the library, every complete prefetched copy is
// kept, played or not, and its lyrics are asked for; an excluded track stays
// out, and without the rule the copy goes. Kept unplayed copies count in the
// rule's limit, the download as their last use.
func TestPrefetchedCopiesStayUnderAPlayedRule(t *testing.T) {
	for _, tt := range []struct {
		name  string
		rules []Rule
		want  []string
	}{
		{"played rule", []Rule{{Kind: KindPlayed, Limit: &Limit{Songs: 10}}}, []string{"b", "d"}},
		{"no rule", nil, []string{}},
		{"another dynamic rule", []Rule{{Kind: KindMostPlayed, Limit: &Limit{Songs: 10}}}, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx := pf(t)
			var mu sync.Mutex
			stored := map[string]bool{}
			e.c.cfg.Publish = func(topic string, data any) {
				if topic == TopicStored {
					mu.Lock()
					defer mu.Unlock()
					stored[data.(source.Track).ID] = true
				}
			}
			e.setRules(t, tt.rules...)
			e.exclude(t, "c")
			e.c.SetPrefetch(ctx, false)
			e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d"))
			e.buffer(t, "b", "d")
			e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a"))
			e.buffer(t)
			e.entries(t, tt.want...)
			mu.Lock()
			defer mu.Unlock()
			assert.Len(t, stored, len(tt.want))
			for _, id := range tt.want {
				assert.True(t, stored[id], id)
				has, _ := e.c.Has(ctx, source.Ref{Library: e.lib, ID: id})
				assert.True(t, has, id)
			}
		})
	}
	t.Run("the rule's limit counts them", func(t *testing.T) {
		e, ctx := pf(t)
		e.setRules(t, Rule{Kind: KindPlayed, Limit: &Limit{Songs: 2}})
		e.play(t, "old")
		_, err := e.c.db.ExecContext(ctx, "UPDATE entries SET played = 1, used = 1")
		require.NoError(t, err)
		e.c.SetPrefetch(ctx, false)
		e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b", "c"))
		e.entries(t, "b", "c")
	})
}

func (e *env) exclude(t *testing.T, id string) {
	t.Helper()
	e.c.mu.Lock()
	defer e.c.mu.Unlock()
	e.c.excluded[source.Ref{Library: e.lib, ID: id}] = true
}
