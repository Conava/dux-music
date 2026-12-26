package local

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
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

func TestReleaseTags(t *testing.T) {
	for _, tt := range []struct {
		name  string
		tags  map[string][]string
		typ   string
		year  int
		title string
	}{
		{"nothing tagged", nil, "", 0, ""},
		{"album", map[string][]string{"RELEASETYPE": {"album"}}, "album", 0, ""},
		{"live wins over the main type", map[string][]string{"RELEASETYPE": {"album", "live"}}, "live", 0, ""},
		{"compilation in one string", map[string][]string{"MUSICBRAINZ_ALBUMTYPE": {"Album; Compilation"}}, "compilation", 0, ""},
		{"soundtrack counts as album", map[string][]string{"RELEASETYPE": {"soundtrack"}}, "album", 0, ""},
		{"ep", map[string][]string{"RELEASETYPE": {"EP"}}, "ep", 0, ""},
		{"original date", map[string][]string{"ORIGINALDATE": {"1971-03-01"}}, "", 1971, ""},
		{"original year", map[string][]string{"ORIGINALYEAR": {"1969"}}, "", 1969, ""},
		{"disc subtitle", map[string][]string{"DISCSUBTITLE": {"Outtakes"}}, "", 0, "Outtakes"},
		{"set subtitle", map[string][]string{"SETSUBTITLE": {"Live in Oslo"}}, "", 0, "Live in Oslo"},
	} {
		for _, file := range []string{"eg.mp3", "eg.flac", "eg.ogg", "eg.m4a"} {
			t.Run(tt.name+"/"+file, func(t *testing.T) {
				data, err := os.ReadFile(filepath.Join("../../tagwrite/testdata", file))
				require.NoError(t, err)
				path := filepath.Join(t.TempDir(), file)
				require.NoError(t, os.WriteFile(path, data, 0o644))
				// The fixtures carry tags of their own.
				require.NoError(t, taglib.WriteTags(path, tt.tags, taglib.Clear))
				got, err := readTrack(path)
				require.NoError(t, err)
				assert.Equal(t, tt.typ, got.ReleaseType)
				assert.Equal(t, tt.year, got.OriginalYear)
				assert.Equal(t, tt.title, got.DiscTitle)
			})
		}
	}
}

// releaseLibrary is a scanned local library of the roots.
func releaseLibrary(t *testing.T, store *library.Store, roots ...string) *Source {
	t.Helper()
	ctx := context.Background()
	folders := make([]any, len(roots))
	for i, r := range roots {
		folders[i] = r
	}
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": folders}}
	if _, err := store.Library(ctx, lib.ID); err != nil {
		require.NoError(t, store.AddLibrary(ctx, lib))
	}
	src, err := Factory(store)(lib, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	s := src.(*Source)
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	return s
}

func releaseFile(t *testing.T, path, album, disc string, extra map[string][]string) {
	t.Helper()
	all := tags(filepath.Base(path), "Ann", album, "1")
	all[taglib.AlbumArtist] = []string{"Ann"}
	all[taglib.DiscNumber] = []string{disc}
	for k, v := range extra {
		all[k] = v
	}
	writeWAV(t, path, all)
}

// Editions merged into one album take the facts of the first track by path,
// however the files changed since.
func TestAlbumFactsComeFromTheFirstTrackByPath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	first, second := filepath.Join(root, "a/01.wav"), filepath.Join(root, "b/01.wav")
	releaseFile(t, second, "Ex", "2", map[string][]string{"RELEASETYPE": {"live"}, "ORIGINALDATE": {"1999"}, "DISCSUBTITLE": {"Bonus"}})
	releaseFile(t, first, "Ex", "1", map[string][]string{"RELEASETYPE": {"ep"}, "ORIGINALDATE": {"1980"}})
	store := newStore(t)
	s := releaseLibrary(t, store, root)

	album := func() source.Album {
		albums, err := s.Albums(ctx, "")
		require.NoError(t, err)
		require.Len(t, albums, 1)
		full, err := s.Album(ctx, albums[0].ID)
		require.NoError(t, err)
		return full
	}
	got := album()
	assert.Equal(t, "ep", got.ReleaseType)
	assert.Equal(t, 1980, got.OriginalYear)
	require.Len(t, got.Tracks, 2)
	assert.Equal(t, "Bonus", got.Tracks[1].DiscTitle)

	// Rereading only the other file changes nothing.
	releaseFile(t, second, "Ex", "2", map[string][]string{"RELEASETYPE": {"compilation"}, "DISCSUBTITLE": {"Bonus"}})
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, "ep", album().ReleaseType)

	require.NoError(t, os.Remove(first))
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, "compilation", album().ReleaseType)
}

