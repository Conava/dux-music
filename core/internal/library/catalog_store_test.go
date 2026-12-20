package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func serverStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(context.Background(), source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	return s
}

func put(t *testing.T, s *Store, gen int64, artists []source.Artist, albums []source.Album, tracks []source.Track) {
	t.Helper()
	ctx := context.Background()
	b := s.BeginCatalog("srv", gen, 1<<40)
	for _, a := range artists {
		require.NoError(t, b.PutServerArtist(ctx, a, false))
	}
	for _, a := range albums {
		require.NoError(t, b.PutServerAlbum(ctx, a, false))
	}
	for _, x := range tracks {
		require.NoError(t, b.PutServerTrack(ctx, x, false))
	}
	_, err := b.Finish(ctx)
	require.NoError(t, err)
}

// An upgrade from the schema before server catalogs keeps every local row
// without a rescan, and server libraries stay live until their first sync.
func TestUpgradeToServerCatalogs(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:7])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name, last_scan) VALUES ('loc', 'local', 'Music', 100), ('srv', 'jellyfin', 'Server', 0);
		INSERT INTO artists (library_id, id, name) VALUES ('loc', 'ar', 'Artist');
		INSERT INTO albums (library_id, id, name, artist, artist_id, cover) VALUES ('loc', 'al', 'Album', 'Artist', 'ar', '/m/cover.jpg');
		INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen)
			VALUES ('loc', 'a', '/m/a.flac', 'A', 'Artist', 'ar', 'Album', 'al', 'Artist', 10, 2000000000, 1);`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	// Later migrations reread local files for their own reasons.
	upgraded, err := OpenDB(ctx, path, migrations[:8])
	require.NoError(t, err)
	var stale int
	require.NoError(t, upgraded.QueryRowContext(ctx, "SELECT count(*) FROM tracks WHERE mtime = 0").Scan(&stale))
	assert.Zero(t, stale, "no local rescan")
	var added int64
	require.NoError(t, upgraded.QueryRowContext(ctx, "SELECT mtime / 1000000000 FROM tracks WHERE id = 'a'").Scan(&added))
	assert.Equal(t, int64(2), added)
	require.NoError(t, upgraded.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	got, err := s.Track(ctx, "loc", "a")
	require.NoError(t, err)
	assert.Equal(t, "/m/a.flac", got.Path)
	assert.Equal(t, "al", got.CoverID, "a local cover is still the album's")
	assert.False(t, s.Synced(ctx, "loc"), "a scanned local library is no sync")
	assert.False(t, s.Synced(ctx, "srv"))
}

// What a server said comes back as it was, through the same reads local
// libraries use.
func TestServerRowsReadBack(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	s.SetPlayable([]string{"flac"})
	gain := -6.5
	put(t, s, 1,
		[]source.Artist{{ID: "ar", Name: "Artist", CoverID: "ar-cover", Favorite: true}},
		[]source.Album{{ID: "al", Name: "Album", Artist: "Artist", ArtistID: "ar", Year: 2001, CoverID: "al-cover", Added: 500,
			PlayCount: 7, LastPlayed: 70, Rating: 4, Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}}}},
		[]source.Track{{ID: "t", Title: "Song", Artist: "Artist", ArtistID: "ar", Album: "Album", AlbumID: "al", AlbumArtist: "Artist",
			TrackNo: 2, CoverID: "t-cover", Favorite: true, Rating: 3, PlayCount: 5, LastPlayed: 50, Composer: "Bach", Format: "OPUS",
			Bitrate: 192, Added: 400, ReplayGain: &source.ReplayGain{Track: &gain}, Duration: 100,
			Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}, {Name: "Guest without id"}}}})

	got, err := s.Track(ctx, "srv", "t")
	require.NoError(t, err)
	assert.Empty(t, got.UnavailableCode, "a server transcodes, so no format is out of reach")
	assert.Equal(t, "t-cover", got.CoverID)
	assert.Equal(t, int64(400), got.Added)
	assert.Equal(t, 5, got.PlayCount)
	assert.Equal(t, int64(50), got.LastPlayed)
	assert.Equal(t, "Bach", got.Composer)
	assert.Equal(t, 192, got.Bitrate)
	assert.True(t, got.Favorite)
	assert.Equal(t, 3, got.Rating)
	require.NotNil(t, got.ReplayGain)
	assert.Equal(t, gain, *got.ReplayGain.Track)
	assert.Equal(t, []source.ArtistRef{{ID: "ar", Name: "Artist"}}, got.Artists, "a ref without an id gets no row")
	assert.Empty(t, s.TrackReason(ctx, "srv", "t").Code)

	album, err := s.Album(ctx, "srv", "al")
	require.NoError(t, err)
	assert.Equal(t, "al-cover", album.CoverID)
	assert.Equal(t, 7, album.PlayCount)
	assert.Equal(t, int64(500), album.Added)
	assert.Equal(t, 4, album.Rating)
	assert.Len(t, album.Tracks, 1)

	artists, err := s.Artists(ctx, "srv")
	require.NoError(t, err)
	require.Len(t, artists, 1)
	assert.Equal(t, "ar-cover", artists[0].CoverID)
	assert.True(t, artists[0].Favorite)
	assert.Equal(t, 1, artists[0].AlbumCount)

	_, found := s.TrackByPath(ctx, "")
	assert.False(t, found, "an empty path is not a server row")
}

// A rename on the server reaches the index, a mark cleared there goes, and a
// walk that didn't see a row sweeps it.
func TestServerRowsFollowTheServer(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, []source.Artist{{ID: "ar", Name: "Old", CoverID: "old", Favorite: true}},
		[]source.Album{{ID: "al", Name: "Old album", Artist: "Old", ArtistID: "ar", Artists: []source.ArtistRef{{ID: "ar", Name: "Old"}}}},
		[]source.Track{{ID: "t", Title: "Old song", AlbumID: "al", Album: "Old album", Favorite: true,
			Artists: []source.ArtistRef{{ID: "guest", Name: "Old guest"}}},
			{ID: "gone", Title: "Gone", AlbumID: "al", Album: "Old album"}})
	put(t, s, 2, []source.Artist{{ID: "ar", Name: "New", CoverID: "new"}},
		[]source.Album{{ID: "al", Name: "New album", Artist: "New", ArtistID: "ar", Artists: []source.ArtistRef{{ID: "ar", Name: "New"}}}},
		[]source.Track{{ID: "t", Title: "New song", AlbumID: "al", Album: "New album",
			Artists: []source.ArtistRef{{ID: "guest", Name: "New guest"}}}})

	album, err := s.Album(ctx, "srv", "al")
	require.NoError(t, err)
	assert.Equal(t, "New album", album.Name)
	require.Len(t, album.Tracks, 1)
	assert.Equal(t, "New song", album.Tracks[0].Title)
	assert.False(t, album.Tracks[0].Favorite)
	artists, err := s.Artists(ctx, "srv")
	require.NoError(t, err)
	require.Len(t, artists, 2)
	assert.Equal(t, "New", artists[0].Name)
	assert.Equal(t, "new", artists[0].CoverID)
	assert.False(t, artists[0].Favorite)
	assert.Equal(t, "New guest", artists[1].Name, "an artist known only from a track")
}

// A later migration's "reread every file" has no file to reread in a server
// row, so it must not make the server library look stale.
func TestServerRowsAreNeverStale(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, nil, []source.Track{{ID: "t", Title: "No date"}})
	stale, err := s.Stale(ctx)
	require.NoError(t, err)
	assert.Empty(t, stale)
}

// An id with control characters or none at all is never stored.
func TestHostileIDsAreRefused(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, []source.Artist{{ID: "a\x00b", Name: "X"}}, []source.Album{{ID: "", Name: "Y"}},
		[]source.Track{{ID: "t\nx", Title: "Z"}, {ID: "ok", Title: "Fine", Artists: []source.ArtistRef{{ID: "x\ty", Name: "W"}}}})
	n, err := s.TrackCount(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	artists, err := s.Artists(ctx, "srv")
	require.NoError(t, err)
	assert.Empty(t, artists)
}

// Changing the account forgets everything read with the old one, and the
// library is live again.
func TestClearCatalog(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, nil, []source.Track{{ID: "t", Title: "Song", Favorite: true}})
	require.NoError(t, s.SetCatalogSynced(ctx, "srv", "stamp"))
	require.True(t, s.Synced(ctx, "srv"))

	require.NoError(t, s.ClearCatalog(ctx, "srv", false))
	assert.False(t, s.Synced(ctx, "srv"))
	stamp, last, err := s.CatalogState(ctx, "srv")
	require.NoError(t, err)
	assert.Empty(t, stamp)
	assert.Zero(t, last)
	n, err := s.TrackCount(ctx, "srv")
	require.NoError(t, err)
	assert.Zero(t, n)
	var marks int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT count(*) FROM marks").Scan(&marks))
	assert.Zero(t, marks, "another account's hearts must not come back with the same ids")
}

// With Sync favorites off, the hearts never reached the old account: a new
// one keeps them and the rows they list with, and nothing else.
func TestClearCatalogKeepsHearts(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, []source.Artist{{ID: "ar", Name: "Artist"}, {ID: "other", Name: "Other"}},
		[]source.Album{{ID: "al", Name: "Album", ArtistID: "ar"}, {ID: "gone", Name: "Gone", ArtistID: "other"}},
		[]source.Track{{ID: "t", Title: "Song", AlbumID: "al", ArtistID: "ar"}, {ID: "u", Title: "Other", AlbumID: "gone", ArtistID: "other"}})
	on, rating := true, 3
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "t", &on, nil))
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "u", nil, &rating))
	require.NoError(t, s.SetCatalogSynced(ctx, "srv", "stamp"))

	require.NoError(t, s.ClearCatalog(ctx, "srv", true))
	assert.False(t, s.Synced(ctx, "srv"))
	fav, err := s.Favorites(ctx, "srv")
	require.NoError(t, err)
	require.Len(t, fav.Tracks, 1)
	assert.Equal(t, "t", fav.Tracks[0].ID)
	n, err := s.TrackCount(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	albums, err := s.Albums(ctx, "srv", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"al"}, ids(albums))
	var marks int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT count(*) FROM marks").Scan(&marks))
	assert.Equal(t, 1, marks, "only the heart stays")
}

// A heart set here while the server's list was on its way isn't taken back
// by that list.
func TestApplyFavoritesKeepsNewerMarks(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, nil, []source.Track{{ID: "a", Title: "A"}})
	on := true
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "a", &on, nil))

	listed := source.SearchResult{Tracks: []source.Track{{ID: "b"}}}
	changes, err := s.ApplyFavorites(ctx, "srv", listed, 1, nil, false)
	require.NoError(t, err)
	assert.Equal(t, []MarkChange{{source.ItemTrack, "b", true}}, changes)
	got, err := s.Track(ctx, "srv", "a")
	require.NoError(t, err)
	assert.True(t, got.Favorite)
}

func albumNames(t *testing.T, s *Store, libID string) []string {
	t.Helper()
	albums, err := s.Albums(context.Background(), libID, "")
	require.NoError(t, err)
	names := []string{}
	for _, a := range albums {
		names = append(names, a.ID)
	}
	return names
}

func markOf(t *testing.T, s *Store, kind, id string) (favorite bool, rating int) {
	t.Helper()
	err := s.db.QueryRowContext(context.Background(), "SELECT favorite, rating FROM marks WHERE library_id = 'srv' AND kind = ? AND id = ?",
		kind, id).Scan(&favorite, &rating)
	require.NoError(t, err)
	return favorite, rating
}

// A liked song brings its album into the index, but only the albums the
// source lists show in the library's Albums.
func TestAlbumsOfLikedSongsArentListedUntilTheWalkListsThem(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, []source.Album{{ID: "B", Name: "Saved once"}}, []source.Track{{ID: "old", AlbumID: "B", Album: "Saved once"}})
	require.Equal(t, []string{"B"}, albumNames(t, s, "srv"))

	b := s.BeginCatalog("srv", 2, 1<<40)
	require.NoError(t, b.UnlistAlbums(ctx))
	require.NoError(t, b.PutServerAlbum(ctx, source.Album{ID: "A", Name: "Saved"}, false))
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "a", AlbumID: "A", Album: "Saved"}, false))
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "liked", AlbumID: "B", Album: "Saved once"}, false))
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "new", AlbumID: "C", Album: "Only liked", ArtistID: "ar"}, false))
	_, err := b.Finish(ctx)
	require.NoError(t, err)

	assert.Equal(t, []string{"A"}, albumNames(t, s, "srv"))
	album, err := s.Album(ctx, "srv", "C")
	require.NoError(t, err, "a liked song's album still opens")
	assert.Len(t, album.Tracks, 1)
	byArtist, err := s.Albums(ctx, "srv", "ar")
	require.NoError(t, err)
	require.Len(t, byArtist, 1, "an artist's albums ignore the list")
	assert.Equal(t, "C", byArtist[0].ID)
}

// The walk's unlist and re-list land in one commit, however long the album
// puts take, so a reader sees the old list or the new one.
func TestUnlistAndRelistNeverShowAnEmptyList(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, []source.Album{{ID: "A", Name: "Saved"}}, []source.Track{{ID: "a", AlbumID: "A"}})

	b := s.BeginCatalog("srv", 2, 1<<40)
	defer b.Abort()
	require.NoError(t, b.UnlistAlbums(ctx))
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(t, b.PutServerAlbum(ctx, source.Album{ID: "A", Name: "Saved"}, false))
	assert.Equal(t, []string{"A"}, albumNames(t, s, "srv"), "a reader during the puts sees the old list")
	require.NoError(t, b.Commit())
	assert.Equal(t, []string{"A"}, albumNames(t, s, "srv"))

	// After the commit the batch commits on its own again.
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "x", AlbumID: "X"}, false))
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "y", AlbumID: "X"}, false))
	n, err := s.TrackCount(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}

// Albums stored before the flag existed stay in the list.
func TestMigrationKeepsEveryAlbumListed(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name) VALUES ('srv', 'jellyfin', 'Server'), ('loc', 'local', 'Music');
		INSERT INTO albums (library_id, id, name, artist, artist_id) VALUES ('srv', 'A', 'A', '', ''), ('srv', 'B', 'B', '', ''),
			('loc', 'L', 'L', '', '');`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	assert.Equal(t, []string{"A", "B"}, albumNames(t, s, "srv"))
	assert.Equal(t, []string{"L"}, albumNames(t, s, "loc"))
}

