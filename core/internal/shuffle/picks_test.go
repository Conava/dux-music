package shuffle

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
)

type listFeed []source.Track

func (f *listFeed) Next(_ context.Context, n int) ([]source.Track, error) {
	n = min(n, len(*f))
	out := append([]source.Track{}, (*f)[:n]...)
	*f = (*f)[n:]
	return out, nil
}

func TestAlbumFeedPlaysEachAlbumWholeOnce(t *testing.T) {
	albums := map[string][]source.Track{
		"x": {{ID: "x1", AlbumID: "x"}, {ID: "x2", AlbumID: "x"}, {ID: "x3", AlbumID: "x"}},
		"y": {{ID: "y1", AlbumID: "y"}},
	}
	feed := listFeed{{ID: "x2", AlbumID: "x"}, {ID: "x3", AlbumID: "x"}, {ID: "s"}, {ID: "y1", AlbumID: "y"}, {ID: "x1", AlbumID: "x"}}
	f := Picks{Albums: true}.Apply(&feed, func(_ context.Context, t source.Track) ([]source.Track, error) {
		return albums[t.AlbumID], nil
	})
	got, err := f.Next(context.Background(), 100)
	require.NoError(t, err)
	assert.Equal(t, []string{"x1", "x2", "x3", "s", "y1"}, ids(got), "each album once, whole, in its own order")
}

func ids(ts []source.Track) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}
