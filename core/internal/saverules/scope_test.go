package saverules

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// With Sync favorites off the service's likes are no favorites: the scope is
// the app's hearts only.
func TestFavoritesScopeWithSyncOffIsTheAppsHearts(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	m := e.r.cfg.Libraries
	b := m.Store().BeginCatalog(e.lib, 1, 0)
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "c", Title: "Three"}, true))
	require.NoError(t, b.Commit())
	off := false
	_, err := m.SetOptions(ctx, e.lib, library.Options{SyncFavorites: &off})
	require.NoError(t, err)
	f, err := m.FavoritesFor(e.lib)
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, "c", true))

	list, err := e.r.scope(ctx, Rule{Library: e.lib, Kind: KindFavorites})

	require.NoError(t, err)
	require.Len(t, list.Tracks, 1)
	assert.Equal(t, "c", list.Tracks[0].ID, "the service's likes a and b stay out")
}
