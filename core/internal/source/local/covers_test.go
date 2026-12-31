package local

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// pic is a distinct picture that passes for a JPEG.
func pic(label string) []byte { return []byte("\xff\xd8\xff\xe0" + label) }

func TestASongShowsItsOwnPicture(t *testing.T) {
	// A song's picture is named by the file it comes from, "" for none. want is what each song's cover shows, a
	// leading "=" meaning under the album's id.
	type change struct{ file, picture string }
	for name, c := range map[string]struct {
		folder string
		// tagged gives the songs an album artist: their album then keeps its id through the folder's grouping.
		tagged bool
		// mixed gives each song its own artist: the album is the folder's, under an id no file had.
		mixed   bool
		songs   []string
		changes []change
		want    []string
		album   string
		stored  []string
	}{
		"its own picture goes before the folder's cover": {
			folder: "F", songs: []string{"A"}, want: []string{"A"}, album: "F", stored: []string{"A"}},
		"without one it shows the album's": {
			folder: "F", songs: []string{""}, want: []string{"=F"}, album: "F"},
		"equal to the album's it shares its id, stored once": {
			songs: []string{"A", "A"}, want: []string{"=A", "=A"}, album: "A", stored: []string{"A"}},
		"two pictures in one album": {
			songs: []string{"A", "B", ""}, want: []string{"=A", "B", "=A"}, album: "A", stored: []string{"A", "B"}},
		"a changed picture shows after a rescan": {
			songs: []string{"A", "B"}, changes: []change{{"2.wav", "C"}},
			want: []string{"=A", "C"}, album: "A", stored: []string{"A", "C"}},
		"a removed picture gives way to the album's": {
			songs: []string{"A", "B"}, changes: []change{{"2.wav", ""}},
			want: []string{"=A", "=A"}, album: "A", stored: []string{"A"}},
		"the album keeps its cover when another file is reread": {
			songs: []string{"A", "B"}, changes: []change{{"2.wav", "B"}},
			want: []string{"=A", "B"}, album: "A", stored: []string{"A", "B"}},
		"so does an album tagged with its artist": {
			tagged: true, songs: []string{"A", "B"}, changes: []change{{"2.wav", "B"}},
			want: []string{"=A", "B"}, album: "A", stored: []string{"A", "B"}},
		"the album's picture stays while another song holds it": {
			songs: []string{"A", "B", "A"}, changes: []change{{"1.wav", "C"}},
			want: []string{"C", "B", "=A"}, album: "A", stored: []string{"A", "B", "C"}},
		"once it is gone the first track decides, whichever file was read": {
			songs: []string{"A", "B", "C"}, changes: []change{{"3.wav", "D"}, {"1.wav", ""}},
			want: []string{"=B", "=B", "D"}, album: "B", stored: []string{"B", "D"}},
		"an album grouped from several artists has one too": {
			mixed: true, songs: []string{"A", "B"}, want: []string{"=A", "B"}, album: "A", stored: []string{"A", "B"}},
		"an album left without a picture has no cover": {
			songs: []string{"A"}, changes: []change{{"1.wav", ""}}, want: []string{""}, album: ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			write := func(file, picture string) {
				path := filepath.Join(root, "A", file)
				tg := tags(file, "Ann", "Ex", file[:1])
				if c.mixed {
					tg[taglib.Artist] = []string{file}
				}
				if c.tagged {
					tg[taglib.AlbumArtist] = []string{"Ann"}
				}
				writeWAV(t, path, tg)
				if picture != "" {
					require.NoError(t, taglib.WriteImage(path, pic(picture)))
				}
			}
			for i, p := range c.songs {
				write([]string{"1.wav", "2.wav", "3.wav"}[i], p)
			}
			if c.folder != "" {
				require.NoError(t, os.WriteFile(filepath.Join(root, "A/cover.jpg"), pic(c.folder), 0o644))
			}
			s, _ := newLibrary(t, root, nil)
			_, err := s.Scan(ctx, nil)
			require.NoError(t, err)
			for _, ch := range c.changes {
				write(ch.file, ch.picture)
			}
			_, err = s.Scan(ctx, nil)
			require.NoError(t, err)

			shows := func(id string) string {
				if id == "" {
					return ""
				}
				path, err := s.Cover(ctx, id, 0)
				require.NoError(t, err)
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				return string(data[4:])
			}
			albums, err := s.Albums(ctx, "")
			require.NoError(t, err)
			require.Len(t, albums, 1)
			album, err := s.Album(ctx, albums[0].ID)
			require.NoError(t, err)
			if c.album != "" {
				assert.Equal(t, album.ID, album.CoverID)
			}
			assert.Equal(t, c.album, shows(album.CoverID))
			var got []string
			for _, track := range album.Tracks {
				shown := shows(track.CoverID)
				if track.CoverID == album.ID {
					shown = "=" + shown
				}
				got = append(got, shown)
			}
			assert.Equal(t, c.want, got)

			// The cache holds each picture once, however many names it has.
			var files []os.FileInfo
			var stored []string
			require.NoError(t, filepath.WalkDir(s.coverDir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				info, err := d.Info()
				if err != nil || slices.ContainsFunc(files, func(f os.FileInfo) bool { return os.SameFile(f, info) }) {
					return err
				}
				data, err := os.ReadFile(path)
				files, stored = append(files, info), append(stored, string(data[4:]))
				return err
			}))
			assert.ElementsMatch(t, c.stored, stored)
		})
	}
}

