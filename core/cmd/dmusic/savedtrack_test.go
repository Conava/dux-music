package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestASavedTrackIsOneInFavoritesOrAPlaylist(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "ytmusic", Name: "YT", Enabled: true}))
	lists, err := playlists.Open(ctx, filepath.Join(t.TempDir(), "playlists.db"))
	require.NoError(t, err)
	t.Cleanup(func() { lists.Close() })
	was := localPlaylists.Swap(&playlists.Service{Store: lists})
	t.Cleanup(func() { localPlaylists.Store(was) })
	on := true
	require.NoError(t, store.SetMark(ctx, "yt", source.ItemTrack, "hearted", &on, nil))
	_, err = lists.Create(ctx, "Mine", []source.Track{{Library: "yt", ID: "listed", Title: "L"}})
	require.NoError(t, err)

	saved := savedTrack(store)
	assert.True(t, saved("yt", "hearted"))
	assert.True(t, saved("yt", "listed"))
	assert.False(t, saved("yt", "other"))
	assert.False(t, saved("jf", "listed"))
}