// With Sync favorites off a walk still brings the server's ratings, and the
// favorites stay what the app has.
func TestLeaveFavoritesWritesRatingsAndKeepsTheAppsHearts(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	on := true
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "hearted", &on, nil))

	b := s.BeginCatalog("srv", 1, 1<<40)
	b.LeaveFavorites()
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "hearted", Rating: 4}, false))
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "liked", Favorite: true, Rating: 2}, false))
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "only-liked", Favorite: true}, false))
	require.NoError(t, b.PutServerArtist(ctx, source.Artist{ID: "ar", Name: "Followed", Favorite: true}, false))
	_, err := b.Finish(ctx)
	require.NoError(t, err)

	fav, rating := markOf(t, s, source.ItemTrack, "hearted")
	assert.True(t, fav)
	assert.Equal(t, 4, rating)
	fav, rating = markOf(t, s, source.ItemTrack, "liked")
	assert.False(t, fav, "the service's like stays out")
	assert.Equal(t, 2, rating)
	favs, err := s.Favorites(ctx, "srv")
	require.NoError(t, err)
	require.Len(t, favs.Tracks, 1)
	assert.Equal(t, "hearted", favs.Tracks[0].ID)
	assert.Empty(t, favs.Artists)
}

// Switching Sync favorites off clears every heart and keeps ratings; the
// hearts set on this device can be read back to send them later.
func TestClearFavoritesKeepsRatingsAndLocalFavoritesAreThisDevicesHearts(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, []source.Artist{{ID: "ar", Name: "A", Favorite: true}}, nil,
		[]source.Track{{ID: "server", Favorite: true, Rating: 3}, {ID: "rated", Rating: 5}})
	on := true
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemAlbum, "here", &on, nil))
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "here-too", &on, nil))

	local, err := s.LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.ElementsMatch(t, []MarkRef{{source.ItemAlbum, "here"}, {source.ItemTrack, "here-too"}}, local)

	cleared, err := s.ClearFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.ElementsMatch(t, []MarkChange{{source.ItemArtist, "ar", false}, {source.ItemTrack, "server", false},
		{source.ItemAlbum, "here", false}, {source.ItemTrack, "here-too", false}}, cleared)
	favs, err := s.Favorites(ctx, "srv")
	require.NoError(t, err)
	assert.Empty(t, favs.Tracks)
	assert.Empty(t, favs.Artists)
	_, rating := markOf(t, s, source.ItemTrack, "server")
	assert.Equal(t, 3, rating)
	_, rating = markOf(t, s, source.ItemTrack, "rated")
	assert.Equal(t, 5, rating)
	local, err = s.LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.Empty(t, local)
}

