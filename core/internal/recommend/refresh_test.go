package recommend

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func (l *listener) refresh() map[string]Shelf {
	h, err := l.svc.Refresh(l.t.Context(), "")
	require.NoError(l.t, err)
	out := map[string]Shelf{}
	for _, s := range h.Shelves {
		out[s.ID] = s
	}
	return out
}

func keys(s Shelf) (out []itemKey) {
	for _, it := range s.Items {
		out = append(out, it.key())
	}
	return out
}

func shared(a, b Shelf) (n int) {
	for _, k := range keys(a) {
		if slices.Contains(keys(b), k) {
			n++
		}
	}
	return n
}

func TestARefreshDrawsOtherItemsAndKeepsThem(t *testing.T) {
	for name, record := range map[string]bool{"stored": true, "only remembered": false} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			l := newListener(t, 150, Online{})
			l.imports(l.shop.order[:600], 6, 100)
			l.shop.favorites.Tracks = l.shop.order[:40]
			if !record {
				l.store.Recording = func() (bool, bool) { return true, false }
			}
			first := l.home()

			s.Step("other items, as many as before")
			next := l.refresh()
			for _, id := range []string{ShelfBecause, ShelfDiscover, ShelfForgotten, ShelfWeekly} {
				require.Contains(s, first, id)
				assert.Len(s, next[id].Items, len(first[id].Items), id)
				assert.LessOrEqual(s, shared(first[id], next[id]), len(first[id].Items)/4, id)
			}
			assert.NotEqual(s, first[ShelfBecause].Seed, next[ShelfBecause].Seed)

			s.Step("they stay for the day")
			l.pass(time.Hour)
			assert.Equal(s, next, l.home())
			if record {
				l.restart(Online{})
				assert.Equal(s, next, l.home(), "also after a restart")
			}

			s.Step("an Undo from before a refresh leaves the refreshed shelves")
			unwanted := Artist{Artist: artistOf(next[ShelfForgotten].Items[0])}
			require.NoError(s, l.svc.Less(t.Context(), unwanted))
			drawn := l.refresh()[ShelfForgotten]
			require.NoError(s, l.svc.Undo(t.Context(), unwanted))
			after := l.home()[ShelfForgotten]
			assert.Subset(s, keys(after), keys(drawn))
		})
	}
}

// Two artists' songs can fill a place each twice, so 16 candidates stand for 12 places.
func TestARefreshPrefersWhatDoesntShow(t *testing.T) {
	l := newListener(t, 8, Online{})
	var forgotten []source.Track
	for i, t := range l.shop.order {
		if i%shopTracks < 1 {
			forgotten = append(forgotten, t)
		}
	}
	require.Len(t, forgotten, 16)
	l.imports(forgotten, 6, 100)
	first := l.home()[ShelfForgotten]
	require.Len(t, first.Items, 12)
	next := l.refresh()[ShelfForgotten]
	require.Len(t, next.Items, 12, "songs come back when there are too few others")
	assert.Equal(t, 8, shared(first, next), "all four that didn't show are there")
}

func TestARefreshGoesOnThroughNewReleases(t *testing.T) {
	for name, blocked := range map[string]int{"all showable": 0, "one artist blocked": 1} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			l := newListener(t, 30, Online{})
			year := l.clock().Year()
			for a := range 30 {
				require.NoError(s, l.store.SeenReleases(t.Context(), "l", fmt.Sprintf("ar%d", a), []source.Album{{ID: fmt.Sprintf("new%d", a), Name: fmt.Sprintf("new %d", a), Artist: fmt.Sprintf("artist %d", a), ArtistID: fmt.Sprintf("ar%d", a), Year: year}}))
			}
			if blocked > 0 {
				require.NoError(s, l.svc.BlockArtist(t.Context(), Artist{Artist: "artist 3"}))
			}
			seen := map[itemKey]bool{}
			note := func(shelf Shelf) {
				require.Len(s, shelf.Items, 12)
				for _, k := range keys(shelf) {
					seen[k] = true
				}
			}
			first := l.home()[ShelfNewReleases]
			note(first)
			second := l.refresh()[ShelfNewReleases]
			note(second)
			assert.Zero(s, shared(first, second))

			s.Step("the drawn ones stay through later builds and a restart")
			l.restart(Online{})
			assert.Equal(s, second, l.home()[ShelfNewReleases])

			s.Step("the third one reaches the rest, then the round starts again")
			note(l.refresh()[ShelfNewReleases])
			assert.Len(s, seen, 30-blocked)
			last := Shelf{}
			for range 4 {
				next := l.refresh()[ShelfNewReleases]
				note(next)
				assert.Less(s, shared(last, next), 12, "every refresh shows something else")
				last = next
			}
		})
	}
}

