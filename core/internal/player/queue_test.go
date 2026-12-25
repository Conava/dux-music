package player

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func tracks(ids ...string) []source.Track {
	out := make([]source.Track, len(ids))
	for i, id := range ids {
		out[i] = source.Track{Library: "l", ID: id}
	}
	return out
}

func ids(q *Queue) []string {
	var out []string
	for _, it := range q.Items() {
		out = append(out, it.Track.ID)
	}
	return out
}

func current(q *Queue) string {
	it, ok := q.Current()
	if !ok {
		return ""
	}
	return it.Track.ID
}

func TestQueueEdits(t *testing.T) {
	tests := []struct {
		name    string
		start   int
		edit    func(q *Queue) error
		want    []string
		current string
	}{
		{
			name:    "add next inserts after current",
			start:   1,
			edit:    func(q *Queue) error { q.Add(tracks("x", "y"), true); return nil },
			want:    []string{"a", "b", "x", "y", "c"},
			current: "b",
		},
		{
			name:    "add appends",
			start:   0,
			edit:    func(q *Queue) error { q.Add(tracks("x"), false); return nil },
			want:    []string{"a", "b", "c", "x"},
			current: "a",
		},
		{
			name:    "remove before current keeps current",
			start:   2,
			edit:    func(q *Queue) error { _, err := q.Remove(0); return err },
			want:    []string{"b", "c"},
			current: "c",
		},
		{
			name:    "remove current selects the following item",
			start:   1,
			edit:    func(q *Queue) error { _, err := q.Remove(1); return err },
			want:    []string{"a", "c"},
			current: "c",
		},
		{
			name:    "remove last current selects the new last",
			start:   2,
			edit:    func(q *Queue) error { _, err := q.Remove(2); return err },
			want:    []string{"a", "b"},
			current: "b",
		},
		{
			name:    "move current item follows it",
			start:   0,
			edit:    func(q *Queue) error { return q.Move(0, 2) },
			want:    []string{"b", "c", "a"},
			current: "a",
		},
		{
			name:    "keep only the current item",
			start:   1,
			edit:    func(q *Queue) error { q.KeepOnly(q.currentUID()); return nil },
			want:    []string{"b"},
			current: "b",
		},
		{
			name:    "insert before current keeps current",
			start:   1,
			edit:    func(q *Queue) error { q.Insert(tracks("x", "y"), 0); return nil },
			want:    []string{"x", "y", "a", "b", "c"},
			current: "b",
		},
		{
			name:    "insert right after current",
			start:   1,
			edit:    func(q *Queue) error { q.Insert(tracks("x"), 2); return nil },
			want:    []string{"a", "b", "x", "c"},
			current: "b",
		},
		{
			name:    "insert past the end appends",
			start:   2,
			edit:    func(q *Queue) error { q.Insert(tracks("x"), 9); return nil },
			want:    []string{"a", "b", "c", "x"},
			current: "c",
		},
		{
			name:    "insert below zero goes first",
			start:   0,
			edit:    func(q *Queue) error { q.Insert(tracks("x"), -2); return nil },
			want:    []string{"x", "a", "b", "c"},
			current: "a",
		},
		{
			name:    "move across current keeps current",
			start:   1,
			edit:    func(q *Queue) error { return q.Move(2, 0) },
			want:    []string{"c", "a", "b"},
			current: "b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQueue()
			q.Replace(tracks("a", "b", "c"), tt.start, Origin{Kind: "album"})
			require.NoError(t, tt.edit(q))
			assert.Equal(t, tt.want, ids(q))
			assert.Equal(t, tt.current, current(q))
		})
	}
}

func TestQueueRejectsOutOfRange(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b"), 0, Origin{})
	_, err := q.Remove(2)
	assert.Error(t, err)
	assert.Error(t, q.Move(0, 2))
	assert.Error(t, q.Jump(-1))
	assert.Equal(t, []string{"a", "b"}, ids(q))
}

