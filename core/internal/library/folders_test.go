package library

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func folderStore(t *testing.T, paths ...string) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	b, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	for _, p := range paths {
		tr := IndexedTrack{Path: p, Size: 1, MTime: 1}
		tr.Library, tr.ID, tr.Title, tr.Artist = "l", p, "Song "+p[len(p)-6:], "Artist"
		require.NoError(t, b.PutTrack(ctx, tr, ""))
	}
	_, err = b.Finish(ctx)
	require.NoError(t, err)
	return s
}

func entries(folders []source.FolderEntry) []string {
	out := []string{}
	for _, f := range folders {
		away := ""
		if f.Unavailable {
			away = " away"
		}
		out = append(out, fmt.Sprintf("%s=%s %d/%d%s", f.Path, f.Name, f.Folders, f.Tracks, away))
	}
	return out
}

func trackIDsOf(tracks []source.Track) []string {
	out := []string{}
	for _, t := range tracks {
		out = append(out, t.ID)
	}
	return out
}

// Folders are browsed and searched from the index, in the order a person reads
// names, and a path only ever leads below the library's own folders.
func TestBrowsingFolders(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := folderStore(s.T,
		"/m/Music/b10.flac", "/m/Music/b2.flac", "/m/Music/Rock/x1.flac", "/m/Music/Rock/Live/y1.flac",
		"/m/Music/100% hits/z1.flac", "/m/Music/tab\there/t1.flac", "/n/Music/n1.flac", "/single.flac")
	roots := []string{"/m/Music", "/n/Music", "/gone", "/single.flac", "/"}
	list := func(q source.FolderQuery) source.FolderPage {
		page, err := store.Folder(ctx, "l", roots, map[string]bool{"/gone": true}, q)
		require.NoError(s, err)
		return page
	}

	s.Step("the roots, those sharing a name numbered and a missing one marked")
	assert.Equal(s, []string{
		"Music=Music 3/2", "Music (2)=Music (2) 0/1", "gone=gone 0/0 away",
		"single.flac=single.flac 0/1", "Root=Root 2/1",
	}, entries(list(source.FolderQuery{}).Folders))

	s.Step("one folder: subfolders and tracks, numbers read as numbers")
	page := list(source.FolderQuery{Path: "Music"})
	assert.Equal(s, []string{"Music/100%25 hits=100% hits 0/1", "Music/Rock=Rock 1/1", "Music/tab%09here=tabhere 0/1"}, entries(page.Folders))
	assert.Equal(s, []string{"/m/Music/b2.flac", "/m/Music/b10.flac"}, trackIDsOf(page.Tracks))

	s.Step("a path from an earlier answer opens, with its crumbs")
	page = list(source.FolderQuery{Path: "Music/tab%09here"})
	assert.Equal(s, []string{"/m/Music/tab\there/t1.flac"}, trackIDsOf(page.Tracks))
	assert.Equal(s, []string{"Music=Music 0/0", "Music/tab%09here=tabhere 0/0"}, entries(page.Crumbs))
	assert.Equal(s, []string{"/m/Music/100% hits/z1.flac"}, trackIDsOf(list(source.FolderQuery{Path: "Music/100% hits"}).Tracks), "a typed %")

	s.Step("every track below, folders first")
	page = list(source.FolderQuery{Path: "Music", All: true})
	var refs []string
	for _, r := range page.Refs {
		refs = append(refs, r.ID)
	}
	assert.Equal(s, []string{"/m/Music/100% hits/z1.flac", "/m/Music/Rock/Live/y1.flac", "/m/Music/Rock/x1.flac",
		"/m/Music/tab\there/t1.flac", "/m/Music/b2.flac", "/m/Music/b10.flac"}, refs)

	s.Step("every track of the source, root by root, a track below two roots once")
	refs = nil
	for _, r := range list(source.FolderQuery{All: true}).Refs {
		refs = append(refs, r.ID)
	}
	assert.Equal(s, []string{"/m/Music/100% hits/z1.flac", "/m/Music/Rock/Live/y1.flac", "/m/Music/Rock/x1.flac",
		"/m/Music/tab\there/t1.flac", "/m/Music/b2.flac", "/m/Music/b10.flac", "/n/Music/n1.flac", "/single.flac"}, refs)

	s.Step("a search below a folder finds tracks and folders")
	page = list(source.FolderQuery{Path: "Music", Search: "live"})
	assert.Empty(s, page.Tracks)
	assert.Equal(s, []string{"Music/Rock/Live=Live 0/1"}, entries(page.Folders))
	assert.Equal(s, []string{"/m/Music/Rock/x1.flac"}, trackIDsOf(list(source.FolderQuery{Path: "Music", Search: "x1.FLAC"}).Tracks))

	s.Step("a search from the top matches roots too and lists a track once")
	page = list(source.FolderQuery{Search: "rock"})
	assert.Equal(s, []string{"Music/Rock=Rock 1/1", "Root/m/Music/Rock=Rock 1/1"}, entries(page.Folders))
	page = list(source.FolderQuery{Search: "music"})
	assert.Contains(s, entries(page.Folders), "Music=Music 3/2")
	assert.Contains(s, entries(page.Folders), "Music (2)=Music (2) 0/1")
	assert.Len(s, list(source.FolderQuery{Search: "x1.flac"}).Tracks, 1, "below two roots")

	s.Step("nothing outside the folders opens")
	for _, path := range []string{"nope", "Music/..", "Music/.", "Music//x", "Music/a%2Fb", "Music/Rock/nothing"} {
		_, err := store.Folder(ctx, "l", roots, nil, source.FolderQuery{Path: path})
		assert.Error(s, err, path)
	}
}