// Live results read the app's hearts in batches; ids past a batch's end
// count as much as the first.
func TestFavoriteMarksAcrossBatches(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	on, off := true, false
	ids := make([]string, 1201)
	for i := range ids {
		ids[i] = fmt.Sprintf("t%04d", i)
	}
	for _, i := range []int{0, 499, 500, 1000, 1200} {
		require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, ids[i], &on, nil))
	}
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, ids[7], &off, nil))
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemAlbum, ids[8], &on, nil))

	got, err := s.FavoriteMarks(ctx, "srv", source.ItemTrack, ids)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"t0000": true, "t0499": true, "t0500": true, "t1000": true, "t1200": true}, got)

	got, err = s.FavoriteMarks(ctx, "srv", source.ItemTrack, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
	_, err = s.FavoriteMarks(ctx, "srv", "playlist", ids)
	assert.Error(t, err)
}

// A followed artist without saved songs stays through a sync, so it stays in
// Favorites; a local scan still drops artists without files.
func TestAFollowedArtistWithoutTracksSurvivesACatalogFinishButNotALocalScan(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, []source.Artist{{ID: "followed", Name: "Followed", Favorite: true}, {ID: "other", Name: "Other"}}, nil, nil)
	artists, err := s.Artists(ctx, "srv")
	require.NoError(t, err)
	require.Len(t, artists, 1)
	assert.Equal(t, "followed", artists[0].ID)

	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Music", Enabled: true}))
	scan := func(gen int64, tracks ...IndexedTrack) {
		b, err := s.Begin(ctx, "loc", gen)
		require.NoError(t, err)
		for _, tr := range tracks {
			require.NoError(t, b.PutTrack(ctx, tr, ""))
		}
		_, err = b.Finish(ctx)
		require.NoError(t, err)
	}
	tr := IndexedTrack{Path: "/m/a.flac"}
	tr.ID, tr.AlbumID, tr.ArtistID, tr.AlbumArtist = "a", "al", "gone", "Gone"
	scan(1, tr)
	on := true
	require.NoError(t, s.SetMark(ctx, "loc", source.ItemArtist, "gone", &on, nil))
	scan(2)
	artists, err = s.Artists(ctx, "loc")
	require.NoError(t, err)
	assert.Empty(t, artists)
}

