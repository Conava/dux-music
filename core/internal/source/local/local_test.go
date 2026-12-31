package local

import (
	"context"
	"encoding/binary"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// writeWAV writes one second of silence, tagged when tags is not nil.
func writeWAV(t *testing.T, path string, tags map[string][]string) {
	t.Helper()
	const rate, n = 8000, 8000
	data := make([]byte, 44+2*n)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+2*n))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(2*n))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, data, 0o644))
	if tags != nil {
		require.NoError(t, taglib.WriteTags(path, tags, 0))
	}
}

func tags(title, artist, album, track string) map[string][]string {
	return map[string][]string{
		taglib.Title: {title}, taglib.Artist: {artist}, taglib.Album: {album},
		taglib.TrackNumber: {track}, taglib.Date: {"2021-03-04"},
	}
}

func newLibrary(t *testing.T, root string, meter *loudness.Meter) (*Source, *library.Store) {
	t.Helper()
	return newLibraryWith(t, root, meter, nil)
}

// newLibraryWith adds extra config keys to the library's folder list.
func newLibraryWith(t *testing.T, root string, meter *loudness.Meter, extra map[string]any) (*Source, *library.Store) {
	t.Helper()
	ctx := context.Background()
	store := newStore(t)
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{root}}}
	maps.Copy(lib.Config, extra)
	require.NoError(t, store.AddLibrary(ctx, lib))
	src, err := Factory(store)(lib, source.Env{CacheDir: t.TempDir(), Meter: meter})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	src.(*Source).Start()
	return src.(*Source), store
}

