package library

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A restored backup brings marks, picks and libraries back. Merging keeps what
// is here; replacing drops what the backup doesn't name, and what was kept by
// id for a library that now reads other data.
func TestRestoringABackup(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store, err := Open(ctx, dbPath(s.T))
	require.NoError(s, err)
	s.Cleanup(func() { store.Close() })
	lib := func(id, url, user string, extra map[string]any) source.Library {
		cfg := map[string]any{"url": url, "username": user}
		for k, v := range extra {
			cfg[k] = v
		}
		return source.Library{ID: id, Kind: "subsonic", Name: id, Enabled: true, Config: cfg}
	}
	own := map[string]any{"syncFavorites": false}
	for _, l := range []source.Library{
		lib("same", "http://a", "u", nil), lib("account", "http://b", "u", own),
		lib("synced", "http://c", "u", nil), lib("extra", "http://d", "u", nil),
	} {
		require.NoError(s, store.AddLibrary(ctx, l))
		require.NoError(s, store.SetScanned(ctx, l.ID))
		require.NoError(s, store.SetCatalogStamp(ctx, l.ID, "s1"))
		require.NoError(s, store.AddServerAlbum(ctx, l.ID, source.Album{ID: "al", Name: "A", Tracks: []source.Track{{ID: "t", Title: "T"}}}, true))
	}
	mark := func(lib, id string) Mark {
		return Mark{Library: lib, Kind: source.ItemTrack, ID: id, Favorite: true, ChangedAt: 5}
	}
	marked := func() []string {
		marks, err := store.Marks(ctx)
		require.NoError(s, err)
		out := []string{}
		for _, m := range marks {
			out = append(out, m.Library+"/"+m.ID)
		}
		return out
	}
	libraries := func() (ids []string, scanned map[string]bool, tracks map[string]int) {
		libs, err := store.Libraries(ctx)
		require.NoError(s, err)
		scanned, tracks = map[string]bool{}, map[string]int{}
		for _, l := range libs {
			ids = append(ids, l.ID)
			scanned[l.ID] = store.Synced(ctx, l.ID)
			tracks[l.ID], err = store.TrackCount(ctx, l.ID)
			require.NoError(s, err)
		}
		return ids, scanned, tracks
	}

	s.Step("marks and picks of unknown libraries are left out")
	require.NoError(s, store.RestoreMarks(ctx, []Mark{mark("same", "t"), mark("account", "t"), mark("synced", "t"), mark("nowhere", "t")}, false))
	picks := []Pick{
		{Library: "same", ID: "t", PickLibrary: "extra", PickID: "t"},
		{Library: "account", ID: "t", PickLibrary: "same", PickID: "t"},
		{Library: "same", ID: "u", PickLibrary: "nowhere", PickID: "t"},
		{Library: "nowhere", ID: "t", PickLibrary: "same", PickID: "t"},
	}
	require.NoError(s, store.RestorePicks(ctx, picks, false))
	assert.Equal(s, []string{"account/t", "same/t", "synced/t"}, marked())
	got, err := store.Picks(ctx)
	require.NoError(s, err)
	assert.Equal(s, []Pick{picks[1], picks[0]}, got)

	s.Step("merging keeps what is here")
	require.NoError(s, store.RestoreMarks(ctx, []Mark{mark("same", "new")}, false))
	require.NoError(s, store.RestoreLibraries(ctx, []source.Library{lib("same", "http://other", "u", nil), lib("added", "http://e", "u", nil)}, false))
	assert.Equal(s, []string{"account/t", "same/new", "same/t", "synced/t"}, marked())
	ids, scanned, tracks := libraries()
	assert.ElementsMatch(s, []string{"account", "added", "extra", "same", "synced"}, ids)
	assert.True(s, scanned["same"])
	assert.Equal(s, 1, tracks["same"])
	kept, err := store.Libraries(ctx)
	require.NoError(s, err)
	for _, l := range kept {
		if l.ID == "same" {
			assert.Equal(s, "http://a", l.Config["url"])
		}
	}

	s.Step("replacing forgets the index and marks of a library that reads other data")
	require.NoError(s, store.RestoreLibraries(ctx, []source.Library{
		lib("same", "http://a", "u", nil), lib("account", "http://b", "other", own), lib("synced", "http://c", "other", nil),
	}, true))
	ids, scanned, tracks = libraries()
	assert.ElementsMatch(s, []string{"account", "same", "synced"}, ids)
	assert.Equal(s, map[string]bool{"account": false, "same": true, "synced": false}, scanned)
	assert.Equal(s, map[string]int{"account": 0, "same": 1, "synced": 0}, tracks)
	assert.Equal(s, []string{"account/t", "same/new", "same/t"}, marked(), "another account of one server keeps the app's own hearts")
	got, err = store.Picks(ctx)
	require.NoError(s, err)
	assert.Empty(s, got, "no pick outlives the data it names")

	s.Step("only a library whose config changed is scanned again")
	require.NoError(s, store.SetScanned(ctx, "account"))
	kept = []source.Library{lib("same", "http://a", "u", nil), lib("account", "http://b", "other", own)}
	require.NoError(s, store.RestoreLibraries(ctx, kept, true))
	scans, err := store.LastScans(ctx)
	require.NoError(s, err)
	assert.Len(s, scans, 2)
	require.NoError(s, store.RestoreLibraries(ctx, []source.Library{kept[0], lib("account", "http://b", "other", map[string]any{"syncFavorites": false, "new": true})}, true))
	scans, err = store.LastScans(ctx)
	require.NoError(s, err)
	assert.Contains(s, scans, "same")
	assert.NotContains(s, scans, "account")

	s.Step("another server takes the app's hearts too")
	require.NoError(s, store.RestoreLibraries(ctx, []source.Library{lib("same", "http://a", "u", nil), lib("account", "http://z", "other", own)}, true))
	assert.Equal(s, []string{"same/new", "same/t"}, marked())

	s.Step("replacing marks and picks leaves only the backup's")
	require.NoError(s, store.RestorePicks(ctx, []Pick{{Library: "same", ID: "t", PickLibrary: "account", PickID: "t"}}, false))
	require.NoError(s, store.RestoreMarks(ctx, []Mark{mark("account", "only")}, true))
	require.NoError(s, store.RestorePicks(ctx, nil, true))
	assert.Equal(s, []string{"account/only"}, marked())
	got, err = store.Picks(ctx)
	require.NoError(s, err)
	assert.Empty(s, got)

	s.Step("an address that only changes in spelling is the same server")
	assert.False(s, OtherServer("http://a", "http://a/"))
	assert.True(s, OtherServer("http://a", "http://b"))
}
