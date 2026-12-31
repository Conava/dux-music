package recommend

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// found is a song only an online catalog has.
func found(title, artist string) source.Track {
	return source.Track{Library: "l2", ID: title + "/" + artist, Title: title, Artist: artist, Duration: 100}
}

// elsewhere is another library's copy of a song.
func elsewhere(t source.Track) source.Track { return found(t.Title, t.Artist) }

func strangers(n int) (out []source.Track) {
	for i := range n {
		out = append(out, found(fmt.Sprintf("new %d", i), fmt.Sprintf("stranger %d", i)))
	}
	return out
}

// finds is a service that knows of exactly these songs, like anything.
func finds(songs *[]source.Track) Online {
	return Online{Similar: func(_ context.Context, _ source.Track, spend Spend) ([]source.Track, bool, error) {
		return *songs, true, spend(1)
	}}
}

var liked = source.Track{Library: "l", ID: "liked", Title: "A liked song", Artist: "liked artist", Duration: 200}

// discovering is somebody with a library of artists and one favorite, which
// services are asked about.
func discovering(t *testing.T, artists int, songs *[]source.Track) *listener {
	l := newListener(t, artists, finds(songs))
	l.shop.tracks[liked.Ref()] = liked
	l.shop.favorites.Tracks = []source.Track{liked}
	l.shop.also = []string{"l2"}
	return l
}

// discover draws Discover alone once the services answered, so that no other
// shelf takes its songs.
func (l *listener) discover() (fresh, own []string) {
	l.home()
	l.svc.fetch(l.t.Context())
	l.svc.redrawDiscover = true
	require.NoError(l.t, l.svc.remake(l.t.Context()))
	for _, it := range l.home()[ShelfDiscover].Items {
		if it.Track.Library == "l2" {
			assert.Empty(l.t, own, "new songs come first")
			fresh = append(fresh, it.Track.Title)
		} else {
			own = append(own, it.Track.Title)
		}
	}
	return fresh, own
}