func TestALibraryFromScanToFavorites(t *testing.T) {
	st := testenv.NewSteps(t)
	ctx := context.Background()
	root, other := t.TempDir(), t.TempDir()
	writeWAV(t, filepath.Join(root, "A/X/02.wav"), tags("Two", "Ann", "Ex", "2/9"))
	writeWAV(t, filepath.Join(root, "A/X/01.wav"), tags("One\x07", "Ann", "Ex", "1/9"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "A/X/cover.jpg"), []byte("jpg"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "A/X/notes.txt"), []byte("x"), 0o644))
	writeWAV(t, filepath.Join(root, ".hidden/skip.wav"), tags("Hidden", "Ann", "Ex", "3"))
	writeWAV(t, filepath.Join(other, "Y/only.wav"), tags("Solo", "Bob", "Why", "1"))
	writeWAV(t, filepath.Join(other, "untagged.wav"), nil)

	store := newStore(t)
	lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true,
		Config: map[string]any{"folders": []any{root, other, "relative/ignored"}}}
	require.NoError(t, store.AddLibrary(ctx, lib))
	src, err := Factory(store)(lib, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	s := src.(*Source)

	st.Step("the first scan reads every visible audio file")
	stats, err := s.Scan(ctx, nil)
	require.NoError(st, err)
	assert.Equal(st, source.ScanStats{Seen: 4, Updated: 4}, stats)

	artists, err := s.Artists(ctx)
	require.NoError(st, err)
	var names []string
	for _, a := range artists {
		names = append(names, a.Name)
	}
	assert.Equal(st, []string{"Ann", "Bob", "Unknown Artist"}, names)

	albums, err := s.Albums(ctx, artists[0].ID)
	require.NoError(st, err)
	require.Len(st, albums, 1)
	album, err := s.Album(ctx, albums[0].ID)
	require.NoError(st, err)
	require.Len(st, album.Tracks, 2)
	one := album.Tracks[0]
	assert.Equal(st, "One", one.Title, "ordered by track number, control characters dropped")
	assert.Equal(st, 2, album.Tracks[1].TrackNo)
	assert.Equal(st, 2021, album.Year)
	assert.InDelta(st, 1.0, one.Duration, 0.01)
	cover, err := s.Cover(ctx, album.CoverID, 0)
	require.NoError(st, err)
	assert.Equal(st, filepath.Join(root, "A/X/cover.jpg"), cover)
	path, err := s.StreamURL(ctx, one.ID)
	require.NoError(st, err)
	assert.Equal(st, filepath.Join(root, "A/X/01.wav"), path)
	_, err = s.StreamURL(ctx, "nothing")
	assert.Error(st, err)
	count, err := s.TrackCount(ctx)
	require.NoError(st, err)
	assert.Equal(st, 4, count)

	st.Step("favorites and ratings survive a rescan that rereads nothing")
	require.NoError(st, s.SetRating(ctx, source.ItemTrack, one.ID, 4))
	require.NoError(st, s.SetFavorite(ctx, source.ItemTrack, one.ID, true))
	require.NoError(st, s.SetFavorite(ctx, source.ItemAlbum, album.ID, true))
	assert.Error(st, s.SetRating(ctx, source.ItemTrack, one.ID, 6))
	assert.Error(st, s.SetFavorite(ctx, "genre", "x", true))
	stats, err = s.Scan(ctx, nil)
	require.NoError(st, err)
	assert.Equal(st, source.ScanStats{Seen: 4}, stats, "unchanged files are not reread")
	got, err := s.Track(ctx, one.ID)
	require.NoError(st, err)
	assert.True(st, got.Favorite)
	assert.Equal(st, 4, got.Rating, "setting the favorite keeps the rating")
	fav, err := s.Favorites(ctx)
	require.NoError(st, err)
	require.Len(st, fav.Tracks, 1)
	assert.Equal(st, "One", fav.Tracks[0].Title)
	require.Len(st, fav.Albums, 1)
	assert.True(st, fav.Albums[0].Favorite)
	assert.Empty(st, fav.Artists)

	st.Step("only what is set here is written into files")
	marked, err := s.MarkedFiles(ctx)
	require.NoError(st, err)
	require.Len(st, marked, 1)
	assert.Equal(st, path, marked[0].Path)
	item, err := s.TrackFile(ctx, one.ID)
	require.NoError(st, err)
	assert.Equal(st, marked[0].Mark, item.Mark)
	assert.Equal(st, 4, item.Mark.Rating)
	require.NoError(st, s.SetFavorite(ctx, source.ItemTrack, one.ID, false))
	fav, err = s.Favorites(ctx)
	require.NoError(st, err)
	assert.Empty(st, fav.Tracks)

	st.Step("a removed file is dropped with its artist")
	require.NoError(st, os.Remove(filepath.Join(other, "Y/only.wav")))
	stats, err = s.Scan(ctx, nil)
	require.NoError(st, err)
	assert.Equal(st, 1, stats.Removed)
	artists, err = s.Artists(ctx)
	require.NoError(st, err)
	assert.Len(st, artists, 2)
	res, err := s.Search(ctx, "tw", 10)
	require.NoError(st, err)
	require.Len(st, res.Tracks, 1)
	assert.Equal(st, "Two", res.Tracks[0].Title)

	st.Step("a scan that gets on finishes although a rebuild closed its source")
	writeWAV(st.T, filepath.Join(root, "A/X/03.wav"), tags("Three", "Ann", "Ex", "3"))
	stats, err = s.Scan(ctx, func(int, int) { assert.NoError(st, s.Close()) })
	require.NoError(st, err)
	assert.Equal(st, 1, stats.Updated)
}

