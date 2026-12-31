package library

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

	s.Step("keeping the hearts keeps them, their rows and the ratings")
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
	assert.Equal(s, 2, marks(store), "the heart and the rating stay")

	s.Step("the account's follows go with it, a follow made in the app stays")
	store = serverStore(s.T)
	put(s.T, store, 1, []source.Artist{{ID: "theirs", Name: "Theirs", Favorite: true}}, nil, nil)
	require.NoError(s, store.AddServerArtist(ctx, "srv", source.Artist{ID: "own", Name: "Own"}))
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemArtist, "own", &on, nil))
	require.NoError(s, store.ClearCatalog(ctx, "srv", true))
	fav, err = store.Favorites(ctx, "srv")
	require.NoError(s, err)
	require.Len(s, fav.Artists, 1)
	assert.Equal(s, "own", fav.Artists[0].ID)
}

// How the rows a server sends are stored, updated and listed.
func TestServerRows(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context, store *Store)
	}{
		// What a server said is stored as said and read back through the same reads
		// local libraries use; what can't be stored safely is left out.
		{"stored as said or refused", func(t *testing.T, ctx context.Context, store *Store) {
			s := testenv.NewSteps(t)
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
			assert.Equal(s, "ar-cover", store.ArtistCover(ctx, "srv", "ar"))
			assert.Empty(s, store.ArtistCover(ctx, "other", "ar"), "of this library only")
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
		}},
		// A rename on the server reaches the index, a mark or release type cleared
		// there goes, and a walk that didn't see a row sweeps it.
		{"follow the server", func(t *testing.T, ctx context.Context, store *Store) {
			s := testenv.NewSteps(t)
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
		}},
		// A liked song brings its album into the index, but only the albums the source
		// lists show in Albums, and a reader never sees the list half rewritten.
		{"the album list holds what was listed", func(t *testing.T, ctx context.Context, store *Store) {
			s := testenv.NewSteps(t)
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
		}},
		// A followed artist without saved songs stays through a sync, so it stays in
		// Favorites; a local scan still drops artists without files.
		{"a followed artist without tracks", func(t *testing.T, ctx context.Context, store *Store) {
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
		}},
		{"a music video says so", func(t *testing.T, ctx context.Context, store *Store) {
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "videos", Name: "YT", Enabled: true}))
			m := NewManager(store, source.Registry{"videos": func(l source.Library, _ source.Env) (source.Source, error) { return knowsNothing{plainSource{l}}, nil }},
				source.Env{Secrets: noSecrets{}})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			m.awaitAll(ctx)
			require.NoError(t, store.AddServerTrack(ctx, "yt", source.Track{ID: "video", Title: "V", Video: true}))
			require.NoError(t, store.AddServerTrack(ctx, "yt", source.Track{ID: "song", Title: "S"}))

			// a copy from a playlist or the history doesn't carry the kind
			assert.True(t, m.MusicVideo(ctx, source.Track{Library: "yt", ID: "video"}))
			assert.False(t, m.MusicVideo(ctx, source.Track{Library: "yt", ID: "song"}))
			row, err := store.Track(ctx, "yt", "video")
			require.NoError(t, err)
			assert.True(t, row.Video, "listed rows carry it too")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			store := serverStore(t)
			tt.run(t, ctx, store)
		})
	}
}

