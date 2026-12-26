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
	"github.com/Conava/dux-music/core/internal/testenv"
)

func serverStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), dbPath(t))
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

// Albums stored before the flag existed stay in the list.
func TestMigrationKeepsEveryAlbumListed(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:9])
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

// The upgrade adds the column and sends a YouTube Music library to a new walk at its next check, which fills the type.
func TestMigrationAsksForAWalkToFillReleaseTypes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:10])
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
	// A later upgrade sends the servers to a walk as well.
	assert.Equal(t, map[string]int64{"yt": 1, "jf": 1, "loc": 1700000000}, scans)
	assert.True(t, s.Synced(ctx, "yt"), "browsing stays on the stored catalog until the walk")
	albums, err := s.Albums(ctx, "yt", "")
	require.NoError(t, err)
	require.Len(t, albums, 1)
	assert.Equal(t, "", albums[0].ReleaseType)
}

// What a server said is stored as said and read back through the same reads
// local libraries use; what can't be stored safely is left out.
func TestServerRowsAreStoredAsSaidOrRefused(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := serverStore(s.T)
	store.SetPlayable([]string{"flac"})
	gain := -6.5
	put(s.T, store, 1,
		[]source.Artist{{ID: "ar", Name: "Artist", CoverID: "ar-cover", Favorite: true}},
		[]source.Album{{ID: "al", Name: "Album", Artist: "Artist", ArtistID: "ar", Year: 2001, CoverID: "al-cover", Added: 500,
			PlayCount: 7, LastPlayed: 70, Rating: 4, Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}}}},
		[]source.Track{{ID: "t", Title: "Song", Artist: "Artist", ArtistID: "ar", Album: "Album", AlbumID: "al", AlbumArtist: "Artist",
			TrackNo: 2, CoverID: "t-cover", Favorite: true, Rating: 3, PlayCount: 5, LastPlayed: 50, Composer: "Bach", Format: "OPUS",
			Bitrate: 192, Added: 400, ReplayGain: &source.ReplayGain{Track: &gain}, Duration: 100,
			Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}, {Name: "Guest without id"}}}})

	s.Step("a track comes back as the server said")
	got, err := store.Track(ctx, "srv", "t")
	require.NoError(s, err)
	assert.Empty(s, got.UnavailableCode, "a server transcodes, so no format is out of reach")
	assert.Equal(s, "t-cover", got.CoverID)
	assert.Equal(s, int64(400), got.Added)
	assert.Equal(s, 5, got.PlayCount)
	assert.Equal(s, int64(50), got.LastPlayed)
	assert.Equal(s, "Bach", got.Composer)
	assert.Equal(s, 192, got.Bitrate)
	assert.True(s, got.Favorite)
	assert.Equal(s, 3, got.Rating)
	require.NotNil(s, got.ReplayGain)
	assert.Equal(s, gain, *got.ReplayGain.Track)
	assert.Equal(s, []source.ArtistRef{{ID: "ar", Name: "Artist"}}, got.Artists, "a ref without an id gets no row")
	assert.Empty(s, store.TrackReason(ctx, "srv", "t").Code)
	_, found := store.TrackByPath(ctx, "")
	assert.False(s, found, "an empty path is not a server row")

	s.Step("its album and artist come back with their own values")
	album, err := store.Album(ctx, "srv", "al")
	require.NoError(s, err)
	assert.Equal(s, "al-cover", album.CoverID)
	assert.Equal(s, 7, album.PlayCount)
	assert.Equal(s, int64(500), album.Added)
	assert.Equal(s, 4, album.Rating)
	assert.Len(s, album.Tracks, 1)
	artists, err := store.Artists(ctx, "srv")
	require.NoError(s, err)
	require.Len(s, artists, 1)
	assert.Equal(s, "ar-cover", artists[0].CoverID)
	assert.True(s, artists[0].Favorite)
	assert.Equal(s, 1, artists[0].AlbumCount)

	s.Step("a server row is never stale: there is no file to reread")
	stale, err := store.Stale(ctx)
	require.NoError(s, err)
	assert.Empty(s, stale)

	s.Step("an id with control characters or none at all is never stored")
	hostile := serverStore(s.T)
	put(s.T, hostile, 1, []source.Artist{{ID: "a\x00b", Name: "X"}}, []source.Album{{ID: "", Name: "Y"}},
		[]source.Track{{ID: "t\nx", Title: "Z"}, {ID: "ok", Title: "Fine", Artists: []source.ArtistRef{{ID: "x\ty", Name: "W"}}}})
	n, err := hostile.TrackCount(ctx, "srv")
	require.NoError(s, err)
	assert.Equal(s, 1, n)
	artists, err = hostile.Artists(ctx, "srv")
	require.NoError(s, err)
	assert.Empty(s, artists)
}