// browse.tracks on a local library pages straight from the index, and a
// remaster sorts and is found under the year the music came out.
func TestTrackPage(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	put := func(path, title, artist, album, year, original string, age time.Duration) {
		tg := tags(title, artist, album, "1")
		tg[taglib.Date] = []string{year}
		if original != "" {
			tg["ORIGINALDATE"] = []string{original}
		}
		writeWAV(t, filepath.Join(root, path), tg)
		mt := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(filepath.Join(root, path), mt, mt))
	}
	put("a.wav", "Charlie", "Bob", "Old", "2019", "1971", 48*time.Hour)
	put("b.wav", "alpha", "Ann", "Zed", "2020", "", 24*time.Hour)
	put("c.wav", "Bravo", "Cat", "Mid", "2000", "", time.Hour)
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	for _, c := range []struct {
		name          string
		sort          string
		offset, limit int
		want          []string
	}{
		{"by album artist", source.SortDefault, 0, 0, []string{"alpha", "Charlie", "Bravo"}},
		{"by title", source.SortTitle, 0, 0, []string{"alpha", "Bravo", "Charlie"}},
		{"one page", source.SortTitle, 1, 1, []string{"Bravo"}},
		{"by album", source.SortAlbum, 0, 0, []string{"Bravo", "Charlie", "alpha"}},
		{"by original year", source.SortYear, 0, 0, []string{"Charlie", "Bravo", "alpha"}},
		{"newest first", source.SortAdded, 0, 0, []string{"Bravo", "alpha", "Charlie"}},
		{"past the end", source.SortTitle, 5, 10, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := s.TrackPage(ctx, source.TrackQuery{Sort: c.sort, Offset: c.offset, Limit: c.limit})
			require.NoError(t, err)
			assert.Equal(t, 3, page.Total)
			assert.Equal(t, c.sort, page.Sort)
			var got []string
			for _, tr := range page.Tracks {
				got = append(got, tr.Title)
				if tr.Title == "Charlie" {
					assert.Equal(t, []int{2019, 1971}, []int{tr.Year, tr.OriginalYear})
				}
			}
			assert.Equal(t, c.want, got)
		})
	}
	found, err := s.Search(ctx, "1971", 10)
	require.NoError(t, err)
	require.Len(t, found.Albums, 1)
	assert.Equal(t, "Old", found.Albums[0].Name)
}

// With subfolders off only the files directly in a library folder are tracks;
// a library stored without the key reads nested folders.
func TestScanSubfolders(t *testing.T) {
	for _, c := range []struct {
		name   string
		config map[string]any
		want   map[string]string // nil: the config is refused
	}{
		{"absent means on", nil, map[string]string{"Top": "", "Deep": ""}},
		{"on", map[string]any{source.ConfigSubfolders: true}, map[string]string{"Top": "", "Deep": ""}},
		{"off", map[string]any{source.ConfigSubfolders: false}, map[string]string{"Top": ""}},
		{"anything but a boolean is refused", map[string]any{source.ConfigSubfolders: "no"}, nil},
		{"no absolute folder is refused", map[string]any{"folders": []any{"relative"}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeWAV(t, filepath.Join(root, "top.wav"), tags("Top", "Ann", "Ex", "1"))
			writeWAV(t, filepath.Join(root, "Sub/deep.wav"), tags("Deep", "Ann", "Ex", "2"))
			if c.want == nil {
				lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{root}}}
				maps.Copy(lib.Config, c.config)
				_, err := Factory(newStore(t))(lib, source.Env{CacheDir: t.TempDir()})
				require.Error(t, err)
				return
			}
			s, _ := newLibraryWith(t, root, nil, c.config)
			_, err := s.Scan(context.Background(), nil)
			require.NoError(t, err)
			assert.Equal(t, c.want, state(t, s))
		})
	}
}