func TestWhatDiscoverHolds(t *testing.T) {
	for name, c := range map[string]struct {
		artists int
		fill    func(l *listener) []source.Track
		check   func(t *testing.T, fresh, own []string)
	}{
		"no copy of a favorite": {
			fill: func(*listener) []source.Track { return append(strangers(6), elsewhere(liked)) },
			check: func(t *testing.T, fresh, _ []string) {
				assert.ElementsMatch(t, []string{"new 0", "new 1", "new 2", "new 3", "new 4", "new 5"}, fresh)
			},
		},
		"no copy of a song played here": {
			fill: func(l *listener) []source.Track {
				heard := source.Track{Library: "l", ID: "heard", Title: "heard once", Artist: "stranger 90", Duration: 200}
				l.shop.tracks[heard.Ref()] = heard
				l.play(heard, 10)
				return append(strangers(6), elsewhere(heard))
			},
			check: func(t *testing.T, fresh, _ []string) {
				assert.Len(t, fresh, 6)
				assert.NotContains(t, fresh, "heard once")
			},
		},
		"a song no library holds, of an artist one has": {
			artists: 8,
			fill: func(l *listener) (out []source.Track) {
				for i := range 6 {
					out = append(out, found(fmt.Sprintf("unreleased %d", i), fmt.Sprintf("artist %d", i)))
				}
				return append(out, elsewhere(l.shop.order[60]), elsewhere(l.shop.order[70]))
			},
			check: func(t *testing.T, fresh, _ []string) {
				assert.ElementsMatch(t, []string{"unreleased 0", "unreleased 1", "unreleased 2", "unreleased 3", "unreleased 4", "unreleased 5"}, fresh)
			},
		},
		"artists hardly known lead": {
			artists: 30,
			fill: func(*listener) (out []source.Track) {
				for i := range 30 {
					out = append(out, found(fmt.Sprintf("unreleased %d", i), fmt.Sprintf("artist %d", i)))
				}
				return append(out, strangers(12)...)
			},
			check: func(t *testing.T, fresh, own []string) {
				require.Len(t, fresh, 42)
				for i := range 12 {
					assert.Contains(t, fresh[:discoverSize], fmt.Sprintf("new %d", i))
				}
				assert.Empty(t, own)
			},
		},
		"own songs fill up what is new": {
			artists: 30,
			fill:    func(*listener) []source.Track { return strangers(5) },
			check: func(t *testing.T, fresh, own []string) {
				assert.Len(t, fresh, 5)
				assert.Len(t, own, discoverSize-5)
			},
		},
		"new ones make it longer than Home shows, without own songs": {
			artists: 30,
			fill:    func(*listener) []source.Track { return strangers(25) },
			check: func(t *testing.T, fresh, own []string) {
				assert.Len(t, fresh, 25)
				assert.Empty(t, own)
			},
		},
		"no own song that is a favorite": {
			artists: 10,
			fill: func(l *listener) []source.Track {
				for i, t := range l.shop.order {
					if i%10 != 0 {
						l.shop.favorites.Tracks = append(l.shop.favorites.Tracks, t)
					}
				}
				return nil
			},
			check: func(t *testing.T, _, own []string) {
				require.NotEmpty(t, own)
				for _, title := range own {
					assert.True(t, strings.HasSuffix(title, "-0-0"), title)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var songs []source.Track
			l := discovering(t, c.artists, &songs)
			songs = c.fill(l)
			fresh, own := l.discover()
			c.check(t, fresh, own)
		})
	}
}

func TestASongPlayedOrHeartedIsAlsoItsCopies(t *testing.T) {
	song := source.Track{Library: "l", ID: "a", Title: "Song", Artist: "Band"}
	for name, r := range map[string]Records{
		"a favorite":         {Favorites: source.SearchResult{Tracks: []source.Track{song}}},
		"a listen":           {Tracks: map[int64]source.Track{1: song}, Listens: []history.Heard{{Track: 1}}},
		"a play on a server": {Server: []history.ServerPlays{{Track: song, Count: 1}}},
	} {
		m := NewModel(r, noon)
		assert.True(t, m.had(source.Track{Library: "l2", ID: "b", Title: "Song", Artist: "Band"}), name)
		assert.False(t, m.had(source.Track{Library: "l2", ID: "c", Title: "Other", Artist: "Band"}), name)
	}
}

func TestDiscoverDropsWhatWasHeartedOnlyWhenNoOneIsLooking(t *testing.T) {
	s := testenv.NewSteps(t)
	var songs []source.Track
	l := discovering(t, 0, &songs)
	songs = strangers(12)
	fresh, _ := l.discover()
	require.Len(s, fresh, 12)
	titles := func() (out []string) {
		for _, it := range l.home()[ShelfDiscover].Items {
			out = append(out, it.Track.Title)
		}
		return out
	}
	heart := func(title, artist string) {
		c := found(title, artist)
		c.Library = "l"
		l.shop.favorites.Tracks = append(l.shop.favorites.Tracks, c)
		l.svc.Changed(false)
	}

	s.Step("hearted while on screen it stays")
	heart("new 1", "stranger 1")
	assert.Contains(s, titles(), "new 1")

	s.Step("a new window leaves it out, and what was hearted just before")
	heart("new 3", "stranger 3")
	l.svc.WindowOpened()
	require.NoError(s, l.svc.remake(t.Context()))
	assert.NotContains(s, titles(), "new 1")
	assert.NotContains(s, titles(), "new 3")
	assert.Len(s, titles(), 10)

	s.Step("a refresh doesn't top the shelf up with what was hearted while it showed")
	heart("new 4", "stranger 4")
	for _, it := range l.refresh()[ShelfDiscover].Items {
		assert.NotContains(s, []string{"new 1", "new 3", "new 4"}, it.Track.Title)
	}

	s.Step("and so does the next run of the daemon")
	heart("new 2", "stranger 2")
	l.restart(finds(&songs))
	assert.NotContains(s, titles(), "new 2")

	s.Step("a selection drawn by other rules is not shown at all")
	rows, err := l.svc.recommended(t.Context(), l.store, 0)
	require.NoError(s, err)
	for _, r := range rows {
		if r.Shelf == ShelfDiscover {
			var old []string
			for i := range 8 {
				old = append(old, fmt.Sprintf(`{"track":{"library":"l2","id":"old%d","title":"old","artist":"x %d"}}`, i, i))
			}
			r.Items = []byte(`{"items":[` + strings.Join(old, ",") + `]}`)
			require.NoError(s, l.svc.keepShelves(t.Context(), l.store, l.store.Generation(), []history.Recommended{r}, 0))
		}
	}
	l.restart(finds(&songs))
	h, err := l.svc.Home(t.Context())
	require.NoError(s, err)
	assert.False(s, h.has(ShelfDiscover))
	assert.NotContains(s, titles(), "old")
}

// A shelf drawn again in an open window, by a setting or by answers coming in,
// reads what was hearted since: only what stays on screen may keep its heart.
func TestDiscoverDrawnAgainTakesNothingHeartedSince(t *testing.T) {
	var songs []source.Track
	l := discovering(t, 0, &songs)
	songs = strangers(12)
	l.discover()
	c := found("new 1", "stranger 1")
	c.Library = "l"
	l.shop.favorites.Tracks = append(l.shop.favorites.Tracks, c)
	l.svc.Changed(false)

	l.svc.redrawDiscover = true
	require.NoError(t, l.svc.remake(t.Context()))
	var titles []string
	for _, it := range l.home()[ShelfDiscover].Items {
		titles = append(titles, it.Track.Title)
	}
	assert.NotContains(t, titles, "new 1")
	assert.Len(t, titles, 11)
}

func TestSwitchingImprovedDiscoveryDrawsDiscoverAnewTheSameDay(t *testing.T) {
	allowed := false
	var songs []source.Track
	online := finds(&songs)
	online.MaySearch = func(library string) bool { return allowed || library != "l" }
	online.Find = func(_ context.Context, name string, spend Spend) (*Found, bool, error) {
		return &Found{Artist: source.Artist{Library: "l2", ID: "f", Name: name}, Songs: []source.Track{found("by the followed", name)}}, true, spend(1)
	}
	l := newListener(t, 10, online)
	l.shop.also = []string{"l2"}
	l.shop.tracks[liked.Ref()] = liked
	l.shop.favorites = source.SearchResult{Tracks: []source.Track{liked}, Artists: []source.Artist{{Library: "l", ID: "fa", Name: "followed artist"}}}
	songs = strangers(3)
	// What is like a followed artist's song needs that artist looked up first.
	online.Similar = func(_ context.Context, seed source.Track, spend Spend) ([]source.Track, bool, error) {
		if seed.Artist == "followed artist" {
			return []source.Track{found("like the followed", "somebody else")}, true, spend(1)
		}
		return songs, true, spend(1)
	}
	l.restart(online)
	l.svc.SearchAll(false)
	fresh, _ := l.discover()
	require.NotContains(t, fresh, "like the followed")

	allowed = true
	l.svc.SearchAll(true)
	require.NoError(t, l.svc.remake(t.Context()))
	l.svc.fetch(t.Context())
	l.home()
	require.NoError(t, l.svc.remake(t.Context()))
	var titles []string
	for _, it := range l.home()[ShelfDiscover].Items {
		titles = append(titles, it.Track.Title)
	}
	assert.Contains(t, titles, "like the followed")

	l.svc.SearchAll(false)
	assert.True(t, l.svc.redrawDiscover, "off draws anew too")
}

func TestDiscoverTakesItsExtraSongsAfterTheOtherShelves(t *testing.T) {
	s := testenv.NewSteps(t)
	var songs []source.Track
	l := discovering(t, 0, &songs)
	songs = strangers(maxListed)
	// All the services named, without those on the other shelf.
	all := maxListed - planOf(ShelfBecause).size
	l.home()
	l.svc.fetch(t.Context())
	l.pass(day)
	// Because is drawn from the same songs, and is filled first.
	s.Step("the other shelves have theirs")
	home := l.home()
	require.Len(s, home[ShelfBecause].Items, planOf(ShelfBecause).size)
	require.Len(s, home[ShelfDiscover].Items, all)
	assert.Zero(s, shared(home[ShelfBecause], home[ShelfDiscover]))

	s.Step("and keep them when the day's shelves are put together again")
	l.svc.Changed(false)
	again := l.home()
	assert.Equal(s, keys(home[ShelfBecause]), keys(again[ShelfBecause]))
	assert.Equal(s, keys(home[ShelfDiscover]), keys(again[ShelfDiscover]))

	s.Step("another shelf that lost a song takes one of the extra ones")
	require.NoError(s, l.svc.BlockSong(t.Context(), blockedSong(*again[ShelfBecause].Items[0].Track)))
	l.svc.Changed(false)
	assert.Len(s, l.home()[ShelfBecause].Items, planOf(ShelfBecause).size)

	s.Step("a refresh doesn't shorten either")
	next := l.refresh()
	assert.Len(s, next[ShelfDiscover].Items, all-1)
	assert.Len(s, next[ShelfBecause].Items, planOf(ShelfBecause).size)

	s.Step("Discover can be drawn anew by itself, and Home shows its first part")
	h, err := l.svc.Refresh(t.Context(), ShelfDiscover)
	require.NoError(s, err)
	for _, shelf := range h.Shelves {
		switch shelf.ID {
		case ShelfDiscover:
			assert.Len(s, shelf.Items, all-1)
			assert.NotEqual(s, keys(next[ShelfDiscover]), keys(shelf))
			assert.Equal(s, discoverSize, shelf.First)
		default:
			assert.Equal(s, next[shelf.ID], shelf)
		}
	}
}

// One song of each artist while others are left; a second one only where the
// list would otherwise stay under discoverSize, and never a third.
func TestDiscoverTakesASecondSongOfAnArtistOnlyWhenShort(t *testing.T) {
	for name, c := range map[string]struct{ artists, songs, each int }{
		"few artists":    {artists: 8, songs: 16, each: 2},
		"enough artists": {artists: 30, songs: discoverSize, each: 1},
	} {
		t.Run(name, func(t *testing.T) {
			var songs []source.Track
			l := discovering(t, c.artists, &songs)
			shelf := l.home()[ShelfDiscover]
			for range 4 {
				require.Len(t, shelf.Items, c.songs)
				per := map[string]int{}
				for _, a := range artistsOn(shelf) {
					per[a]++
				}
				for artist, n := range per {
					assert.Equal(t, c.each, n, artist)
				}
				shelf = l.refresh()[ShelfDiscover]
			}
		})
	}
}