// A rename on the server reaches the index, a mark or release type cleared
// there goes, and a walk that didn't see a row sweeps it.
func TestServerRowsFollowTheServer(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := serverStore(s.T)
	put(s.T, store, 1, []source.Artist{{ID: "ar", Name: "Old", CoverID: "old", Favorite: true}},
		[]source.Album{{ID: "al", Name: "Old album", Artist: "Old", ArtistID: "ar", Artists: []source.ArtistRef{{ID: "ar", Name: "Old"}},
			ReleaseType: source.ReleaseSingle}, {ID: "A", Name: "A", ReleaseType: source.ReleaseAlbum}, {ID: "U", Name: "U"}},
		[]source.Track{{ID: "t", Title: "Old song", AlbumID: "al", Album: "Old album", Favorite: true,
			Artists: []source.ArtistRef{{ID: "guest", Name: "Old guest"}}},
			{ID: "gone", Title: "Gone", AlbumID: "al", Album: "Old album"},
			{ID: "ta", Title: "a", AlbumID: "A"}, {ID: "tu", Title: "u", AlbumID: "U"}})
	types := func() map[string]string {
		albums, err := store.Albums(ctx, "srv", "")
		require.NoError(s, err)
		out := map[string]string{}
		for _, a := range albums {
			out[a.ID] = a.ReleaseType
		}
		return out
	}

	s.Step("an album keeps its release type")
	assert.Equal(s, map[string]string{"al": "single", "A": "album", "U": ""}, types())

	put(s.T, store, 2, []source.Artist{{ID: "ar", Name: "New", CoverID: "new"}},
		[]source.Album{{ID: "al", Name: "New album", Artist: "New", ArtistID: "ar", Artists: []source.ArtistRef{{ID: "ar", Name: "New"}}},
			{ID: "A", Name: "A", ReleaseType: source.ReleaseSingle}, {ID: "U", Name: "U"}},
		[]source.Track{{ID: "t", Title: "New song", AlbumID: "al", Album: "New album",
			Artists: []source.ArtistRef{{ID: "guest", Name: "New guest"}}},
			{ID: "ta", Title: "a", AlbumID: "A"}, {ID: "tu", Title: "u", AlbumID: "U"}})

	s.Step("new names arrive, cleared marks go and an unseen track is swept")
	album, err := store.Album(ctx, "srv", "al")
	require.NoError(s, err)
	assert.Equal(s, "New album", album.Name)
	require.Len(s, album.Tracks, 1)
	assert.Equal(s, "New song", album.Tracks[0].Title)
	assert.False(s, album.Tracks[0].Favorite)
	artists, err := store.Artists(ctx, "srv")
	require.NoError(s, err)
	require.Len(s, artists, 2)
	assert.Equal(s, "New", artists[0].Name)
	assert.Equal(s, "new", artists[0].CoverID)
	assert.False(s, artists[0].Favorite)
	assert.Equal(s, "New guest", artists[1].Name, "an artist known only from a track")

	s.Step("a release type the server no longer knows is cleared, a new one set")
	assert.Equal(s, "", types()["al"])
	assert.Equal(s, "single", types()["A"])
}

