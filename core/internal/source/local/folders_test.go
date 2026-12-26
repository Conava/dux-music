package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func entries(list []source.FolderEntry) []string {
	out := []string{}
	for _, e := range list {
		s := fmt.Sprintf("%s %d/%d", e.Name, e.Folders, e.Tracks)
		if e.Unavailable {
			s += " away"
		}
		out = append(out, s)
	}
	return out
}

func titles(tracks []source.Track) []string {
	out := []string{}
	for _, t := range tracks {
		out = append(out, t.Title)
	}
	return out
}

func TestFolders(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	music, drive, twin := filepath.Join(base, "Music"), filepath.Join(base, "drive"), filepath.Join(base, "other", "Music")
	file := func(path string) { writeWAV(t, path, tags(filepath.Base(path), "Ann", "Ex", "1")) }
	for _, p := range []string{"10.wav", "2.wav", "B side/track.wav", "a/deep/x.wav", "a/y.wav", "100% _it's_ \"so\"\nnew/q.wav", "bad\xffname/z.wav"} {
		file(filepath.Join(music, p))
	}
	// A neighbour whose name starts like a folder's must not be counted in it.
	file(filepath.Join(music, "a b/n.wav"))
	file(filepath.Join(drive, "Live/l.wav"))
	file(filepath.Join(twin, "t.wav"))
	store := newStore(t)
	s := releaseLibrary(t, store, music, drive, twin)
	folder := func(q source.FolderQuery) source.FolderPage {
		t.Helper()
		page, err := s.Folders(ctx, q)
		require.NoError(t, err, q)
		return page
	}

	top := folder(source.FolderQuery{})
	assert.Equal(t, []string{"Music 5/2", "drive 1/0", "Music (2) 0/1"}, entries(top.Folders))

	got := folder(source.FolderQuery{Path: "Music"})
	assert.Equal(t, []string{"100% _it's_ \"so\"new 0/1", "a 1/1", "a b 0/1", "B side 0/1", "bad�name 0/1"}, entries(got.Folders))
	assert.Equal(t, []string{"2.wav", "10.wav"}, titles(got.Tracks))

	for _, e := range got.Folders {
		assert.NotContains(t, e.Path, "\n")
		inside := folder(source.FolderQuery{Path: e.Path})
		assert.NotEmpty(t, inside.Tracks, "%q opens", e.Path)
		require.Len(t, inside.Crumbs, 2)
		assert.Equal(t, e.Name, inside.Crumbs[1].Name)
	}
	assert.Equal(t, []string{"y.wav"}, titles(folder(source.FolderQuery{Path: "Music/a"}).Tracks))

	var all []string
	for _, ref := range folder(source.FolderQuery{Path: "Music", All: true}).Refs {
		tr, err := s.Track(ctx, ref.ID)
		require.NoError(t, err)
		all = append(all, tr.Title)
	}
	assert.Equal(t, []string{"q.wav", "x.wav", "y.wav", "n.wav", "track.wav", "z.wav", "2.wav", "10.wav"}, all, "folders first, as shown")

	found := folder(source.FolderQuery{Path: "Music", Search: "DEEP"})
	assert.Equal(t, []string{"deep 0/1"}, entries(found.Folders))
	assert.Equal(t, "Music/a/deep", found.Folders[0].Path)
	assert.Empty(t, found.Tracks)
	assert.Equal(t, []string{"x.wav"}, titles(folder(source.FolderQuery{Path: "Music", Search: "x.WAV"}).Tracks))
	assert.Empty(t, folder(source.FolderQuery{Path: "Music/a", Search: "track"}).Tracks, "only below the folder")

	// searching at the top covers every root and its name
	everywhere := folder(source.FolderQuery{Search: "DEEP"})
	require.Len(t, everywhere.Folders, 1)
	assert.Equal(t, "Music/a/deep", everywhere.Folders[0].Path)
	assert.Equal(t, []string{"t.wav"}, titles(folder(source.FolderQuery{Search: "t.wav"}).Tracks))
	assert.Equal(t, []string{"drive 1/0"}, entries(folder(source.FolderQuery{Search: "driv"}).Folders))

	for _, path := range []string{"..", "Music/..", "Music/a/../..", "Music/.", "Music//a", "/etc", "nothing", "Music/nothing",
		"Music/a%2Fdeep", "Music/%", "Music/a/", "drive/.."} {
		_, err := s.Folders(ctx, source.FolderQuery{Path: path})
		assert.Error(t, err, path)
	}

	require.NoError(t, os.Rename(drive, filepath.Join(base, "unplugged")))
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"Music 5/2", "drive 1/0 away", "Music (2) 0/1"}, entries(folder(source.FolderQuery{}).Folders))
	away := folder(source.FolderQuery{Path: "drive"})
	assert.Equal(t, []string{"Live 0/1 away"}, entries(away.Folders))
	assert.NotEmpty(t, folder(source.FolderQuery{Path: "drive/Live"}).Tracks[0].Unavailable)
}

func TestFoldersOfARootInsideAnother(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "Music")
	writeWAV(t, filepath.Join(root, "sub/a.wav"), tags("A", "Ann", "Ex", "1"))
	s := releaseLibrary(t, newStore(t), root, filepath.Join(root, "sub"))
	top, err := s.Folders(ctx, source.FolderQuery{})
	require.NoError(t, err)
	assert.Equal(t, []string{"Music 1/0", "sub 0/1"}, entries(top.Folders))
	for _, path := range []string{"Music/sub", "sub"} {
		page, err := s.Folders(ctx, source.FolderQuery{Path: path})
		require.NoError(t, err)
		assert.Equal(t, []string{"A"}, titles(page.Tracks), path)
	}
}