// Files played by path, outside any library. Only visible audio files count,
// not the hidden copies a tag write stages.
func TestFilesPlayedByPath(t *testing.T) {
	st := testenv.NewSteps(t)
	ctx := context.Background()
	dir := t.TempDir()
	song := filepath.Join(dir, "a.wav")
	writeWAV(t, song, tags("One", "Ann", "Ex", "1"))
	for _, name := range []string{".a.wav.123.wav", ".hidden/b.wav"} {
		writeWAV(t, filepath.Join(dir, name), nil)
	}
	txt := filepath.Join(dir, "a.txt")
	require.NoError(t, os.WriteFile(txt, []byte("x"), 0o644))
	folder := filepath.Join(dir, "folder.wav")
	require.NoError(t, os.Mkdir(folder, 0o755))
	junk := filepath.Join(t.TempDir(), "junk.flac")
	require.NoError(t, os.WriteFile(junk, []byte("junk"), 0o644))

	st.Step("a song is its own id, in no album or artist")
	tr, err := Files{}.Track(ctx, song)
	require.NoError(st, err)
	assert.Equal(st, []string{FilesLibrary, song, "One", "", ""}, []string{tr.Library, tr.ID, tr.Title, tr.AlbumID, tr.ArtistID})
	assert.Equal(st, FilesLibrary, Files{}.Library().ID)
	url, err := Files{}.StreamURL(ctx, song)
	require.NoError(st, err)
	assert.Equal(st, song, url)
	require.NoError(st, Files{}.Close())

	st.Step("other paths have no stream")
	for _, id := range []string{txt, "relative.wav", folder, filepath.Join(dir, "missing.flac")} {
		_, err := Files{}.StreamURL(ctx, id)
		assert.Error(st, err, id)
		_, err = Files{}.Track(ctx, id)
		assert.Error(st, err, id)
	}
	_, err = Files{}.Track(ctx, junk)
	assert.Error(st, err, "a file without readable tags")

	st.Step("collecting a folder skips hidden files and folders")
	got, err := Collect(ctx, dir)
	require.NoError(st, err)
	assert.Equal(st, []string{song}, got)
	got, err = Collect(ctx, song)
	require.NoError(st, err)
	assert.Equal(st, []string{song}, got, "a single file")
	_, err = Collect(ctx, txt)
	assert.Error(st, err)
}

func TestLoudnessIsMeasuredOnlyWithoutReplayGain(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	tagged := tags("Tagged", "Ann", "Ex", "1")
	tagged["REPLAYGAIN_TRACK_GAIN"] = []string{"-6.50 dB"}
	writeWAV(t, filepath.Join(root, "tagged.wav"), tagged)
	writeWAV(t, filepath.Join(root, "plain.wav"), tags("Plain", "Ann", "Ex", "2"))

	s, store := newLibrary(t, root, &loudness.Meter{})
	assert.Contains(t, s.Notices(), source.Notice{Code: source.NoticeNoFFmpeg,
		Message: "ffmpeg is not installed, so tracks without ReplayGain tags play without loudness correction"}, "a missing ffmpeg is reported")
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	pending, err := store.PendingMeasure(ctx, "lib1", false, 10)
	require.NoError(t, err)
	assert.Len(t, pending, 1, "only the file without ReplayGain tags waits for measuring")

	meter := loudness.Find(false)
	if !meter.Available() {
		t.Skip("ffmpeg not installed")
	}
	meter.SetWanted(false, false)
	m, store := newLibrary(t, root, meter)
	assert.Empty(t, m.Notices())
	_, err = m.Scan(ctx, nil)
	require.NoError(t, err)
	time.Sleep(300 * time.Millisecond)
	pending, err = store.PendingMeasure(ctx, "lib1", false, 10)
	require.NoError(t, err)
	assert.Len(t, pending, 1, "nothing is measured while ReplayGain is off")
	meter.SetWanted(true, false)
	require.Eventually(t, func() bool {
		pending, _ := store.PendingMeasure(ctx, "lib1", false, 10)
		return len(pending) == 0
	}, testenv.Wait, 20*time.Millisecond)
	pending, err = store.PendingMeasure(ctx, "lib1", true, 10)
	require.NoError(t, err)
	assert.Len(t, pending, 1, "the tagged file still lacks its silence")
	// Turning skipping silence on wakes the finished loop for the backfill.
	meter.SetWanted(true, true)
	require.Eventually(t, func() bool {
		pending, _ := store.PendingMeasure(ctx, "lib1", true, 10)
		return len(pending) == 0
	}, testenv.Wait, 20*time.Millisecond)
	tracks, err := m.RandomTracks(ctx, 10)
	require.NoError(t, err)
	for _, tr := range tracks {
		_, measured := m.LoudnessGain(ctx, tr.ID)
		assert.Equal(t, tr.Title == "Plain", measured, tr.Title)
		d, err := m.Details(ctx, "track", tr.ID)
		require.NoError(t, err)
		require.NotNil(t, d.ReplayGain, tr.Title)
		assert.Equal(t, measured, d.ReplayGain.Measured != nil, "the details show the measured gain")
	}
}