func TestAFileWithSeveralPicturesShowsItsFrontCover(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "1.wav")
	writeWAV(t, path, tags("One", "Ann", "Ex", "1"))
	require.NoError(t, taglib.WriteImageOptions(path, pic("back"), 0, "Back Cover", "", "image/jpeg"))
	require.NoError(t, taglib.WriteImageOptions(path, pic("front"), 1, "Front Cover", "", "image/jpeg"))
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	page, err := s.TrackPage(ctx, source.TrackQuery{})
	require.NoError(t, err)
	require.Len(t, page.Tracks, 1)
	file, err := s.Cover(ctx, page.Tracks[0].CoverID, 0)
	require.NoError(t, err)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "front", string(data[4:]))
}

func TestAnExistingIndexGetsTheSongsPictures(t *testing.T) {
	ctx := context.Background()
	root, path := t.TempDir(), filepath.Join(t.TempDir(), "library.db")
	song := filepath.Join(root, "1.wav")
	writeWAV(t, song, tags("One", "Ann", "Ex", "1"))
	require.NoError(t, taglib.WriteImage(song, pic("own")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cover.jpg"), pic("folder"), 0o644))

	store, err := library.Open(ctx, path)
	require.NoError(t, err)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true,
		Config: map[string]any{"folders": []any{root}}}))
	libs, err := store.Libraries(ctx)
	require.NoError(t, err)
	src, err := Factory(store)(libs[0], source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	_, err = src.(*Source).Scan(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, src.(*Source).Close())
	require.NoError(t, store.Close())

	// The index as the release before left it.
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	var version int
	require.NoError(t, db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	for _, q := range []string{"DROP INDEX tracks_picture", "ALTER TABLE tracks DROP COLUMN cover", "DROP TABLE old_pictures", "DROP TABLE artist_pictures",
		"ALTER TABLE tracks DROP COLUMN first_seen", "ALTER TABLE playlist_added DROP COLUMN seen",
		"UPDATE tracks SET cover_id = ''", "UPDATE albums SET cover_id = ''", fmt.Sprintf("PRAGMA user_version = %d", version-4)} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, db.Close())

	s, _ := reopen(t, root, path)
	page, err := s.TrackPage(ctx, source.TrackQuery{})
	require.NoError(t, err)
	require.Len(t, page.Tracks, 1)
	file, err := s.Cover(ctx, page.Tracks[0].CoverID, 0)
	require.NoError(t, err)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "own", string(data[4:]))
}

// History, the queue and playlists keep the cover id a song had when it went in.
func TestAPictureThatIsGoneGivesWayToTheSongsCover(t *testing.T) {
	for name, c := range map[string]struct {
		changes []string // the second song's picture, rescan by rescan; "gone" deletes the file
		want    string
	}{
		"its new picture":                 {[]string{"C"}, "C"},
		"its newest, after several":       {[]string{"C", "D"}, "D"},
		"the album's, without one":        {[]string{""}, "A"},
		"the album's, once the file goes": {[]string{"gone"}, "A"},
		"the album's, changed then gone":  {[]string{"C", "gone"}, "A"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			write := func(file, picture string) {
				path := filepath.Join(root, file)
				writeWAV(t, path, tags(file, "Ann", "Ex", file[:1]))
				if picture != "" {
					require.NoError(t, taglib.WriteImage(path, pic(picture)))
				}
			}
			write("1.wav", "A")
			write("2.wav", "B")
			s, _ := newLibrary(t, root, nil)
			_, err := s.Scan(ctx, nil)
			require.NoError(t, err)
			page, err := s.TrackPage(ctx, source.TrackQuery{Sort: source.SortAlbum})
			require.NoError(t, err)
			require.Len(t, page.Tracks, 2)
			old := page.Tracks[1].CoverID
			require.NotEqual(t, page.Tracks[1].AlbumID, old)

			for _, picture := range c.changes {
				if picture == "gone" {
					require.NoError(t, os.Remove(filepath.Join(root, "2.wav")))
				} else {
					write("2.wav", picture)
				}
				_, err = s.Scan(ctx, nil)
				require.NoError(t, err)
			}

			file, err := s.Cover(ctx, old, 0)
			require.NoError(t, err)
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Equal(t, c.want, string(data[4:]))
		})
	}
}

// A cache cleaner takes the pictures copied out of the files; a full disk
// keeps them from being written. A rescan brings them back.
func TestARescanBringsBackLostPictures(t *testing.T) {
	for name, lose := range map[string]struct {
		before, after func(t *testing.T, coverDir string)
	}{
		"the cache folder was emptied": {after: func(t *testing.T, dir string) { require.NoError(t, os.RemoveAll(dir)) }},
		"the picture couldn't be written": {
			before: func(t *testing.T, dir string) {
				require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0o700))
				require.NoError(t, os.WriteFile(dir, nil, 0o600))
			},
			after: func(t *testing.T, dir string) { require.NoError(t, os.Remove(dir)) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			path := filepath.Join(root, "1.wav")
			writeWAV(t, path, tags("One", "Ann", "Ex", "1"))
			require.NoError(t, taglib.WriteImage(path, pic("own")))
			s, _ := newLibrary(t, root, nil)
			if lose.before != nil {
				lose.before(t, s.coverDir)
			}
			_, err := s.Scan(ctx, nil)
			require.NoError(t, err)
			lose.after(t, s.coverDir)
			_, err = s.Scan(ctx, nil)
			require.NoError(t, err)

			page, err := s.TrackPage(ctx, source.TrackQuery{})
			require.NoError(t, err)
			require.Len(t, page.Tracks, 1)
			file, err := s.Cover(ctx, page.Tracks[0].CoverID, 0)
			require.NoError(t, err)
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Equal(t, "own", string(data[4:]))
		})
	}
}