// Each migration with data written by the version before it, up to the real
// startup after an upgrade.
func TestUpgradingAnOldDatabase(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context)
	}{
		// An upgrade from the schema before server catalogs keeps every local row
		// without a rescan, and server libraries stay live until their first sync.
		{"server catalogs", func(t *testing.T, ctx context.Context) {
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
		}},
		// Albums stored before the flag existed stay in the list.
		{"every album stays listed", func(t *testing.T, ctx context.Context) {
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
		}},
		// The upgrade adds the column and sends a YouTube Music library to a new walk at its next check, which fills the type.
		{"release types ask for a walk", func(t *testing.T, ctx context.Context) {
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
		}},
		// A database from before the track fields keeps its rows and rereads every file.
		{"track fields", func(t *testing.T, ctx context.Context) {
			path := filepath.Join(t.TempDir(), "library.db")
			old, err := OpenDB(ctx, path, migrations[:6])
			require.NoError(t, err)
			_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name, enabled, config) VALUES ('l', 'local', 'L', 1, '{}');
				INSERT INTO albums (library_id, id, name, artist, artist_id) VALUES ('l', 'al', 'A', 'B', 'ar');
				INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen)
				VALUES ('l', 'a', '/m/a.flac', 'T', 'B', 'ar', 'A', 'al', 'B', 1, 5000000000, 1)`)
			require.NoError(t, err)
			require.NoError(t, old.Close())

			s, err := Open(ctx, path)
			require.NoError(t, err)
			defer s.Close()
			got, err := s.Track(ctx, "l", "a")
			require.NoError(t, err)
			require.Equal(t, "T", got.Title)
			require.Empty(t, got.Format)
			require.True(t, got.AddedSeen, "no date from the file: mtime 0 sends it to a reread")

			b, err := s.Begin(ctx, "l", 2)
			require.NoError(t, err)
			got.Composer, got.Format, got.Bitrate, got.MTime = "C", "FLAC", 900, 7000000000
			require.NoError(t, b.PutTrack(ctx, got, ""))
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			got, err = s.Track(ctx, "l", "a")
			require.NoError(t, err)
			require.Equal(t, "C", got.Composer)
			require.Equal(t, "FLAC", got.Format)
			require.Equal(t, 900, got.Bitrate)
			require.EqualValues(t, 7, got.Added)
		}},
		// Folder grouping needs every local file reread once; a server's rows have
		// no file and keep what the last sync stored.
		{"grouping rereads local files only", func(t *testing.T, ctx context.Context) {
			path := filepath.Join(t.TempDir(), "library.db")
			old, err := OpenDB(ctx, path, migrations[:8])
			require.NoError(t, err)
			_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name) VALUES ('loc', 'local', 'Music'), ('srv', 'jellyfin', 'Server');
				INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen)
					VALUES ('loc', 'a', '/m/a.flac', 'A', 'Ar', 'ar', 'Al', 'al', 'Ar', 10, 5, 1),
						('srv', 'b', '', 'B', 'Ar', 'ar', 'Al', 'al', 'Ar', 0, 5, 1);`)
			require.NoError(t, err)
			require.NoError(t, old.Close())

			s, err := Open(ctx, path)
			require.NoError(t, err)
			defer s.Close()
			stale, err := s.Stale(ctx)
			require.NoError(t, err)
			assert.Equal(t, []string{"loc"}, stale)
			var mtime int64
			require.NoError(t, s.db.QueryRowContext(ctx, "SELECT mtime FROM tracks WHERE id = 'b'").Scan(&mtime))
			assert.Equal(t, int64(5), mtime)
		}},
		// The column fills from stored rows alone, and scans and syncs keep it.
		{"match keys", func(t *testing.T, ctx context.Context) {
			path := filepath.Join(t.TempDir(), "library.db")
			// the schema before match_key
			old, err := OpenDB(ctx, path, migrations[:13])
			require.NoError(t, err)
			_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name) VALUES ('a', 'x', 'a')`)
			require.NoError(t, err)
			tx, err := old.BeginTx(ctx, nil)
			require.NoError(t, err)
			for i := range 10000 {
				id := fmt.Sprint(i)
				_, err = tx.ExecContext(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen)
					VALUES ('a', ?, '/p', ?, 'Somebody Else', 'x', '', '', '', 0, 1, 0)`, id, "Song "+id)
				require.NoError(t, err)
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO artists (library_id, id, name) VALUES ('a', 'x', 'Paper Lanterns');
				INSERT INTO item_artists VALUES ('a', 'track', '7', 0, 'x')`)
			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			require.NoError(t, old.Close())

			store, err := Open(ctx, path)
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			key := func(id string) (k string) {
				require.NoError(t, store.db.QueryRowContext(ctx, "SELECT match_key FROM tracks WHERE id = ?", id).Scan(&k))
				return k
			}
			assert.Equal(t, matchKey(source.Track{Title: "Song 7", Artist: "Paper Lanterns"}), key("7"), "the first artist of the row's list")
			assert.Equal(t, matchKey(source.Track{Title: "Song 8", Artist: "Somebody Else"}), key("8"))

			require.NoError(t, store.AddServerTrack(ctx, "a", source.Track{ID: "8", Title: "Renamed", Artist: "Juno Vale"}))
			assert.Equal(t, matchKey(source.Track{Title: "Renamed", Artist: "Juno Vale"}), key("8"), "a sync")
			b, err := store.Begin(ctx, "a", 1)
			require.NoError(t, err)
			require.NoError(t, b.PutTrack(ctx, IndexedTrack{Track: source.Track{ID: "7", Title: "Retagged", Artist: "Juno Vale"}, Path: "/p", MTime: 2}, ""))
			require.NoError(t, b.Commit())
			assert.Equal(t, matchKey(source.Track{Title: "Retagged", Artist: "Juno Vale"}), key("7"), "a scan")
		}},
		{"incremental vacuum", func(t *testing.T, ctx context.Context) {
			path := filepath.Join(t.TempDir(), "old.db")
			// An old build's database: no auto_vacuum, deleted pages still in the file.
			old, err := sql.Open("sqlite", "file:"+path)
			require.NoError(t, err)
			_, err = old.Exec("CREATE TABLE keep (a); INSERT INTO keep VALUES ('x'); PRAGMA user_version = 1")
			require.NoError(t, err)
			fill(t, old, 300)
			_, err = old.Exec("DELETE FROM junk")
			require.NoError(t, err)
			require.Equal(t, 0, pragma(t, old, "auto_vacuum"))
			require.NoError(t, old.Close())
			before, _ := os.Stat(path)

			db, err := OpenDB(ctx, path, []string{"CREATE TABLE keep (a)"})
			require.NoError(t, err)
			defer db.Close()
			require.NoError(t, db.Compact(ctx))

			var mode int
			require.NoError(t, db.QueryRow(autoVacuumQuery).Scan(&mode))
			require.Equal(t, 2, mode)
			after, _ := os.Stat(path)
			require.Less(t, after.Size(), before.Size()/10)
			var a string
			require.NoError(t, db.QueryRow("SELECT a FROM keep").Scan(&a))
			require.Equal(t, "x", a)
		}},
		// The real startup order: open (with the migration), Load in the background,
		// then Recheck. A server library upgraded from the old schema stays live, and
		// its first sync starts only once its ping answered.
		{"startup after an upgrade", func(t *testing.T, ctx context.Context) {
			path := filepath.Join(t.TempDir(), "library.db")
			old, err := OpenDB(ctx, path, migrations[:7])
			require.NoError(t, err)
			_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name) VALUES ('srv', 'fake', 'Server')`)
			require.NoError(t, err)
			require.NoError(t, old.Close())

			store, err := Open(ctx, path)
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			server := newCatalogServer(3)
			server.ping = make(chan struct{})
			built := make(chan struct{})
			m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
				<-built
				server.set(func() { server.lib = l })
				return server, nil
			}}, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			sctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)
			m.StartCatalogs(sctx, CatalogHooks{Sync: func(id string) { _, _ = m.Scan(sctx, id, nil) }})
			rechecked := make(chan struct{})
			go func() { m.Recheck(sctx); close(rechecked) }()

			infos, err := m.List(ctx)
			require.NoError(t, err, "listing doesn't wait for the build")
			assert.False(t, infos[0].Synced)
			assert.Empty(t, infos[0].Capabilities)

			close(built)
			m.await(ctx, "srv")
			b, err := m.Browser(ctx, "srv")
			require.NoError(t, err)
			assert.Same(t, server, b, "live until a sync is complete")
			time.Sleep(20 * time.Millisecond)
			server.mu.Lock()
			walks := server.walks
			server.mu.Unlock()
			assert.Zero(t, walks, "no walk before the ping answered")

			close(server.ping)
			<-rechecked
			require.Eventually(t, func() bool { return store.Synced(ctx, "srv") }, testenv.Wait, time.Millisecond)
			b, err = m.Browser(ctx, "srv")
			require.NoError(t, err)
			assert.IsType(t, storeBrowser{}, b)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			tt.run(t, ctx)
		})
	}
}