// An album liked from the catalog is browsable before the next sync, and
// its marks stay what the app set.
func TestAddServerAlbumMakesTheAlbumAndItsTracksBrowsableAtOnce(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	on := true
	four := 4
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemAlbum, "al", &on, nil))
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "t1", nil, &four))

	require.NoError(t, s.AddServerAlbum(ctx, "srv", source.Album{ID: "al", Name: "Liked", Artist: "Artist", ArtistID: "ar",
		Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}},
		Tracks: []source.Track{{ID: "t1", Title: "One", AlbumID: "al", Album: "Liked", Favorite: true},
			{ID: "t2", Title: "Two", AlbumID: "al", Album: "Liked"}, {ID: "t3", Title: "Three", Favorite: true}}}, true))

	assert.Equal(t, []string{"al"}, albumNames(t, s, "srv"))
	album, err := s.Album(ctx, "srv", "al")
	require.NoError(t, err)
	assert.True(t, album.Favorite)
	require.Len(t, album.Tracks, 3, "a track without an album id joins the album")
	for _, tr := range album.Tracks {
		assert.False(t, tr.Favorite, "the service's like of %s isn't written", tr.ID)
		assert.Equal(t, map[string]int{"t1": 4}[tr.ID], tr.Rating, tr.ID)
	}
	artists, err := s.Artists(ctx, "srv")
	require.NoError(t, err)
	assert.Len(t, artists, 1)

	require.NoError(t, s.AddServerArtist(ctx, "srv", source.Artist{ID: "new", Name: "Followed", Favorite: true}))
	info, err := s.ArtistInfo(ctx, "srv", "new")
	require.NoError(t, err)
	assert.Equal(t, "Followed", info.Name)
	assert.False(t, info.Favorite, "marks are the caller's")

	assert.Error(t, s.AddServerAlbum(ctx, "srv", source.Album{ID: "bad\x00id"}, true))
	assert.Error(t, s.AddServerArtist(ctx, "srv", source.Artist{ID: ""}))
}