func TestQueueAdvanceAndPeek(t *testing.T) {
	q := NewQueue()
	q.Add(tracks("a", "b"), false)
	assert.Equal(t, "a", current(q), "an empty queue selects the first added item")
	next, ok := q.Peek()
	require.True(t, ok)
	assert.Equal(t, "b", next.Track.ID)
	require.True(t, q.Advance())
	_, ok = q.Peek()
	assert.False(t, ok)
	assert.False(t, q.Advance(), "advancing past the end stays on the last item")
	assert.Equal(t, "b", current(q))
}

func TestShuffleKeepsCurrentAndRestoresOrder(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b", "c", "d", "e", "f"), 2, Origin{Kind: "album"})
	q.SetShuffle(true)
	assert.Equal(t, "c", current(q))
	assert.Equal(t, 0, q.Index(), "the current track leads the shuffled queue")
	assert.ElementsMatch(t, []string{"a", "b", "c", "d", "e", "f"}, ids(q))

	q.Add(tracks("n"), true)
	q.SetShuffle(false)
	assert.Equal(t, []string{"a", "b", "c", "n", "d", "e", "f"}, ids(q), "play next while shuffled lands after the current track")
	assert.Equal(t, "c", current(q))
}

// State version 1 saved a shuffle mode; both ways of on restore as on.
func TestOldShuffleModesRestoreAsOn(t *testing.T) {
	for raw, want := range map[string]bool{`"tracks"`: true, `"albums"`: true, `"off"`: false, `true`: true, `false`: false} {
		var st QueueState
		require.NoError(t, json.Unmarshal([]byte(`{"items":[{"uid":1,"track":{"library":"l","id":"a"}},{"uid":2,"track":{"library":"l","id":"b"}}],"index":0,"shuffle":`+raw+`}`), &st))
		q := NewQueue()
		q.Restore(st)
		assert.Equal(t, want, q.Shuffle(), raw)
		q.SetShuffle(false)
		assert.Equal(t, []string{"a", "b"}, ids(q), raw)
	}
}

func TestRepeatAllWraps(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b"), 1, Origin{})
	require.NoError(t, q.SetRepeat(RepeatAll))
	next, ok := q.Peek()
	require.True(t, ok)
	assert.Equal(t, "a", next.Track.ID)
	require.True(t, q.Advance())
	assert.Equal(t, "a", current(q))
	assert.Error(t, q.SetRepeat("sometimes"))
}

func TestOriginTurnsModifiedOnEdits(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b"), 0, Origin{Kind: "playlist", ID: "p1"})
	q.SetShuffle(true)
	assert.False(t, q.Origin().Modified, "shuffling is not an edit")
	q.Add(tracks("c"), true)
	assert.True(t, q.Origin().Modified)
	assert.Equal(t, "p1", q.Origin().ID)
}

func TestQueueStateRoundTrip(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b", "c", "d"), 1, Origin{Kind: "album", ID: "x"})
	q.SetShuffle(true)
	require.NoError(t, q.SetRepeat(RepeatOne))

	r := NewQueue()
	r.Restore(q.State())
	assert.Equal(t, ids(q), ids(r))
	assert.Equal(t, current(q), current(r))
	assert.Equal(t, q.Origin(), r.Origin())
	assert.Equal(t, RepeatOne, r.Repeat())
	r.Add(tracks("e"), false)
	assert.NotContains(t, ids(q), "e")
	assert.Equal(t, 5, len(r.State().Orig), "uids keep counting past the restored ones")
	r.SetShuffle(false)
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, ids(r), "unshuffle works after a restore")

	bad := q.State()
	bad.Orig = bad.Orig[:1]
	bad.Repeat = "nonsense"
	r.Restore(bad)
	assert.Equal(t, RepeatOff, r.Repeat())
	r.SetShuffle(false)
	assert.ElementsMatch(t, []string{"a", "b", "c", "d"}, ids(r), "a broken unshuffle order loses no tracks")
}

