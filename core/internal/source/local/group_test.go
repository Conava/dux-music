package local

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// albumsOf lists a library's albums by name, with their track counts.
func albumsOf(t *testing.T, s *Source) map[string][]source.Album {
	t.Helper()
	albums, err := s.Albums(context.Background(), "")
	require.NoError(t, err)
	out := map[string][]source.Album{}
	for _, a := range albums {
		out[a.Name] = append(out[a.Name], a)
	}
	return out
}

func scanned(t *testing.T, root string) *Source {
	t.Helper()
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(context.Background(), nil)
	require.NoError(t, err)
	return s
}

// oldIndex writes library.db as the release before folder grouping left
// it: the schema one version back, and an album per album artist and title,
// where a missing album artist is the track's artist and a missing album
// is one Unknown Album.
func oldIndex(t *testing.T, root, dbPath string, files []string) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath)
	require.NoError(t, err)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true,
		Config: map[string]any{"folders": []any{root}}}))
	require.NoError(t, store.Close())

	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer db.Close()
	var version int
	require.NoError(t, db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	for _, q := range []string{
		"DROP TABLE album_moves",
		"ALTER TABLE tracks DROP COLUMN album_artist_tagged",
		"ALTER TABLE tracks DROP COLUMN album_tagged",
		"ALTER TABLE tracks DROP COLUMN compilation",
		"ALTER TABLE tracks DROP COLUMN regroup_from",
		"ALTER TABLE albums DROP COLUMN listed",
		"ALTER TABLE albums DROP COLUMN release_type",
		"ALTER TABLE tracks DROP COLUMN video",
		"DROP TRIGGER search_added",
		"DROP TRIGGER search_removed",
		"DROP TRIGGER search_changed",
		"DROP TABLE search_version",
		"DROP INDEX tracks_match",
		"ALTER TABLE tracks DROP COLUMN match_key",
		"DROP TABLE copy_picks",
		"ALTER TABLE tracks DROP COLUMN disc_title",
		"ALTER TABLE tracks DROP COLUMN release_type",
		"ALTER TABLE tracks DROP COLUMN original_year",
		"ALTER TABLE albums DROP COLUMN original_year",
		fmt.Sprintf("PRAGMA user_version = %d", version-7),
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	for _, path := range files {
		it, err := readTrack(path)
		require.NoError(t, err)
		album := it.Album
		if !it.AlbumTagged {
			album = source.UnknownAlbum
		}
		id := hashID(strings.ToLower(it.AlbumArtist), strings.ToLower(album))
		_, err = db.ExecContext(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id,
			album_artist, track_no, size, mtime, scan_gen) VALUES ('lib1', ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 1, 1)`,
			hashID(path), path, it.Title, it.Artist, it.ArtistID, album, id, it.AlbumArtist, it.TrackNo)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id) VALUES ('lib1', ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, id, album, it.AlbumArtist, it.ArtistID)
		require.NoError(t, err)
	}
}

func setMark(t *testing.T, dbPath, kind, id string, favorite bool, rating int, at int64) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at) VALUES ('lib1', ?, ?, ?, ?, ?)",
		kind, id, favorite, rating, at)
	require.NoError(t, err)
}

// reopen opens an index as the new release does: migration, then a scan.
func reopen(t *testing.T, root, dbPath string) (*Source, *library.Store) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	stale, err := store.Stale(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"lib1"}, stale, "the next start scans it")
	libs, err := store.Libraries(ctx)
	require.NoError(t, err)
	src, err := Factory(store)(libs[0], source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	s := src.(*Source)
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	return s, store
}

func TestAnAlbumWithAlbumArtistKeepsItsIDAfterTheMigration(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var files []string
	for i := 1; i <= 3; i++ {
		tg := tags("T", fmt.Sprintf("Guest %d", i), "Duets", fmt.Sprint(i))
		tg[taglib.AlbumArtist] = []string{"Host"}
		files = append(files, filepath.Join(root, "Duets", fmt.Sprintf("%d.wav", i)))
		writeWAV(t, files[len(files)-1], tg)
	}
	dbPath := filepath.Join(t.TempDir(), "library.db")
	oldIndex(t, root, dbPath, files)
	id := hashID("host", "duets")
	setMark(t, dbPath, source.ItemAlbum, id, true, 4, 100)

	s, _ := reopen(t, root, dbPath)
	got, err := s.Album(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, id, got.ID)
	assert.Len(t, got.Tracks, 3)
	assert.True(t, got.Favorite)
	assert.Equal(t, 4, got.Rating)
	assert.Len(t, albumsOf(t, s), 1)
}

func TestFavoritesAndRatingsOfASplitAlbumsFragmentsEndUpOnTheMergedAlbum(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var files []string
	for i := 1; i <= 3; i++ {
		files = append(files, filepath.Join(root, "Mix", fmt.Sprintf("%d.wav", i)))
		writeWAV(t, files[i-1], tags("T", fmt.Sprintf("Band %d", i), "Mix", fmt.Sprint(i)))
	}
	dbPath := filepath.Join(t.TempDir(), "library.db")
	oldIndex(t, root, dbPath, files)
	frag1, frag2 := hashID("band 1", "mix"), hashID("band 2", "mix")
	setMark(t, dbPath, source.ItemAlbum, frag1, true, 2, 100)
	setMark(t, dbPath, source.ItemAlbum, frag2, false, 5, 200)

	s, store := reopen(t, root, dbPath)
	got := albumsOf(t, s)["Mix"]
	require.Len(t, got, 1)
	merged := got[0]
	assert.True(t, merged.Favorite, "a favorite fragment makes the album a favorite")
	assert.Equal(t, 5, merged.Rating, "the highest rating")

	old, err := s.Album(ctx, frag1)
	require.NoError(t, err)
	assert.Equal(t, merged.ID, old.ID)
	assert.Len(t, old.Tracks, 3)
	moves, err := store.AlbumMoves(ctx, "lib1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{frag1: merged.ID, frag2: merged.ID, hashID("band 3", "mix"): merged.ID}, moves)
}

func TestLeadingArtistCutsNamesWhoseLowerCaseHasAnotherByteLength(t *testing.T) {
	for name, tc := range map[string]struct {
		artists []string
		want    string
	}{
		"Ⱥ grows when lower-cased":   {[]string{"ȺȺȺȺȺȺȺȺ & B", "ȺȺȺȺȺȺȺȺ"}, "ȺȺȺȺȺȺȺȺ"},
		"İ shrinks when lower-cased": {[]string{"İİİİ FEAT. B", "İİİİ"}, "İİİİ"},
	} {
		t.Run(name, func(t *testing.T) {
			var tracks []library.FolderTrack
			for _, a := range tc.artists {
				tracks = append(tracks, library.FolderTrack{Artist: a})
			}
			assert.Equal(t, tc.want, leadingArtist(tracks))
		})
	}
}

func TestAScanThatStoppedBeforeGroupingResumesAtTheNextStart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "Now 12")
	for i := 1; i <= 3; i++ {
		writeWAV(t, filepath.Join(dir, fmt.Sprintf("%d.wav", i)), tags("Hit", fmt.Sprintf("Band %d", i), "Now 12", fmt.Sprint(i)))
	}
	dbPath := filepath.Join(t.TempDir(), "library.db")
	store, err := library.Open(ctx, dbPath)
	require.NoError(t, err)
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{root}}}
	require.NoError(t, store.AddLibrary(ctx, lib))
	src, err := Factory(store)(lib, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	_, err = src.(*Source).Scan(ctx, nil)
	require.NoError(t, err)
	src.Close()
	require.NoError(t, store.Close())

	// What a scan leaves when it stops after a commit of its new files and
	// before grouping their folder: real stamps, ungrouped tracks.
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	for _, q := range []string{
		"UPDATE tracks SET album_id = 'ungrouped', regroup_from = ''",
		"DELETE FROM albums",
		"DELETE FROM item_artists WHERE kind = 'album'",
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, db.Close())

	s, store := reopen(t, root, dbPath)
	got := albumsOf(t, s)["Now 12"]
	require.Len(t, got, 1)
	assert.Equal(t, "Various Artists", got[0].Artist)
	assert.Equal(t, 3, got[0].TrackCount)
	stale, err := store.Stale(ctx)
	require.NoError(t, err)
	assert.Empty(t, stale, "the grouping is done")
}

func TestACoverFoundByARescanReplacesTheCachedCoverOfAnUpgradedLibrary(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "Now 12")
	for i := 1; i <= 2; i++ {
		writeWAV(t, filepath.Join(dir, fmt.Sprintf("%d.wav", i)), tags("Hit", fmt.Sprintf("Band %d", i), "Now 12", fmt.Sprint(i)))
	}
	dbPath := filepath.Join(t.TempDir(), "library.db")
	cacheDir := t.TempDir()
	store, err := library.Open(ctx, dbPath)
	require.NoError(t, err)
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{root}}}
	require.NoError(t, store.AddLibrary(ctx, lib))
	open := func() *Source {
		src, err := Factory(store)(lib, source.Env{CacheDir: cacheDir})
		require.NoError(t, err)
		return src.(*Source)
	}
	s := open()
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	albums, err := s.Albums(ctx, "")
	require.NoError(t, err)
	require.Len(t, albums, 1)
	id := albums[0].ID
	coverDir := s.coverDir
	s.Close()
	require.NoError(t, store.Close())

	// The release before kept embedded art under the album's id before
	// grouping; the migration rereads every file.
	old := filepath.Join(coverDir, hashID("band 1", "now 12")+".jpg")
	require.NoError(t, os.MkdirAll(coverDir, 0o700))
	require.NoError(t, os.WriteFile(old, []byte("old"), 0o600))
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	for _, q := range []string{"UPDATE albums SET cover = '" + old + "'", "UPDATE tracks SET mtime = 0"} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, db.Close())
	folderCover := filepath.Join(dir, "cover.jpg")
	require.NoError(t, os.WriteFile(folderCover, []byte("new"), 0o644))

	store, err = library.Open(ctx, dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	s = open()
	t.Cleanup(func() { s.Close() })
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	cover, err := s.Cover(ctx, id, 0)
	require.NoError(t, err)
	assert.Equal(t, folderCover, cover)
	assert.NoFileExists(t, old, "no album uses the old copy")
}

// reopenable opens a library at a database that survives closing it, so a
// test can edit the database between scans.
func reopenable(t *testing.T, root string) (dbPath string, open func() (*Source, *library.Store)) {
	t.Helper()
	ctx := context.Background()
	dbPath = filepath.Join(t.TempDir(), "library.db")
	cacheDir := t.TempDir()
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{root}}}
	added := false
	return dbPath, func() (*Source, *library.Store) {
		store, err := library.Open(ctx, dbPath)
		require.NoError(t, err)
		if !added {
			require.NoError(t, store.AddLibrary(ctx, lib))
			added = true
		}
		src, err := Factory(store)(lib, source.Env{CacheDir: cacheDir})
		require.NoError(t, err)
		return src.(*Source), store
	}
}

func TestAReplacedCoverInTheMusicFolderIsNeverDeleted(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "Now 12")
	for i := 1; i <= 2; i++ {
		writeWAV(t, filepath.Join(dir, fmt.Sprintf("%d.wav", i)), tags("Hit", fmt.Sprintf("Band %d", i), "Now 12", fmt.Sprint(i)))
	}
	mine := filepath.Join(dir, "folder.jpg")
	require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o644))
	_, open := reopenable(t, root)
	s, store := open()
	t.Cleanup(func() { s.Close(); store.Close() })
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	albums := albumsOf(t, s)["Now 12"]
	require.Len(t, albums, 1)
	cover, err := s.Cover(ctx, albums[0].ID, 0)
	require.NoError(t, err)
	require.Equal(t, mine, cover)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "cover.jpg"), []byte("new"), 0o644))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "1.wav"), later, later))
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)

	cover, err = s.Cover(ctx, albums[0].ID, 0)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "cover.jpg"), cover)
	assert.FileExists(t, mine)
}

func TestACachedCoverAnotherAlbumStillUsesSurvivesARescan(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, album := range []string{"A", "B"} {
		for i := 1; i <= 2; i++ {
			writeWAV(t, filepath.Join(root, album, fmt.Sprintf("%d.wav", i)), tags("Hit", fmt.Sprintf("Band %d", i), album, fmt.Sprint(i)))
		}
	}
	dbPath, open := reopenable(t, root)
	s, store := open()
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	shared := filepath.Join(s.coverDir, "shared.jpg")
	s.Close()
	require.NoError(t, store.Close())

	// The release before could give two albums one cached copy.
	require.NoError(t, os.MkdirAll(filepath.Dir(shared), 0o700))
	require.NoError(t, os.WriteFile(shared, []byte("old"), 0o600))
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	for _, q := range []string{"UPDATE albums SET cover = '" + shared + "'", "UPDATE tracks SET mtime = 0 WHERE path LIKE '%/A/%'"} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, db.Close())
	require.NoError(t, os.WriteFile(filepath.Join(root, "A", "cover.jpg"), []byte("new"), 0o644))

	s, store = open()
	t.Cleanup(func() { s.Close(); store.Close() })
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)

	b := albumsOf(t, s)["B"]
	require.Len(t, b, 1)
	cover, err := s.Cover(ctx, b[0].ID, 0)
	require.NoError(t, err)
	assert.Equal(t, shared, cover)
	assert.FileExists(t, shared, "album B still uses it")
}

func TestAScanGroupsFoldersIntoAlbums(t *testing.T) {
	// put writes one file per artist tag, all of one album, into dir.
	put := func(t *testing.T, dir, album string, artists ...[]string) {
		for i, a := range artists {
			tg := tags("T", "", album, fmt.Sprint(i+1))
			tg[taglib.Artist] = a
			writeWAV(t, filepath.Join(dir, fmt.Sprintf("%d.wav", i+1)), tg)
		}
	}
	one := func(t *testing.T, got map[string][]source.Album, name string) source.Album {
		require.Len(t, got[name], 1, name)
		return got[name][0]
	}
	for _, tt := range []struct {
		name  string
		files func(t *testing.T, root string)
		check func(t *testing.T, root string, s *Source, got map[string][]source.Album)
	}{
		{"different artists without an album artist are one Various Artists album", func(t *testing.T, root string) {
			for i := 1; i <= 10; i++ {
				writeWAV(t, filepath.Join(root, "Now 12", fmt.Sprintf("%02d.wav", i)), tags(fmt.Sprintf("Hit %d", i), fmt.Sprintf("Band %d", i), "Now 12", fmt.Sprint(i)))
			}
		}, func(t *testing.T, root string, _ *Source, got map[string][]source.Album) {
			require.Len(t, got, 1)
			al := one(t, got, "Now 12")
			assert.Equal(t, "Various Artists", al.Artist)
			assert.Equal(t, 10, al.TrackCount)
			assert.Equal(t, hashID("various artists", "now 12", filepath.Join(root, "Now 12")), al.ID)
		}},
		{"one featured track keeps the album under the main artist with its old id", func(t *testing.T, root string) {
			solo := []string{"Daft Robots"}
			put(t, filepath.Join(root, "RAD"), "Random Access Daydreams", solo, solo, []string{"Daft Robots", "Julian"}, solo)
		}, func(t *testing.T, _ string, _ *Source, got map[string][]source.Album) {
			al := one(t, got, "Random Access Daydreams")
			assert.Equal(t, hashID("daft robots", "random access daydreams"), al.ID)
			assert.Equal(t, "Daft Robots", al.Artist)
			assert.Equal(t, 4, al.TrackCount)
		}},
		{"feat tracks stay on the leading artist's album", func(t *testing.T, root string) {
			put(t, filepath.Join(root, "RAD"), "Random Access Daydreams",
				[]string{"Daft Robots feat. Pharrell Williams"}, []string{"Daft Robots"}, []string{"Daft Robots", "Julian Casablanca"})
			put(t, filepath.Join(root, "SG"), "Live", []string{"Simon & Garfunkel"}, []string{"Simon & Garfunkel FT. Carole"})
			put(t, filepath.Join(root, "Mix"), "Mixed", []string{"Ann"}, []string{"Bob feat. Ann"})
		}, func(t *testing.T, _ string, _ *Source, got map[string][]source.Album) {
			al := one(t, got, "Random Access Daydreams")
			assert.Equal(t, "Daft Robots", al.Artist)
			assert.Equal(t, hashID("daft robots", "random access daydreams"), al.ID, "the id it had before")
			assert.Equal(t, "Simon & Garfunkel", one(t, got, "Live").Artist, "the longest leading name, not the name cut at its own &")
			assert.Equal(t, "Various Artists", one(t, got, "Mixed").Artist, "a name that only appears as a guest leads nothing")
		}},
		{"compilations of one title in different folders stay apart", func(t *testing.T, root string) {
			for _, dir := range []string{"A", "B"} {
				put(t, filepath.Join(root, dir), "Greatest Hits", []string{dir + "1"}, []string{dir + "2"})
			}
			// One artist throughout, but tagged as a compilation.
			for i := 1; i <= 2; i++ {
				tg := tags("T", "Solo", "Covers", fmt.Sprint(i))
				tg["COMPILATION"] = []string{"1"}
				writeWAV(t, filepath.Join(root, "C", fmt.Sprintf("%d.wav", i)), tg)
			}
		}, func(t *testing.T, _ string, _ *Source, got map[string][]source.Album) {
			require.Len(t, got["Greatest Hits"], 2)
			assert.NotEqual(t, got["Greatest Hits"][0].ID, got["Greatest Hits"][1].ID)
			assert.Equal(t, "Various Artists", one(t, got, "Covers").Artist, "the compilation tag wins over one shared artist")
		}},
		{"untagged files take their folder's name, in natural file order", func(t *testing.T, root string) {
			for _, name := range []string{"track_10", "track_2", "track_1"} {
				writeWAV(t, filepath.Join(root, "Demos", name+".wav"), nil)
			}
			writeWAV(t, filepath.Join(root, "Other", "x.wav"), nil)
		}, func(t *testing.T, _ string, s *Source, got map[string][]source.Album) {
			one(t, got, "Other")
			assert.Empty(t, got[source.UnknownAlbum])
			album, err := s.Album(context.Background(), one(t, got, "Demos").ID)
			require.NoError(t, err)
			var titles []string
			for _, tr := range album.Tracks {
				titles = append(titles, tr.Title)
			}
			assert.Equal(t, []string{"track_1", "track_2", "track_10"}, titles)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.files(t, root)
			s := scanned(t, root)
			tt.check(t, root, s, albumsOf(t, s))
		})
	}
}

// Indexing one changed file regroups its folder, and only its folder.
func TestChangingOneFileRegroupsItsFolderOnly(t *testing.T) {
	t.Run("unchanged siblings are regrouped with it", func(t *testing.T) {
		ctx := context.Background()
		root := t.TempDir()
		dir := filepath.Join(root, "X")
		for i := 1; i <= 3; i++ {
			writeWAV(t, filepath.Join(dir, fmt.Sprintf("%d.wav", i)), tags("T", "Ann", "Ex", fmt.Sprint(i)))
		}
		s := scanned(t, root)
		before := albumsOf(t, s)["Ex"]
		require.Len(t, before, 1)
		require.Equal(t, "Ann", before[0].Artist)
		// Without its watcher, which could index the change before the call below.
		require.NoError(t, s.Close())
		changed := filepath.Join(dir, "2.wav")
		writeWAV(t, changed, tags("T", "Bob", "Ex", "2"))
		d := &library.Delta{}
		_, err := s.index(ctx, []string{changed}, nil, []string{changed}, nil, d)
		require.NoError(t, err)
		after := albumsOf(t, s)["Ex"]
		require.Len(t, after, 1, "one album, not one per artist")
		assert.Equal(t, "Various Artists", after[0].Artist)
		assert.Equal(t, 3, after[0].TrackCount)
		assert.ElementsMatch(t, []string{hashID(filepath.Join(dir, "1.wav")), hashID(changed), hashID(filepath.Join(dir, "3.wav"))}, d.Changed)
		moved, err := s.Album(ctx, before[0].ID)
		require.NoError(t, err)
		assert.Equal(t, after[0].ID, moved.ID, "the old id opens the album it became")
	})
	t.Run("an artist's album of the same name elsewhere is left alone", func(t *testing.T) {
		ctx := context.Background()
		root := t.TempDir()
		for i := 1; i <= 2; i++ {
			tg := tags("T", "Queen", "Greatest Hits", fmt.Sprint(i))
			tg[taglib.AlbumArtist], tg[taglib.Date] = []string{"Queen"}, []string{"1981"}
			writeWAV(t, filepath.Join(root, "Queen", fmt.Sprintf("%d.wav", i)), tg)
		}
		va := func() map[string][]string {
			tg := tags("Hit", "Queen", "Greatest Hits", "1")
			tg[taglib.Date], tg["ARTISTS"] = []string{"2000"}, []string{"Queen", "Guest"}
			return tg
		}
		edited := filepath.Join(root, "VA", "1.wav")
		writeWAV(t, edited, va())
		writeWAV(t, filepath.Join(root, "VA", "2.wav"), tags("Hit", "Band 2", "Greatest Hits", "2"))
		s := scanned(t, root)
		queenID := hashID("queen", "greatest hits")
		tg := va()
		tg[taglib.Title] = []string{"Hit (remastered)"}
		writeWAV(t, edited, tg)
		_, err := s.index(ctx, []string{edited}, nil, []string{edited}, nil, nil)
		require.NoError(t, err)
		queen, err := s.Album(ctx, queenID)
		require.NoError(t, err)
		assert.Equal(t, 1981, queen.Year)
		assert.Equal(t, []source.ArtistRef{{ID: artistID("Queen"), Name: "Queen"}}, queen.Artists)
		assert.Len(t, queen.Tracks, 2)
		require.Len(t, albumsOf(t, s)["Greatest Hits"], 2)
	})
}
