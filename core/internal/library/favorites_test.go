package library

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
)

// heartServer counts the hearts that reach the server.
type heartServer struct {
	*catalogServer
	hearts atomic.Int32
}

func (h *heartServer) SetFavorite(context.Context, string, string, bool) error {
	h.hearts.Add(1)
	return nil
}

func syncOff(t *testing.T, m *Manager, id string) {
	t.Helper()
	_, err := m.SetOptions(t.Context(), id, Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
}

func TestWithSyncOffAHeartStaysInTheApp(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(3)
	hs := &heartServer{catalogServer: server}
	m, _ := catalogManagerOf(t, server, hs)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	syncOff(t, m, "srv")

	f, err := m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "t2", true))

	assert.Zero(t, hs.hearts.Load())
	assert.Equal(t, []string{"t2"}, favoriteIDs(t, m))
	res, err := f.Favorites(ctx)
	require.NoError(t, err)
	require.Len(t, res.Tracks, 1)
	assert.Equal(t, "t2", res.Tracks[0].ID)

	// With sync on, the heart goes to the server.
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
	require.NoError(t, err)
	f, err = m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "t0", true))
	assert.Equal(t, int32(1), hs.hearts.Load())
}

func TestFavoritesForRefusesALibraryWithoutFavorites(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Local", Enabled: true, Config: map[string]any{}}))
	m.registry["local"] = func(l source.Library, _ source.Env) (source.Source, error) { return plainSource{l}, nil }
	lib, err := m.Library(ctx, "loc")
	require.NoError(t, err)
	m.build(lib)

	_, err = m.FavoritesFor("loc")
	assert.ErrorContains(t, err, "does not support favorites")
	_, err = m.FavoritesFor("gone")
	assert.Error(t, err)
}

func TestWithSyncOffTheServicesLikesStayOutOfFavorites(t *testing.T) {
	ctx := t.Context()
	m, store, server, _ := syncedFavorites(t)
	syncOff(t, m, "srv")
	f, err := m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "t0", true))

	server.set(func() {
		server.stamp = "s2"
		server.tracks[1].Rating = 4
		server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}, {ID: "t2"}}, Albums: []source.Album{{ID: "al"}}}
		server.recent = []source.Track{{ID: "t1", PlayCount: 7}}
	})
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"t0"}, favoriteIDs(t, m), "after a walk")
	require.NoError(t, m.refreshMarks(ctx, "srv", server, CatalogHooks{}))
	assert.Equal(t, []string{"t0"}, favoriteIDs(t, m), "after a refresh")

	t1, err := store.Track(ctx, "srv", "t1")
	require.NoError(t, err)
	assert.Equal(t, 4, t1.Rating, "ratings still come")
	assert.Equal(t, 7, t1.PlayCount, "plays still come")
}

func TestLiveResultsShowTheAppsHeartsWithSyncOff(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := syncedFavorites(t)
	live := func() source.CatalogResult {
		return source.CatalogResult{
			Tracks:    []source.Track{{Library: "srv", ID: "t0", Favorite: true}, {Library: "srv", ID: "x"}},
			Albums:    []source.Album{{Library: "srv", ID: "al", Favorite: true, Tracks: []source.Track{{ID: "x"}}}},
			Artists:   []source.Artist{{Library: "srv", ID: "ar", Favorite: true}},
			Playlists: []source.Playlist{{Library: "srv", ID: "p", Tracks: []source.Track{{Library: "srv", ID: "x"}}}},
		}
	}

	on := live()
	m.OverlayFavorites(ctx, &on)
	assert.Equal(t, live(), on, "with sync on nothing changes")

	syncOff(t, m, "srv")
	f, err := m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "x", true))
	off := live()
	m.OverlayFavorites(ctx, &off)
	assert.False(t, off.Tracks[0].Favorite)
	assert.True(t, off.Tracks[1].Favorite)
	assert.False(t, off.Albums[0].Favorite)
	assert.True(t, off.Albums[0].Tracks[0].Favorite, "an album's track takes the album's library")
	assert.False(t, off.Artists[0].Favorite)
	assert.True(t, off.Playlists[0].Tracks[0].Favorite)

	got, err := m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "x"}, {Library: "srv", ID: "t0"}})
	require.NoError(t, err)
	assert.True(t, got[0].Favorite)
	assert.False(t, got[1].Favorite)
}