// Changing the account forgets everything read with the old one. Hearts that
// never reached it, with Sync favorites off, stay with the rows they list with.
func TestClearingACatalog(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	marks := func(store *Store) (n int) {
		require.NoError(s, store.db.QueryRowContext(ctx, "SELECT count(*) FROM marks").Scan(&n))
		return n
	}

	s.Step("a clear leaves nothing of the old account and the library live")
	store := serverStore(s.T)
	put(s.T, store, 1, nil, nil, []source.Track{{ID: "t", Title: "Song", Favorite: true}})
	require.NoError(s, store.SetCatalogSynced(ctx, "srv", "stamp"))
	require.True(s, store.Synced(ctx, "srv"))
	require.NoError(s, store.ClearCatalog(ctx, "srv", false))
	assert.False(s, store.Synced(ctx, "srv"))
	stamp, last, err := store.CatalogState(ctx, "srv")
	require.NoError(s, err)
	assert.Empty(s, stamp)
	assert.Zero(s, last)
	n, err := store.TrackCount(ctx, "srv")
	require.NoError(s, err)
	assert.Zero(s, n)
	assert.Zero(s, marks(store), "another account's hearts must not come back with the same ids")

	s.Step("keeping the hearts keeps only them and their rows")
	store = serverStore(s.T)
	put(s.T, store, 1, []source.Artist{{ID: "ar", Name: "Artist"}, {ID: "other", Name: "Other"}},
		[]source.Album{{ID: "al", Name: "Album", ArtistID: "ar"}, {ID: "gone", Name: "Gone", ArtistID: "other"}},
		[]source.Track{{ID: "t", Title: "Song", AlbumID: "al", ArtistID: "ar"}, {ID: "u", Title: "Other", AlbumID: "gone", ArtistID: "other"}})
	on, rating := true, 3
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t", &on, nil))
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "u", nil, &rating))
	require.NoError(s, store.SetCatalogSynced(ctx, "srv", "stamp"))
	require.NoError(s, store.ClearCatalog(ctx, "srv", true))
	assert.False(s, store.Synced(ctx, "srv"))
	fav, err := store.Favorites(ctx, "srv")
	require.NoError(s, err)
	require.Len(s, fav.Tracks, 1)
	assert.Equal(s, "t", fav.Tracks[0].ID)
	n, err = store.TrackCount(ctx, "srv")
	require.NoError(s, err)
	assert.Equal(s, 1, n)
	albums, err := store.Albums(ctx, "srv", "")
	require.NoError(s, err)
	assert.Equal(s, []string{"al"}, ids(albums))
	assert.Equal(s, 1, marks(store), "only the heart stays")
}

// A liked song brings its album into the index, but only the albums the source
// lists show in Albums, and a reader never sees the list half rewritten.
func TestTheAlbumListHoldsOnlyWhatTheSourceListed(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := serverStore(s.T)
	put(s.T, store, 1, nil, []source.Album{{ID: "B", Name: "Saved once"}}, []source.Track{{ID: "old", AlbumID: "B", Album: "Saved once"}})
	require.Equal(s, []string{"B"}, albumNames(s.T, store, "srv"))
	b := store.BeginCatalog("srv", 2, 1<<40)
	defer b.Abort()
	require.NoError(s, b.UnlistAlbums(ctx))
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(s, b.PutServerAlbum(ctx, source.Album{ID: "A", Name: "Saved"}, false))

	s.Step("a reader during the puts sees the old list")
	assert.Equal(s, []string{"B"}, albumNames(s.T, store, "srv"))
	require.NoError(s, b.Commit())
	assert.Equal(s, []string{"A"}, albumNames(s.T, store, "srv"))

	s.Step("after the commit the walk commits on its own again")
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "a", AlbumID: "A", Album: "Saved"}, false))
	b.opened = b.opened.Add(-time.Hour)
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "liked", AlbumID: "B", Album: "Saved once"}, false))
	n, err := store.TrackCount(ctx, "srv")
	require.NoError(s, err)
	assert.Equal(s, 2, n, "all but the track still in the open batch")

	s.Step("an album only a liked song names opens but isn't listed")
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "new", AlbumID: "C", Album: "Only liked", ArtistID: "ar"}, false))
	_, err = b.Finish(ctx)
	require.NoError(s, err)
	assert.Equal(s, []string{"A"}, albumNames(s.T, store, "srv"))
	album, err := store.Album(ctx, "srv", "C")
	require.NoError(s, err)
	assert.Len(s, album.Tracks, 1)
	byArtist, err := store.Albums(ctx, "srv", "ar")
	require.NoError(s, err)
	require.Len(s, byArtist, 1, "an artist's albums ignore the list")
	assert.Equal(s, "C", byArtist[0].ID)
}

