package library

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func TestSongsNameEveryArtistOfWhatIsThere(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	defer s.Close()
	for _, lib := range []string{"l", "other"} {
		require.NoError(t, s.AddLibrary(ctx, source.Library{ID: lib, Kind: "local", Name: lib, Enabled: true}))
	}
	duet := []source.ArtistRef{{ID: "a", Name: "Ann"}, {ID: "b", Name: "Bo"}}
	b, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	for id, artists := range map[string][]source.ArtistRef{"both": duet, "gone": duet[:1]} {
		tr := IndexedTrack{Path: "/m/" + id}
		tr.Library, tr.ID, tr.Title, tr.AlbumID, tr.Artists = "l", id, id, "al", artists
		tr.Artist, tr.ArtistID, tr.AlbumArtist = "Ann", "a", "Ann"
		require.NoError(t, b.PutTrack(ctx, tr, ""))
	}
	_, err = b.Finish(ctx)
	require.NoError(t, err)
	_, err = s.db.ExecContext(ctx, "UPDATE tracks SET missing = 1 WHERE id = 'gone'")
	require.NoError(t, err)

	got, err := s.Songs(ctx, "l")
	require.NoError(t, err)
	assert.Equal(t, []source.Track{{Library: "l", ID: "both", Title: "both", Artist: "Ann", ArtistID: "a", Artists: duet}}, got)
	none, err := s.Songs(ctx, "other")
	require.NoError(t, err)
	assert.Empty(t, none)
}