// Every shape the overlay takes reaches its items.
func TestOverlayReachesEveryShape(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := syncedFavorites(t)
	syncOff(t, m, "srv")
	for _, kind := range []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist} {
		require.NoError(t, m.store.SetMark(ctx, "srv", kind, "h", boolPtr(true), nil))
	}
	tr := func() source.Track { return source.Track{Library: "srv", ID: "h"} }
	al := func() source.Album { return source.Album{Library: "srv", ID: "h"} }
	ar := func() source.Artist { return source.Artist{Library: "srv", ID: "h"} }
	for _, tt := range []struct {
		name string
		v    func() (any, func() []bool)
	}{
		{"track", func() (any, func() []bool) { v := tr(); return &v, func() []bool { return []bool{v.Favorite} } }},
		{"tracks", func() (any, func() []bool) {
			v := []source.Track{tr()}
			return v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"track list", func() (any, func() []bool) {
			v := []source.Track{tr()}
			return &v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"album", func() (any, func() []bool) {
			v := al()
			v.Tracks = []source.Track{tr()}
			return &v, func() []bool { return []bool{v.Favorite, v.Tracks[0].Favorite} }
		}},
		{"albums", func() (any, func() []bool) {
			v := []source.Album{al()}
			return v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"album list", func() (any, func() []bool) {
			v := []source.Album{al()}
			return &v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"artist", func() (any, func() []bool) { v := ar(); return &v, func() []bool { return []bool{v.Favorite} } }},
		{"artists", func() (any, func() []bool) {
			v := []source.Artist{ar()}
			return v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"artist list", func() (any, func() []bool) {
			v := []source.Artist{ar()}
			return &v, func() []bool { return []bool{v[0].Favorite} }
		}},
		{"playlist", func() (any, func() []bool) {
			v := source.Playlist{Library: "srv", Tracks: []source.Track{tr()}}
			return &v, func() []bool { return []bool{v.Tracks[0].Favorite} }
		}},
		{"search result", func() (any, func() []bool) {
			v := source.SearchResult{Tracks: []source.Track{tr()}, Albums: []source.Album{al()}, Artists: []source.Artist{ar()}}
			return &v, func() []bool { return []bool{v.Tracks[0].Favorite, v.Albums[0].Favorite, v.Artists[0].Favorite} }
		}},
		{"catalog page", func() (any, func() []bool) {
			v := source.CatalogPage{Tracks: []source.Track{tr()}, Albums: []source.Album{al()}, Artists: []source.Artist{ar()},
				Playlists: []source.Playlist{{Tracks: []source.Track{tr()}}}}
			return &v, func() []bool {
				return []bool{v.Tracks[0].Favorite, v.Albums[0].Favorite, v.Artists[0].Favorite, v.Playlists[0].Tracks[0].Favorite}
			}
		}},
		{"artist page", func() (any, func() []bool) {
			v := source.ArtistPage{Artist: ar(), TopTracks: []source.Track{tr()}, Sections: []source.ArtistSection{{Albums: []source.Album{al()}}},
				Related: []source.Artist{ar()}}
			return &v, func() []bool {
				return []bool{v.Artist.Favorite, v.TopTracks[0].Favorite, v.Sections[0].Albums[0].Favorite, v.Related[0].Favorite}
			}
		}},
		{"track page", func() (any, func() []bool) {
			v := source.TrackPage{Tracks: []source.Track{tr()}}
			return &v, func() []bool { return []bool{v.Tracks[0].Favorite} }
		}},
		{"shelves", func() (any, func() []bool) {
			t1, a1, r1 := tr(), al(), ar()
			v := []source.Shelf{{Items: []source.ShelfItem{{Type: "track", Track: &t1}, {Type: "album", Album: &a1},
				{Type: "artist", Artist: &r1}, {Type: "playlist", Playlist: &source.Playlist{}}}}}
			return &v, func() []bool { return []bool{t1.Favorite, a1.Favorite, r1.Favorite} }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, favorites := tt.v()
			m.OverlayFavorites(ctx, v)
			for i, f := range favorites() {
				assert.True(t, f, "item %d", i)
			}
		})
	}
}

// Duplicates across libraries are separate rows, each following its own
// library's switch.
func TestTheSameSongInTwoLibrariesFollowsEachLibrarysSwitch(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	other := newCatalogServer(3)
	other.tracks[1].Favorite = true
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "two", Kind: "fake2", Name: "Two", Enabled: true,
		Config: map[string]any{"url": "http://b", "username": "dani"}}))
	m.registry["fake2"] = func(l source.Library, _ source.Env) (source.Source, error) { other.lib = l; return other, nil }
	lib, err := m.Library(ctx, "two")
	require.NoError(t, err)
	m.build(lib)
	_, err = m.Scan(ctx, "two", nil)
	require.NoError(t, err)

	syncOff(t, m, "srv")
	res, err := m.Favorites(ctx)
	require.NoError(t, err)
	var libs []string
	for _, tr := range res.Tracks {
		libs = append(libs, tr.Library+"/"+tr.ID)
	}
	assert.Equal(t, []string{"two/t1"}, libs)

	live := []source.Track{{Library: "srv", ID: "t1", Favorite: true}, {Library: "two", ID: "t1", Favorite: true}}
	m.OverlayFavorites(ctx, live)
	assert.False(t, live[0].Favorite)
	assert.True(t, live[1].Favorite)
}

// bareSnapshot is an offline copy that doesn't name its library.
type bareSnapshot struct{ fakeOffline }

func (o bareSnapshot) Snapshot(ctx context.Context, ref source.Ref) (source.Track, bool) {
	t, ok := o.fakeOffline.Snapshot(ctx, ref)
	t.Library = ""
	return t, ok
}

func TestWithSyncOffAHeartShowsThroughTracksWithTheServerDown(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(3)
	m, _ := catalogManager(t, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	m.SetOffline(bareSnapshot{fakeOffline{cached: "t0"}})
	syncOff(t, m, "srv")
	f, err := m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "t0", true))
	server.set(func() { server.pingErr = errors.New("connection refused") })
	m.Recheck(ctx)

	got, err := m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}, {Library: "srv", ID: "t1"}})

	require.NoError(t, err)
	assert.True(t, got[0].Favorite, "a snapshot without a library takes the ref's")
	assert.False(t, got[1].Favorite)
}

func TestAnUnreadableHeartShowsAsNoHeart(t *testing.T) {
	m, _, _, _ := syncedFavorites(t)
	syncOff(t, m, "srv")
	f, err := m.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(t.Context(), source.ItemTrack, "t0", true))
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	tracks := []source.Track{{Library: "srv", ID: "t0", Favorite: true}}
	m.OverlayFavorites(gone, tracks)

	assert.False(t, tracks[0].Favorite, "the service's like never shows through")
}