// An album or artist added from the catalog is browsable before the next sync,
// its marks stay what the app set, and an unsaved one stays off the list.
func TestAnItemAddedFromTheCatalogIsBrowsableAtOnce(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := serverStore(s.T)
	on := true
	four := 4
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemAlbum, "al", &on, nil))
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t1", nil, &four))

	s.Step("a saved album and its tracks are listed with the app's marks")
	require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "al", Name: "Liked", Artist: "Artist", ArtistID: "ar",
		Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}},
		Tracks: []source.Track{{ID: "t1", Title: "One", AlbumID: "al", Album: "Liked", Favorite: true},
			{ID: "t2", Title: "Two", AlbumID: "al", Album: "Liked"}, {ID: "t3", Title: "Three", Favorite: true}}}, true))
	assert.Equal(s, []string{"al"}, albumNames(s.T, store, "srv"))
	album, err := store.Album(ctx, "srv", "al")
	require.NoError(s, err)
	assert.True(s, album.Favorite)
	require.Len(s, album.Tracks, 3, "a track without an album id joins the album")
	for _, tr := range album.Tracks {
		assert.False(s, tr.Favorite, "the service's like of %s isn't written", tr.ID)
		assert.Equal(s, map[string]int{"t1": 4}[tr.ID], tr.Rating, tr.ID)
	}
	artists, err := store.Artists(ctx, "srv")
	require.NoError(s, err)
	assert.Len(s, artists, 1)

	s.Step("an artist is added without marks")
	require.NoError(s, store.AddServerArtist(ctx, "srv", source.Artist{ID: "new", Name: "Followed", Favorite: true}))
	info, err := store.ArtistInfo(ctx, "srv", "new")
	require.NoError(s, err)
	assert.Equal(s, "Followed", info.Name)
	assert.False(s, info.Favorite, "marks are the caller's")

	s.Step("a hostile id is refused")
	assert.Error(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "bad\x00id"}, true))
	assert.Error(s, store.AddServerArtist(ctx, "srv", source.Artist{ID: ""}))

	s.Step("an unsaved album gets a row off the list and takes no album off it")
	for _, id := range []string{"al", "liked"} {
		require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: id, Name: id, Tracks: []source.Track{{ID: id + "1"}}}, false))
	}
	assert.Equal(s, []string{"al"}, albumNames(s.T, store, "srv"))
	got, err := store.Album(ctx, "srv", "liked")
	require.NoError(s, err)
	assert.Len(s, got.Tracks, 1)
}

// With Sync favorites off a walk still brings ratings, and switching it off
// clears every heart but keeps them.
func TestWithSyncOffTheStoreKeepsRatingsAndTheAppsHearts(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	on := true

	s.Step("a walk leaving favorites alone writes ratings, not likes")
	store := serverStore(s.T)
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "hearted", &on, nil))
	b := store.BeginCatalog("srv", 1, 1<<40)
	b.LeaveFavorites()
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "hearted", Rating: 4}, false))
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "liked", Favorite: true, Rating: 2}, false))
	require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "only-liked", Favorite: true}, false))
	require.NoError(s, b.PutServerArtist(ctx, source.Artist{ID: "ar", Name: "Followed", Favorite: true}, false))
	_, err := b.Finish(ctx)
	require.NoError(s, err)
	fav, rating := markOf(s.T, store, source.ItemTrack, "hearted")
	assert.True(s, fav)
	assert.Equal(s, 4, rating)
	fav, rating = markOf(s.T, store, source.ItemTrack, "liked")
	assert.False(s, fav, "the service's like stays out")
	assert.Equal(s, 2, rating)
	favs, err := store.Favorites(ctx, "srv")
	require.NoError(s, err)
	require.Len(s, favs.Tracks, 1)
	assert.Equal(s, "hearted", favs.Tracks[0].ID)
	assert.Empty(s, favs.Artists)

	s.Step("this device's hearts can be read back to send them later")
	store = serverStore(s.T)
	put(s.T, store, 1, []source.Artist{{ID: "ar", Name: "A", Favorite: true}}, nil,
		[]source.Track{{ID: "server", Favorite: true, Rating: 3}, {ID: "rated", Rating: 5}})
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemAlbum, "here", &on, nil))
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "here-too", &on, nil))
	local, err := store.LocalFavorites(ctx, "srv")
	require.NoError(s, err)
	assert.ElementsMatch(s, []MarkRef{{source.ItemAlbum, "here"}, {source.ItemTrack, "here-too"}}, local)

	s.Step("a clear takes every heart and keeps ratings")
	cleared, err := store.ClearFavorites(ctx, "srv")
	require.NoError(s, err)
	assert.ElementsMatch(s, []MarkChange{{source.ItemArtist, "ar", false}, {source.ItemTrack, "server", false},
		{source.ItemAlbum, "here", false}, {source.ItemTrack, "here-too", false}}, cleared)
	favs, err = store.Favorites(ctx, "srv")
	require.NoError(s, err)
	assert.Empty(s, favs.Tracks)
	assert.Empty(s, favs.Artists)
	_, rating = markOf(s.T, store, source.ItemTrack, "server")
	assert.Equal(s, 3, rating)
	_, rating = markOf(s.T, store, source.ItemTrack, "rated")
	assert.Equal(s, 5, rating)
	local, err = store.LocalFavorites(ctx, "srv")
	require.NoError(s, err)
	assert.Empty(s, local)
}