// A favorite the service hasn't saved gets a row off the album list, and
// takes no album off it.
func TestAddServerAlbumUnlistedLeavesTheAlbumListAlone(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, []source.Album{{ID: "saved", Name: "Saved"}}, []source.Track{{ID: "s1", AlbumID: "saved"}})

	for _, id := range []string{"saved", "liked"} {
		require.NoError(t, s.AddServerAlbum(ctx, "srv", source.Album{ID: id, Name: id, Tracks: []source.Track{{ID: id + "1"}}}, false))
	}
	assert.Equal(t, []string{"saved"}, albumNames(t, s, "srv"))
	got, err := s.Album(ctx, "srv", "liked")
	require.NoError(t, err)
	assert.Len(t, got.Tracks, 1)
}

// A saved single stays a single in the album list, and a sync that no longer knows the type clears it.
func TestAlbumKeepsItsReleaseType(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	tracks := []source.Track{{ID: "ts", Title: "s", AlbumID: "S"}, {ID: "ta", Title: "a", AlbumID: "A"}, {ID: "tu", Title: "u", AlbumID: "U"}}
	put(t, s, 1, nil, []source.Album{{ID: "S", Name: "S", ReleaseType: source.ReleaseSingle}, {ID: "A", Name: "A", ReleaseType: source.ReleaseAlbum}, {ID: "U", Name: "U"}}, tracks)

	types := func() map[string]string {
		albums, err := s.Albums(ctx, "srv", "")
		require.NoError(t, err)
		out := map[string]string{}
		for _, a := range albums {
			out[a.ID] = a.ReleaseType
		}
		return out
	}
	assert.Equal(t, map[string]string{"S": "single", "A": "album", "U": ""}, types())

	put(t, s, 2, nil, []source.Album{{ID: "S", Name: "S"}, {ID: "A", Name: "A", ReleaseType: source.ReleaseSingle}, {ID: "U", Name: "U"}}, tracks)
	assert.Equal(t, "", types()["S"])
	assert.Equal(t, "single", types()["A"])
}

// The upgrade adds the column and sends a YouTube Music library to a new walk at its next check, which fills the type.
func TestMigrationAsksForAWalkToFillReleaseTypes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name, last_scan, catalog_stamp) VALUES
		('yt', 'ytmusic', 'YT', 1700000000, 'x'), ('jf', 'jellyfin', 'JF', 1700000000, 'y'), ('loc', 'local', 'Music', 1700000000, '');
		INSERT INTO albums (library_id, id, name, artist, artist_id) VALUES ('yt', 'A', 'A', '', '');`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	scans := map[string]int64{}
	rows, err := s.db.QueryContext(ctx, "SELECT id, last_scan FROM libraries")
	require.NoError(t, err)
	for rows.Next() {
		var id string
		var n int64
		require.NoError(t, rows.Scan(&id, &n))
		scans[id] = n
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, map[string]int64{"yt": 1, "jf": 1700000000, "loc": 1700000000}, scans)
	assert.True(t, s.Synced(ctx, "yt"), "browsing stays on the stored catalog until the walk")
	albums, err := s.Albums(ctx, "yt", "")
	require.NoError(t, err)
	require.Len(t, albums, 1)
	assert.Equal(t, "", albums[0].ReleaseType)
}