func TestRefreshesStayWithinTheDaysRequests(t *testing.T) {
	testenv.NotUnderRace(t, "counts requests, one refresh after another; TestDeletingTheHistoryWhileServicesAreAskedStopsThem runs the same goroutines")
	for name, failed := range map[string]error{"services answer": nil, "services are busy": source.ErrBusy} {
		t.Run(name, func(t *testing.T) {
			v := &services{failed: failed}
			l := newListener(t, 80, v.online())
			l.imports(l.shop.order[:600], 6, 3)
			l.shop.also = []string{"l2"}
			l.home()
			l.svc.fetch(t.Context())
			once := v.asked.Load()
			require.Positive(t, once)
			require.Less(t, once, int32(maxRequests), "the budget isn't spent yet")
			for range 20 {
				l.refresh()
				l.svc.fetch(t.Context())
			}
			if failed != nil {
				assert.Equal(t, once, v.asked.Load(), "a busy service waits for its turn")
				return
			}
			assert.Greater(t, v.asked.Load(), once, "a refresh asks on while the budget allows")
			assert.LessOrEqual(t, v.asked.Load(), int32(maxRequests))
			l.refresh()
			assert.NotZero(t, l.svc.fetchedOn, "clicked again at once")
			l.pass(30 * time.Second)
			l.refresh()
			assert.Zero(t, l.svc.fetchedOn)
		})
	}
}

// Most of Discover's artists were heard since it was drawn, so few others qualify.
func TestARefreshNeverShrinksAShelf(t *testing.T) {
	l := newListener(t, 40, Online{})
	l.imports(l.shop.order[:100], 6, 100)
	l.shop.favorites.Tracks = l.shop.order[:40]
	first := l.home()
	discover := first[ShelfDiscover].Items
	require.Len(t, discover, 20)
	// Other songs of theirs: what was played itself may not come back.
	var shown []string
	for _, it := range discover {
		shown = append(shown, it.Track.ID)
	}
	var since []source.Track
	for _, it := range discover[:14] {
		i := slices.IndexFunc(l.shop.order, func(t source.Track) bool { return t.ArtistID == it.Track.ArtistID && !slices.Contains(shown, t.ID) })
		since = append(since, l.shop.order[i])
	}
	l.imports(since, 3, 1)
	blocked := *discover[0].Track
	require.NoError(t, l.svc.BlockSong(t.Context(), blockedSong(blocked)))

	next := l.refresh()
	for id, shelf := range first {
		got := keys(next[id])
		want := len(shelf.Items)
		if slices.Contains(keys(shelf), trackItem(blocked).key()) {
			want--
		}
		assert.GreaterOrEqual(t, len(got), want, id)
		assert.Len(t, slices.Compact(slices.SortedFunc(slices.Values(got), func(a, b itemKey) int { return cmp.Compare(a.id, b.id) })), len(got), "%s shows an item twice", id)
	}
	assert.NotContains(t, keys(next[ShelfDiscover]), trackItem(blocked).key(), "a blocked song doesn't come back")
	l.restart(Online{})
	assert.Equal(t, next[ShelfDiscover], l.home()[ShelfDiscover], "the filled up shelf is kept")
}
