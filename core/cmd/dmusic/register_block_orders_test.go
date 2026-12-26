package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/source"
)

var orderEvents = []string{"block", "unblock", "undo", "like", "offline", "fail", "syncOff", "syncOn"}

// orderLength is how many events a sequence has at most.
var orderLength = 4

// longer are orders that once went wrong and need more events than that.
var longer = [][]string{
	{"block", "offline", "unblock", "block", "unblock"},
	{"block", "offline", "syncOff", "unblock", "syncOn"},
}

// orders are all sequences of up to n events, without those holding a step
// that can't happen or changes nothing.
func orders(n int) [][]string {
	var out [][]string
	var add func(seq []string, blocked, offline, sync, failing bool)
	add = func(seq []string, blocked, offline, sync, failing bool) {
		if len(seq) > 0 {
			out = append(out, seq)
		}
		if len(seq) == n {
			return
		}
		for _, e := range orderEvents {
			b, o, s, f := blocked, offline, sync, failing
			switch e {
			case "block":
				b = true
			case "unblock", "undo":
				if !blocked {
					continue
				}
				b = false
			case "like":
				b = false
			case "offline":
				if offline {
					continue
				}
				o = true
			case "fail":
				if failing {
					continue
				}
				f = true
			case "syncOff", "syncOn":
				if sync == (e == "syncOn") {
					continue
				}
				s = e == "syncOn"
			}
			add(append(slices.Clone(seq), e), b, o, s, f)
		}
	}
	add(nil, false, false, true, false)
	return out
}

// sync switches Sync favorites the way Settings does.
func (b *blockRig) sync(t testing.TB, lib string, on bool) {
	b.call(t, "libraries.setOptions", map[string]any{"library": lib, "syncFavorites": on})
}

func (b *blockRig) online(t testing.TB, lib string, on bool) {
	b.acc.set(!on, false)
	_, err := b.libs.Retry(t.Context(), lib)
	require.NoError(t, err)
}

func (b *blockRig) shown(t testing.TB, track source.Track) bool {
	ts := []source.Track{{Library: track.Library, ID: track.ID}}
	b.libs.Refresh(t.Context(), ts)
	return ts[0].Favorite
}

// flush sends what waits. Turning Sync favorites on also reads the account's
// likes into the app, which walk does here.
func (b *blockRig) flush(t testing.TB, track source.Track, walk bool) {
	ipc.FlushMarks(t.Context(), b.deps)
	if liked, _ := b.acc.holds(track.ID); walk && liked && !b.deps.Marks.Has(track.Library, source.ItemTrack, track.ID) {
		on := true
		b.libs.MarkChanged(t.Context(), track.Library, source.ItemTrack, track.ID, &on, nil)
	}
}

func TestTheAccountEndsUpAsTheAppShowsItInEveryOrder(t *testing.T) {
	all := append(orders(orderLength), longer...)
	b := newBlockRigOf(t, len(all)/10+1)
	lib := b.tracks[0].Library
	for n, seq := range all {
		track := b.tracks[n]
		// unread says the likes haven't been read since Sync favorites came on.
		offline, synced, taken, unread := false, true, false, false
		for _, e := range seq {
			switch e {
			case "block":
				taken = b.shown(t, track)
				b.call(t, "blocked.addSong", map[string]any{"library": lib, "id": track.ID, "favorite": taken})
			case "unblock":
				b.unblock(t, track)
			case "undo":
				b.unblock(t, track)
				if taken {
					_ = call(false, "marks.setFavorite", map[string]any{"library": lib, "kind": "track", "id": track.ID, "favorite": true}, nil)
				}
			case "like":
				// A refused heart is reported and changes nothing.
				_ = call(false, "marks.setFavorite", map[string]any{"library": lib, "kind": "track", "id": track.ID, "favorite": true}, nil)
			case "offline":
				offline = true
				b.online(t, lib, false)
			case "fail":
				b.acc.mu.Lock()
				b.acc.failNext = true
				b.acc.mu.Unlock()
			case "syncOff":
				synced = false
				b.sync(t, lib, false)
			case "syncOn":
				synced, unread = true, true
				b.sync(t, lib, true)
			}
			b.flush(t, track, unread && !offline)
			unread = unread && offline
		}
		if offline {
			b.online(t, lib, true)
		}
		if !synced {
			b.sync(t, lib, true)
			unread = true
		}
		// A refused request is tried again.
		b.flush(t, track, false)
		b.flush(t, track, unread)
		b.acc.mu.Lock()
		b.acc.failNext = false
		b.acc.mu.Unlock()

		what := strings.Join(seq, ", ")
		liked, disliked := b.acc.holds(track.ID)
		require.Equal(t, b.svc.SongBlocked(track.Ref()), disliked, "disliked after %s", what)
		require.Equal(t, b.shown(t, track), liked, "liked after %s", what)
		require.Zero(t, b.deps.Marks.Len(), "waiting after %s", what)
	}
	assert.Empty(t, b.acc.foreign, "took back a dislike the app never set")
}