// From the last shipped schema (13) and from the one with match keys (14),
// with a drive unplugged while the upgrade runs.
func TestUpgradeWithAnUnpluggedDriveLosesNothing(t *testing.T) {
	releaseFacts := []string{
		"ALTER TABLE tracks DROP COLUMN disc_title", "ALTER TABLE tracks DROP COLUMN release_type",
		"ALTER TABLE tracks DROP COLUMN original_year", "ALTER TABLE albums DROP COLUMN original_year",
		"UPDATE albums SET release_type = ''",
	}
	matchKeys := []string{"DROP INDEX tracks_match", "ALTER TABLE tracks DROP COLUMN match_key", "DROP TABLE copy_picks"}
	for _, from := range []struct {
		name    string
		version int
		undo    []string
	}{
		{"from the shipped schema", 13, append(matchKeys, releaseFacts...)},
		{"from the schema with match keys", 14, releaseFacts},
	} {
		t.Run(from.name, func(t *testing.T) {
			ctx := context.Background()
			base := t.TempDir()
			here, drive := filepath.Join(base, "here"), filepath.Join(base, "drive")
			releaseFile(t, filepath.Join(here, "x/01.wav"), "Home", "1", map[string][]string{"RELEASETYPE": {"ep"}})
			releaseFile(t, filepath.Join(drive, "y/01.wav"), "Away", "1", map[string][]string{"ORIGINALDATE": {"1977"}})
			path := filepath.Join(t.TempDir(), "library.db")
			store, err := library.Open(ctx, path)
			require.NoError(t, err)
			s := releaseLibrary(t, store, here, drive)
			before, err := s.TrackPage(ctx, source.TrackQuery{})
			require.NoError(t, err)
			require.Len(t, before.Tracks, 2)
			for _, tr := range before.Tracks {
				require.NoError(t, s.SetFavorite(ctx, source.ItemTrack, tr.ID, true))
				require.NoError(t, s.SetRating(ctx, source.ItemAlbum, tr.AlbumID, 4))
			}
			picked, chosen := before.Tracks[0].Ref(), before.Tracks[1].Ref()
			require.NoError(t, store.SetPicks(ctx, []source.Ref{picked}, chosen))
			keys := matchKeysOf(t, path)
			require.NotContains(t, keys, "")
			require.NoError(t, s.Close())
			require.NoError(t, store.Close())

			db, err := sql.Open("sqlite", path)
			require.NoError(t, err)
			for _, q := range append(from.undo, fmt.Sprintf("PRAGMA user_version = %d", from.version)) {
				_, err := db.ExecContext(ctx, q)
				require.NoError(t, err, q)
			}
			require.NoError(t, db.Close())
			unplugged := filepath.Join(base, "unplugged")
			require.NoError(t, os.Rename(drive, unplugged))

			store, err = library.Open(ctx, path)
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			// before any file is read again, every song is there under its key
			assert.Equal(t, keys, matchKeysOf(t, path))
			if from.version == 14 {
				got, ok := store.Pick(ctx, picked)
				assert.True(t, ok)
				assert.Equal(t, chosen, got)
			}
			check := func(s *Source, away bool) {
				t.Helper()
				page, err := s.TrackPage(ctx, source.TrackQuery{})
				require.NoError(t, err)
				require.Len(t, page.Tracks, 2)
				for i, tr := range page.Tracks {
					assert.Equal(t, before.Tracks[i].ID, tr.ID)
					assert.Equal(t, before.Tracks[i].AlbumID, tr.AlbumID)
					assert.True(t, tr.Favorite, tr.Album)
					assert.Equal(t, away && tr.Album == "Away", tr.Unavailable != "", tr.Album)
				}
				albums, err := s.Albums(ctx, "")
				require.NoError(t, err)
				require.Len(t, albums, 2)
				for _, a := range albums {
					assert.Equal(t, 4, a.Rating, a.Name)
					switch {
					case a.Name == "Home":
						assert.Equal(t, "ep", a.ReleaseType)
					case !away:
						assert.Equal(t, 1977, a.OriginalYear)
					}
				}
				assert.Equal(t, keys, matchKeysOf(t, path), "read again")
			}
			check(releaseLibrary(t, store, here, drive), true)
			require.NoError(t, os.Rename(unplugged, drive))
			check(releaseLibrary(t, store, here, drive), false)
		})
	}
}

// matchKeysOf is every track's stored match key, by path.
func matchKeysOf(t *testing.T, dbPath string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer db.Close()
	rows, err := db.Query("SELECT match_key FROM tracks ORDER BY path")
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		require.NoError(t, rows.Scan(&k))
		out = append(out, k)
	}
	require.NoError(t, rows.Err())
	return out
}

// A drive that hiccups while its files are read again must not lose them.
func TestAFileThatCantBeReadKeepsItsRow(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "a/01.wav")
	releaseFile(t, path, "Ex", "1", nil)
	s := releaseLibrary(t, newStore(t), root)
	titles := func() []string {
		page, err := s.TrackPage(ctx, source.TrackQuery{})
		require.NoError(t, err)
		return titles(page.Tracks)
	}
	require.Equal(t, []string{"01.wav"}, titles())

	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(path, later, later))
	require.NoError(t, os.Chmod(path, 0))
	stats, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Failed)
	assert.Zero(t, stats.Removed)
	assert.Equal(t, []string{"01.wav"}, titles())

	require.NoError(t, os.Chmod(path, 0o644))
	stats, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Updated, "read again")
}

// A remaster sorts and is found under the year the music came out, on its
// tracks as on the album.
func TestTracksGoByTheOriginalYearToo(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	releaseFile(t, filepath.Join(root, "a/01.wav"), "Remaster", "1", map[string][]string{"DATE": {"2019"}, "ORIGINALDATE": {"1971"}})
	releaseFile(t, filepath.Join(root, "b/01.wav"), "Plain", "1", map[string][]string{"DATE": {"1990"}})
	s := releaseLibrary(t, newStore(t), root)

	page, err := s.TrackPage(ctx, source.TrackQuery{Sort: source.SortYear})
	require.NoError(t, err)
	require.Len(t, page.Tracks, 2)
	assert.Equal(t, []string{"Remaster", "Plain"}, []string{page.Tracks[0].Album, page.Tracks[1].Album})
	assert.Equal(t, []int{2019, 1971}, []int{page.Tracks[0].Year, page.Tracks[0].OriginalYear})

	found, err := s.Search(ctx, "1971", 10)
	require.NoError(t, err)
	require.Len(t, found.Albums, 1)
	assert.Equal(t, "Remaster", found.Albums[0].Name)
}
