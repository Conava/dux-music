package player

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// albumTracks are tracks of two letters: the album and the place in it.
func albumTracks(ids ...string) []source.Track {
	out := tracks(ids...)
	for i, id := range ids {
		out[i].AlbumID, out[i].Album, out[i].TrackNo = id[:1], id[:1], int(id[1]-'0')
	}
	return out
}

// What was added with Play next stays right after the current track, in the
// order it was added, whatever happens to the rest of the queue.
func TestPlayNextStaysInFront(t *testing.T) {
	shuffle := func(on bool) func(*testing.T, *Queue) {
		return func(_ *testing.T, q *Queue) { q.SetShuffle(on) }
	}
	restart := func(t *testing.T, q *Queue) {
		data, err := json.Marshal(q.State())
		require.NoError(t, err)
		var saved QueueState
		require.NoError(t, json.Unmarshal(data, &saved))
		q.Restore(saved)
	}
	advance := func(t *testing.T, q *Queue) { require.True(t, q.Advance()) }
	next := func(ids ...string) func(*testing.T, *Queue) {
		return func(_ *testing.T, q *Queue) { q.Add(albumTracks(ids...), true) }
	}
	toLast := func(t *testing.T, q *Queue) { require.NoError(t, q.Jump(q.Len()-1)) }
	for _, tt := range []struct {
		name  string
		steps []func(*testing.T, *Queue)
		want  string
	}{
		{"shuffle turned on", []func(*testing.T, *Queue){next("n1"), next("n2", "n3"), shuffle(true)}, "n1 n2 n3"},
		{"shuffle turned on and off", []func(*testing.T, *Queue){next("n1", "n2"), shuffle(true), shuffle(false)}, "n1 n2"},
		{"on, off and on again", []func(*testing.T, *Queue){next("n1", "n2"), shuffle(true), shuffle(false), shuffle(true)}, "n1 n2"},
		{"shuffled again", []func(*testing.T, *Queue){next("n1", "n2"), shuffle(true), shuffle(true)}, "n1 n2"},
		{"added while shuffled, then off", []func(*testing.T, *Queue){shuffle(true), next("n1"), next("n2"), shuffle(false)}, "n1 n2"},
		{"one of them playing", []func(*testing.T, *Queue){next("n1", "n2", "n3"), advance, shuffle(true)}, "n2 n3"},
		{"one of them playing, then off", []func(*testing.T, *Queue){shuffle(true), next("n1", "n2", "n3"), advance, shuffle(false)}, "n2 n3"},
		{"a restart", []func(*testing.T, *Queue){next("n1", "n2"), shuffle(true), restart}, "n1 n2"},
		{"a restart, then off", []func(*testing.T, *Queue){shuffle(true), next("n1", "n2"), restart, shuffle(false)}, "n1 n2"},
		{"a restart, then on", []func(*testing.T, *Queue){next("n1", "n2"), restart, shuffle(true)}, "n1 n2"},
		{"keep playing adds more", []func(*testing.T, *Queue){shuffle(true), next("n1", "n2"),
			func(_ *testing.T, q *Queue) { q.ExtendAuto(albumTracks("k1", "k2"), nil) }}, "n1 n2"},
		{"the rest of the list arrives", []func(*testing.T, *Queue){shuffle(true), next("n1", "n2"),
			func(_ *testing.T, q *Queue) { q.Grow(albumTracks("a0", "z1"), albumTracks("a9", "b9", "z2")) }}, "n1 n2"},
		{"on the last track, repeat all", []func(*testing.T, *Queue){toLast, next("n1", "n2"), shuffle(true)}, "n1 n2"},
		{"on the last track of a shuffle, repeat all", []func(*testing.T, *Queue){shuffle(true), toLast, next("n1"), next("n2")}, "n1 n2"},
		{"after repeat all came round", []func(*testing.T, *Queue){shuffle(true), toLast, advance, next("n1", "n2"), shuffle(false)}, "n1 n2"},
		{"more after going back", []func(*testing.T, *Queue){toLast, next("n1"),
			func(t *testing.T, q *Queue) { require.True(t, q.Back()) }, next("n2")}, "n1 n2"},
	} {
		for _, albums := range []bool{false, true} {
			for _, start := range []int{0, 2, 7} {
				for range 30 {
					q := NewQueue()
					require.NoError(t, q.SetRepeat(RepeatAll))
					q.Replace(albumTracks("a1", "a2", "a3", "b1", "b2", "b3", "c1", "c2"), start, Origin{Albums: albums})
					for _, step := range tt.steps {
						step(t, q)
					}
					want := strings.Fields(tt.want)
					list, at := ids(q), q.Index()
					require.LessOrEqual(t, at+1+len(want), len(list), tt.name)
					require.Equal(t, want, list[at+1:at+1+len(want)], "%s, albums %t: %v at %d", tt.name, albums, list, at)
					// They play in that order, each once, and the others all follow.
					var played []string
					for range q.Len() {
						require.True(t, q.Advance())
						played = append(played, current(q))
					}
					require.Equal(t, want, played[:len(want)], tt.name)
					slices.Sort(played)
					slices.Sort(list)
					require.Equal(t, list, played, tt.name)
				}
			}
		}
	}
}

// Turning shuffle off still restores the list, and a song played or moved away
// is no longer in front.
func TestShuffleOffRestoresTheListAroundPlayNext(t *testing.T) {
	q := NewQueue()
	q.Replace(tracks("a", "b", "c", "d"), 1, Origin{})
	q.Add(tracks("x", "y", "z"), true)
	require.NoError(t, q.Move(4, 6))
	assert.Equal(t, []string{"a", "b", "x", "y", "c", "d", "z"}, ids(q))
	q.SetShuffle(true)
	assert.Equal(t, []string{"b", "x", "y"}, ids(q)[:3])
	q.SetShuffle(false)
	assert.Equal(t, []string{"a", "b", "x", "y", "c", "d", "z"}, ids(q))
}
