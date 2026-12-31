package ipc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The window resolves pinned entries and shelves through the moves of
// albums a scan merged.
func TestBrowseAlbumMovesReturnsTheMergedAlbumIDs(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	artists := []source.ArtistRef{{ID: "ar", Name: "Ar"}}
	for gen, album := range []string{"old", "new"} {
		b, err := store.Begin(ctx, "l", int64(gen+1))
		require.NoError(t, err)
		tr := library.IndexedTrack{Path: "/m/x/1.flac", AlbumArtists: artists}
		tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = "l", "t", "old", "ar"
		require.NoError(t, b.PutTrack(ctx, tr, ""))
		tracks, err := b.FolderTracks(ctx, "/m/x")
		require.NoError(t, err)
		_, err = b.RegroupFolder(ctx, "/m/x", []library.AlbumGroup{{ID: album, Name: album, Artist: "Ar", Artists: artists, Tracks: tracks}})
		require.NoError(t, err)
		_, err = b.Finish(ctx)
		require.NoError(t, err)
	}
	libs := library.NewManager(store, source.Registry{}, source.Env{})
	t.Cleanup(libs.Close)
	deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	browse := func(w *ConnWriter, req Request) { handleBrowse(ctx, w, req, deps) }

	for lib, want := range map[string]map[string]string{"l": {"old": "new"}, "other": {}} {
		var got map[string]string
		require.NoError(t, json.Unmarshal(ask(t, browse, "browse.albumMoves", map[string]any{"library": lib}), &got))
		assert.Equal(t, want, got, lib)
	}
}
