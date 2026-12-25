package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-music/core/internal/source"
)

// disc is the files of one folder of the album "Nine" by "Ar".
type disc struct {
	dir           string
	first, count  int
	year, release string
	discNo        string
}

func writeDisc(t *testing.T, root string, d disc) []string {
	t.Helper()
	var files []string
	for i := d.first; i < d.first+d.count; i++ {
		tg := tags(fmt.Sprintf("Song %d", i), "Ar", "Nine", fmt.Sprint(i))
		tg[taglib.AlbumArtist] = []string{"Ar"}
		for key, value := range map[string]string{taglib.Date: d.year, "MUSICBRAINZ_ALBUMID": d.release, taglib.DiscNumber: d.discNo} {
			if value != "" {
				tg[key] = []string{value}
			}
		}
		path := filepath.Join(root, d.dir, fmt.Sprintf("%02d.wav", i))
		writeWAV(t, path, tg)
		files = append(files, path)
	}
	return files
}

// nines are the track counts of the albums named Nine, sorted.
func nines(t *testing.T, s *Source) []int {
	t.Helper()
	var counts []int
	for _, a := range albumsOf(t, s)["Nine"] {
		counts = append(counts, a.TrackCount)
	}
	slices.Sort(counts)
	return counts
}

func TestEditionsOfOneAlbumStayApart(t *testing.T) {
	plain := hashID("ar", "nine")
	for name, tc := range map[string]struct {
		discs []disc
		want  []int
	}{
		"another year and folder": {[]disc{{dir: "Nine", first: 1, count: 3, year: "1990"}, {dir: "Nine (Remaster)", first: 1, count: 4, year: "2011"}}, []int{3, 4}},
		"another folder only":     {[]disc{{dir: "a", first: 1, count: 3}, {dir: "b", first: 1, count: 3}}, []int{3, 3}},
		"another release id": {[]disc{{dir: "a", first: 1, count: 3, release: "r1"},
			{dir: "b", first: 4, count: 2, release: "r2"}}, []int{2, 3}},
		"each edition in disc folders": {[]disc{{dir: "old/CD1", first: 1, count: 2}, {dir: "old/CD2", first: 1, count: 2},
			{dir: "new/CD1", first: 1, count: 3}, {dir: "new/CD2", first: 1, count: 3}}, []int{4, 6}},
		"discs in sub folders":        {[]disc{{dir: "Nine/CD1", first: 1, count: 3}, {dir: "Nine/CD2", first: 1, count: 3}}, []int{6}},
		"discs beside each other":     {[]disc{{dir: "Nine (Disc 1)", first: 1, count: 3}, {dir: "Nine (Disc 2)", first: 1, count: 3}}, []int{6}},
		"discs told by their tags":    {[]disc{{dir: "one", first: 1, count: 3, discNo: "1"}, {dir: "two", first: 1, count: 3, discNo: "2"}}, []int{6}},
		"spread over folders":         {[]disc{{dir: "a", first: 1, count: 3}, {dir: "b", first: 4, count: 3, year: "1991"}}, []int{6}},
		"a stray copy of one track":   {[]disc{{dir: "a", first: 1, count: 5}, {dir: "Loved", first: 2, count: 1}}, []int{6}},
		"one release id in two discs": {[]disc{{dir: "x", first: 1, count: 2, release: "r1"}, {dir: "y", first: 3, count: 2, release: "r1"}}, []int{4}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range tc.discs {
				writeDisc(t, root, d)
			}
			s := scanned(t, root)
			assert.Equal(t, tc.want, nines(t, s))
			for _, a := range albumsOf(t, s)["Nine"] {
				if len(tc.want) == 1 {
					assert.Equal(t, plain, a.ID, "an album that doesn't collide keeps its id")
				} else {
					assert.True(t, strings.HasPrefix(a.ID, plain+"~"), a.ID)
				}
			}
		})
	}
}

func TestAMergedAlbumOfAnUpgradedLibrarySplitsAndKeepsItsMarks(t *testing.T) {
	for name, tagged := range map[string]bool{"with album artist": true, "without album artist": false} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			files := append(writeDisc(t, root, disc{dir: "old", first: 1, count: 3, year: "1990"}),
				writeDisc(t, root, disc{dir: "new", first: 1, count: 4, year: "2011"})...)
			if !tagged {
				for _, f := range files {
					require.NoError(t, taglib.WriteTags(f, map[string][]string{taglib.AlbumArtist: {}}, 0))
				}
			}
			dbPath := filepath.Join(t.TempDir(), "library.db")
			oldIndex(t, root, dbPath, files)
			plain := hashID("ar", "nine")
			setMark(t, dbPath, source.ItemAlbum, plain, true, 4, 100)

			s, store := reopen(t, root, dbPath)
			assert.Equal(t, []int{3, 4}, nines(t, s))
			got, err := s.Album(ctx, plain)
			require.NoError(t, err, "the old id still opens an album")
			assert.Len(t, got.Tracks, 4, "the edition most of its tracks went to")
			assert.Equal(t, 2011, got.Year)
			assert.True(t, got.Favorite)
			assert.Equal(t, 4, got.Rating)
			moves, err := store.AlbumMoves(ctx, "lib1")
			require.NoError(t, err)
			assert.Equal(t, got.ID, moves[plain])
		})
	}
}

func TestAnAlbumFollowsASecondEditionComingAndGoing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeDisc(t, root, disc{dir: "old", first: 1, count: 3, year: "1990"})
	s := scanned(t, root)
	plain := hashID("ar", "nine")
	require.NoError(t, s.SetFavorite(ctx, source.ItemAlbum, plain, true))

	writeDisc(t, root, disc{dir: "new", first: 1, count: 4, year: "2011"})
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, []int{3, 4}, nines(t, s))
	old, err := s.Album(ctx, plain)
	require.NoError(t, err)
	assert.Equal(t, 1990, old.Year, "the favorite stays with the edition that was there")
	assert.True(t, old.Favorite)
	first := old.ID

	require.NoError(t, os.RemoveAll(filepath.Join(root, "new")))
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, []int{3}, nines(t, s))
	back, err := s.Album(ctx, first)
	require.NoError(t, err)
	assert.Equal(t, plain, back.ID)
	assert.True(t, back.Favorite)
}

func TestEachEditionHasItsOwnCover(t *testing.T) {
	root := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\n")
	for i, dir := range []string{"old", "new"} {
		for _, f := range writeDisc(t, root, disc{dir: dir, first: 1, count: 2}) {
			require.NoError(t, taglib.WriteImage(f, append(slices.Clone(png), byte(i))))
		}
	}
	s := scanned(t, root)
	var art []string
	for _, a := range albumsOf(t, s)["Nine"] {
		path, err := s.store.Cover(context.Background(), s.lib.ID, a.ID)
		require.NoError(t, err)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		art = append(art, string(data))
	}
	assert.ElementsMatch(t, []string{string(png) + "\x00", string(png) + "\x01"}, art)
}

// Playlists and the saved queue keep the cover id an album had before.
func TestTheCoverIDFromBeforeASplitStillFindsACover(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	art := []byte("\x89PNG\r\n\x1a\n")
	add := func(dir, year string) {
		for _, f := range writeDisc(t, root, disc{dir: dir, first: 1, count: 2, year: year}) {
			require.NoError(t, taglib.WriteImage(f, art))
		}
	}
	add("old", "1990")
	s := scanned(t, root)
	add("new", "2011")
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	path, err := s.Cover(ctx, hashID("ar", "nine"), 0)
	require.NoError(t, err)
	assert.FileExists(t, path)
}
