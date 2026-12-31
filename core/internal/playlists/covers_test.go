package playlists

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A rescan can give an indexed song a picture of its own after it was added to a playlist.
func TestAPlaylistMosaicShowsTheCoversItsSongsHaveNow(t *testing.T) {
	ctx := context.Background()
	svc, _ := linkRig(t, source.Library{ID: "disk", Name: "Disk", Enabled: true})
	index := func(picture, file string) {
		b, err := svc.Libraries.Store().Begin(ctx, "disk", 1)
		require.NoError(t, err)
		require.NoError(t, b.PutTrack(ctx, library.IndexedTrack{
			Track: source.Track{Library: "disk", ID: "1", Title: "One", AlbumID: "al", CoverID: picture},
			Path:  "/m/1.flac", PictureFile: file,
		}, "/m/cover.jpg"))
		require.NoError(t, b.Commit())
	}
	index("", "")
	p, err := svc.Store.Create(ctx, "Mine", []source.Track{{Library: "disk", ID: "1", CoverID: "al"}})
	require.NoError(t, err)

	index(source.PictureID+"1", "/c/"+source.PictureID+"1.jpg")

	want := []CoverRef{{Library: "disk", CoverID: source.PictureID + "1"}}
	list, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, want, list[0].Mosaic)
	got, err := svc.Get(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got.Mosaic)
}