// Items put in by hand carry Added, through a save and restore; a growing
// shuffle or a new queue doesn't.
func TestQueueMarksTracksAddedByHand(t *testing.T) {
	tests := []struct {
		name string
		edit func(q *Queue)
		want []string // per item: "" none, "hand" Added, "auto" Auto
	}{
		{"new queue", func(q *Queue) {}, []string{"", ""}},
		{"play next", func(q *Queue) { q.Add(tracks("x"), true) }, []string{"", "hand", ""}},
		{"add to queue", func(q *Queue) { q.Add(tracks("x"), false) }, []string{"", "", "hand"}},
		{"growing shuffle", func(q *Queue) { q.Extend(tracks("x")) }, []string{"", "", ""}},
		{"grow", func(q *Queue) { q.Grow(tracks("w"), tracks("x")) }, []string{"", "", "", ""}},
		{"continue", func(q *Queue) { q.ExtendAuto(tracks("x"), nil) }, []string{"", "", "auto"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := newQueue(nil)
			q.Replace(tracks("a", "b"), 0, Origin{})
			tt.edit(q)
			data, err := json.Marshal(q.State())
			require.NoError(t, err)
			var saved QueueState
			require.NoError(t, json.Unmarshal(data, &saved))
			r := newQueue(nil)
			r.Restore(saved)
			var got []string
			for _, it := range r.Items() {
				require.False(t, it.Added && it.Auto)
				switch {
				case it.Added:
					got = append(got, "hand")
				case it.Auto:
					got = append(got, "auto")
				default:
					got = append(got, "")
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// A shuffled list that grows in the background shuffles the new tracks in and
// still restores the list order when shuffle goes off.
func TestShuffledQueueGrowsShuffled(t *testing.T) {
	list := make([]string, 60)
	for i := range list {
		list[i] = "t" + pad(i)
	}
	tests := []struct {
		name          string
		head          [2]int // the part of the list that played first
		before, after [2]int
	}{
		{"grows after the head", [2]int{0, 5}, [2]int{0, 0}, [2]int{5, 60}},
		{"grows on both sides", [2]int{20, 25}, [2]int{0, 20}, [2]int{25, 60}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQueue()
			q.SetShuffle(true)
			q.Replace(tracks(list[tt.head[0]:tt.head[1]]...), -1, Origin{})
			cur := current(q)
			q.Grow(tracks(list[tt.before[0]:tt.before[1]]...), tracks(list[tt.after[0]:tt.after[1]]...))
			assert.Equal(t, cur, current(q))
			assert.Equal(t, 0, q.Index())
			got := ids(q)
			assert.ElementsMatch(t, list, got)
			tail := got[len(got)-(tt.after[1]-tt.after[0]):]
			assert.NotEqual(t, list[tt.after[0]:tt.after[1]], tail, "the grown tracks were appended in list order")
			q.SetShuffle(false)
			assert.Equal(t, list, ids(q))
			assert.Equal(t, cur, current(q))
		})
	}
}

// albumList is n albums of k tracks, listed album by album.
func albumList(n, k int) []source.Track {
	var out []source.Track
	for a := range n {
		for no := 1; no <= k; no++ {
			album := fmt.Sprintf("al%d", a)
			out = append(out, source.Track{Library: "l", ID: fmt.Sprintf("%s-%02d", album, no), Album: album, AlbumID: album, TrackNo: no})
		}
	}
	return out
}

// byAlbum says whether every album plays as one run in track order.
func byAlbum(items []Item) bool {
	done := map[string]bool{}
	for i, it := range items {
		album := it.Track.AlbumID
		if i > 0 && items[i-1].Track.AlbumID == album {
			if it.Track.TrackNo != items[i-1].Track.TrackNo+1 {
				return false
			}
			continue
		}
		if done[album] || it.Track.TrackNo != 1 {
			return false
		}
		if i > 0 {
			done[items[i-1].Track.AlbumID] = true
		}
	}
	return true
}

// What shuffle does follows what the queue was started from: a list of tracks
// is mixed track by track, a list of albums keeps each album in order.
func TestShuffleFollowsWhatTheQueueIsMadeOf(t *testing.T) {
	list := albumList(4, 8)
	origins := []struct {
		name   string
		origin Origin
		albums bool
	}{
		{"a playlist", Origin{Kind: "playlist", ID: "p"}, false},
		{"one album on its own", Origin{Kind: "album", ID: "al0"}, false},
		{"albums", Origin{Kind: "view", ID: "v", Albums: true}, true},
	}
	ways := map[string]func(o Origin) *Queue{
		"the toggle on a running queue": func(o Origin) *Queue {
			q := NewQueue()
			q.Replace(list, 3, o)
			q.SetShuffle(true)
			return q
		},
		"a start that shuffles": func(o Origin) *Queue {
			q := NewQueue()
			q.SetShuffle(true)
			q.Replace(list, -1, o)
			return q
		},
		"a restored queue toggled again": func(o Origin) *Queue {
			q := NewQueue()
			q.Replace(list, 3, o)
			q.SetShuffle(true)
			data, err := json.Marshal(q.State())
			require.NoError(t, err)
			var saved QueueState
			require.NoError(t, json.Unmarshal(data, &saved))
			r := NewQueue()
			r.Restore(saved)
			r.SetShuffle(false)
			r.SetShuffle(true)
			return r
		},
		"a list that arrives in pieces": func(o Origin) *Queue {
			q := NewQueue()
			q.SetShuffle(true)
			q.Replace(list[10:13], -1, o)
			q.Grow(list[:10], list[13:20])
			q.Grow(nil, list[20:])
			return q
		},
	}
	for way, start := range ways {
		for _, o := range origins {
			t.Run(way+"/"+o.name, func(t *testing.T) {
				q := start(o.origin)
				require.Len(t, q.Items(), len(list))
				assert.Equal(t, o.albums, byAlbum(q.Items()), "albums stay in track order, one after another")
				q.SetShuffle(false)
				assert.Equal(t, trackIDs(list), ids(q), "shuffle off restores the list")
			})
		}
	}
}

func trackIDs(ts []source.Track) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

// Untagged tracks share a made-up album, which is no reason to keep them together.
func TestShuffleByAlbumSplitsUntaggedTracks(t *testing.T) {
	var ts []source.Track
	for n := range 60 {
		ts = append(ts, source.Track{Library: "l", ID: fmt.Sprint(n), Album: source.UnknownAlbum, AlbumID: "x", TrackNo: n})
	}
	q := NewQueue()
	q.Replace(ts, -1, Origin{Kind: "view", Albums: true})
	q.SetShuffle(true)
	assert.False(t, slices.IsSortedFunc(q.Items(), func(a, b Item) int { return a.Track.TrackNo - b.Track.TrackNo }))
}

// Tracks the user adds to a shuffled queue land where they always do, by
// albums or by tracks, and survive turning shuffle off.
func TestAddingByHandWhileShuffledByAlbum(t *testing.T) {
	for _, albums := range []bool{false, true} {
		q := NewQueue()
		q.Replace(albumList(3, 4), 5, Origin{Kind: "view", Albums: albums})
		q.SetShuffle(true)
		cur := current(q)
		q.Add(tracks("next"), true)
		q.Add(tracks("last"), false)
		items := ids(q)
		assert.Equal(t, cur, current(q))
		assert.Equal(t, "next", items[q.Index()+1], "play next follows the current track")
		assert.Equal(t, "last", items[len(items)-1], "add to queue goes to the end")
		q.SetShuffle(false)
		assert.Contains(t, ids(q), "next")
		assert.Contains(t, ids(q), "last")
		assert.Equal(t, cur, current(q))
	}
}

func TestQueueDropLibrary(t *testing.T) {
	mixed := func(cur int) *Queue {
		q := NewQueue()
		ts := tracks("a", "b", "c", "d", "e")
		for _, i := range []int{1, 2} {
			ts[i].Library = "gone"
		}
		q.Replace(ts, cur, Origin{Kind: "album"})
		return q
	}
	tests := []struct {
		name                  string
		cur                   int
		wantIDs               []string
		wantCur               string
		curDropped, noneAfter bool
	}{
		{"current from another library stays", 3, []string{"a", "d", "e"}, "d", false, false},
		{"dropped current moves to the next remaining", 1, []string{"a", "d", "e"}, "d", true, false},
		{"dropped current in a run moves to the next remaining", 2, []string{"a", "d", "e"}, "d", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := mixed(tt.cur)
			removed, dropped, none := q.DropLibrary("gone")
			assert.True(t, removed)
			assert.Equal(t, tt.curDropped, dropped)
			assert.Equal(t, tt.noneAfter, none)
			assert.Equal(t, tt.wantIDs, ids(q))
			assert.Equal(t, tt.wantCur, current(q))
			assert.True(t, q.Origin().Modified)
		})
	}

	t.Run("only earlier items remain", func(t *testing.T) {
		q := NewQueue()
		ts := tracks("a", "b", "c")
		ts[1].Library, ts[2].Library = "gone", "gone"
		q.Replace(ts, 2, Origin{Kind: "album"})
		_, dropped, none := q.DropLibrary("gone")
		assert.True(t, dropped)
		assert.True(t, none)
		assert.Equal(t, "a", current(q))
	})

	t.Run("nothing from the library is a no-op", func(t *testing.T) {
		q := mixed(0)
		removed, _, _ := q.DropLibrary("other")
		assert.False(t, removed)
		assert.Equal(t, []string{"a", "b", "c", "d", "e"}, ids(q))
		assert.False(t, q.Origin().Modified)
	})

	t.Run("shuffled order stays consistent", func(t *testing.T) {
		q := mixed(0)
		q.SetShuffle(true)
		q.DropLibrary("gone")
		assert.ElementsMatch(t, []string{"a", "d", "e"}, ids(q))
		assert.Equal(t, "a", current(q))
		q.SetShuffle(false)
		assert.Equal(t, []string{"a", "d", "e"}, ids(q))
	})

	t.Run("everything dropped leaves an empty queue", func(t *testing.T) {
		q := NewQueue()
		ts := tracks("a")
		ts[0].Library = "gone"
		q.Replace(ts, 0, Origin{})
		_, dropped, none := q.DropLibrary("gone")
		assert.True(t, dropped)
		assert.True(t, none)
		assert.Equal(t, 0, q.Len())
		_, ok := q.Current()
		assert.False(t, ok)
	})
}

// Play next lines picks up after earlier Play next picks that directly
// follow the current item, in the order they were added.
func TestQueuePlayNext(t *testing.T) {
	saveAndRestore := func(t *testing.T, q *Queue) {
		data, err := json.Marshal(q.State())
		require.NoError(t, err)
		var saved QueueState
		require.NoError(t, json.Unmarshal(data, &saved))
		q.Restore(saved)
	}
	pick := func(q *Queue, ids ...string) {
		for _, id := range ids {
			q.Add(tracks(id), true)
		}
	}
	tests := []struct {
		name string
		edit func(t *testing.T, q *Queue)
		want []string
		cur  string
	}{
		{"in order", func(t *testing.T, q *Queue) { pick(q, "x", "y", "z") }, []string{"a", "x", "y", "z", "b", "c", "d"}, "a"},
		{"several tracks at once", func(t *testing.T, q *Queue) {
			q.Add(tracks("x", "y"), true)
			pick(q, "z")
		}, []string{"a", "x", "y", "z", "b", "c", "d"}, "a"},
		{"pick while playing the block", func(t *testing.T, q *Queue) {
			pick(q, "x", "y")
			q.Advance()
			pick(q, "z")
		}, []string{"a", "x", "y", "z", "b", "c", "d"}, "x"},
		{"block played past", func(t *testing.T, q *Queue) {
			pick(q, "x")
			q.Advance()
			q.Advance()
			require.NoError(t, q.Jump(0))
			pick(q, "y")
		}, []string{"a", "y", "x", "b", "c", "d"}, "a"},
		{"moved block item", func(t *testing.T, q *Queue) {
			pick(q, "x", "y", "z")
			require.NoError(t, q.Move(2, 6))
			pick(q, "w")
		}, []string{"a", "x", "z", "w", "b", "c", "d", "y"}, "a"},
		{"after a restart", func(t *testing.T, q *Queue) {
			pick(q, "x", "y")
			saveAndRestore(t, q)
			pick(q, "z")
		}, []string{"a", "x", "y", "z", "b", "c", "d"}, "a"},
		{"new queue starts fresh", func(t *testing.T, q *Queue) {
			pick(q, "x")
			q.Replace(tracks("e", "f"), 0, Origin{})
			pick(q, "y")
		}, []string{"e", "y", "f"}, "e"},
		{"shuffled, in order", func(t *testing.T, q *Queue) {
			q.SetShuffle(true)
			pick(q, "x", "y", "z")
			assert.Equal(t, []string{"a", "x", "y", "z"}, ids(q)[:4], "shuffled order")
			saveAndRestore(t, q)
			q.SetShuffle(false)
		}, []string{"a", "x", "y", "z", "b", "c", "d"}, "a"},
		{"shuffled, then the list grows", func(t *testing.T, q *Queue) {
			q.SetShuffle(true)
			pick(q, "x", "y", "z")
			q.Grow(nil, tracks("e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t"))
			assert.Equal(t, []string{"a", "x", "y", "z"}, ids(q)[:4], "shuffled order")
			q.SetShuffle(false)
		}, []string{"a", "x", "y", "z", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t"}, "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := newQueue(nil)
			q.Replace(tracks("a", "b", "c", "d"), 0, Origin{})
			tt.edit(t, q)
			assert.Equal(t, tt.want, ids(q))
			assert.Equal(t, tt.cur, current(q))
		})
	}
}

// Undo of Clear while shuffled puts the entries back around the current one,
// and shuffle off still finds them in their unshuffled places.
func TestShuffledQueueInsertKeepsListOrder(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("b"), 0, Origin{})
	q.SetShuffle(true)
	q.Insert(tracks("a"), 0)
	q.Insert(tracks("c", "d"), 2)
	assert.Equal(t, []string{"a", "b", "c", "d"}, ids(q))
	q.SetShuffle(false)
	assert.Equal(t, []string{"a", "b", "c", "d"}, ids(q))
	assert.Equal(t, "b", current(q))
}

// Tracks the user adds while the played list still fills up stay behind it.
func TestGrowStaysAheadOfWhatTheUserAdded(t *testing.T) {
	for _, shuffled := range []bool{false, true} {
		q := NewQueue()
		q.SetShuffle(shuffled)
		q.Replace(tracks("c", "d"), 0, Origin{})
		q.Add(tracks("next"), true)
		q.Add(tracks("x", "y"), false)
		q.Grow(nil, tracks("e", "f"))
		q.Add(tracks("z"), false)
		q.Grow(nil, tracks("g"))
		q.Grow(tracks("a", "b"), nil)
		got := ids(q)
		assert.Equal(t, []string{"x", "y", "z"}, got[len(got)-3:], "shuffled %v", shuffled)
		assert.Equal(t, "next", got[slices.Index(got, current(q))+1])
		if shuffled {
			q.SetShuffle(false)
			got = ids(q)
			got = slices.DeleteFunc(got, func(s string) bool { return s == "next" })
			assert.Equal(t, []string{"a", "b", "c", "d", "e", "f", "g", "x", "y", "z"}, got)
			continue
		}
		assert.Equal(t, []string{"a", "b", "c", "next", "d", "e", "f", "g", "x", "y", "z"}, got)
	}
}

// Undo puts a removed track back where it was, also while the played list
// still fills up behind it.
func TestPuttingATrackBackWhileTheListFills(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b", "c"), 0, Origin{})
	q.Add(tracks("x", "y"), false)
	_, err := q.Remove(2)
	require.NoError(t, err)
	q.Insert(tracks("c"), 2)
	q.Grow(nil, tracks("d"))
	assert.Equal(t, []string{"a", "b", "c", "d", "x", "y"}, ids(q))

	_, err = q.Remove(4)
	require.NoError(t, err)
	q.Insert(tracks("x"), 4)
	q.Grow(nil, tracks("e"))
	assert.Equal(t, []string{"a", "b", "c", "d", "e", "x", "y"}, ids(q))

	// the last track of the list, with nothing behind it
	q.Replace(tracks("a", "b"), 0, Origin{})
	_, err = q.Remove(1)
	require.NoError(t, err)
	q.Insert(tracks("b"), 1)
	q.Grow(nil, tracks("c"))
	assert.Equal(t, []string{"a", "b", "c"}, ids(q))

	// Clear around the current track and its Undo
	q.Replace(tracks("a", "b", "c"), 1, Origin{})
	cur, _ := q.Current()
	q.KeepOnly(cur.UID)
	q.Insert(tracks("a"), 0)
	q.Insert(tracks("c"), 2)
	q.Grow(nil, tracks("d"))
	assert.Equal(t, []string{"a", "b", "c", "d"}, ids(q))
}
