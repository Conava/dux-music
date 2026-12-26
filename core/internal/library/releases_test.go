package library

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// A server's disc titles come with its albums; its tracks come without them.
func TestServerDiscTitles(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	defer s.Close()
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "subsonic", Name: "L", Enabled: true}))
	track := source.Track{ID: "t", Title: "T", AlbumID: "al", Album: "A", DiscNo: 2}
	walk := func(titles map[int]string) {
		b := s.BeginCatalog("l", 1, 0)
		require.NoError(t, b.PutServerAlbum(ctx, source.Album{ID: "al", Name: "A", ReleaseType: "ep", OriginalYear: 1977, DiscTitles: titles}, false))
		require.NoError(t, b.PutServerTrack(ctx, track, false))
		_, err := b.Finish(ctx)
		require.NoError(t, err)
	}
	title := func() string {
		a, err := s.Album(ctx, "l", "al")
		require.NoError(t, err)
		assert.Equal(t, "ep", a.ReleaseType)
		assert.Equal(t, 1977, a.OriginalYear)
		require.Len(t, a.Tracks, 1)
		return a.Tracks[0].DiscTitle
	}
	walk(map[int]string{2: "Outtakes"})
	assert.Equal(t, "Outtakes", title())
	require.NoError(t, s.AddServerTrack(ctx, "l", track))
	assert.Equal(t, "Outtakes", title(), "a track stored alone keeps it")
	walk(map[int]string{})
	assert.Empty(t, title(), "the server dropped it")
}
