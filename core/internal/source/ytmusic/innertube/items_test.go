package innertube

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
)

func fixture(t *testing.T, name string) Node {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	n, err := ParseNode(data)
	require.NoError(t, err)
	return n
}

func TestTrackFromListItem(t *testing.T) {
	t.Run("song row with linked artists and album", func(t *testing.T) {
		lt, ok := TrackFromListItem(fixture(t, "song_row.json").Get("musicResponsiveListItemRenderer"))
		require.True(t, ok)
		assert.Equal(t, source.Track{
			ID: "vid00000001", Title: "Test Song", Artist: "Artist One, Artist Two", ArtistID: "UCone",
			Artists: []source.ArtistRef{{ID: "UCone", Name: "Artist One"}, {ID: "UCtwo", Name: "Artist Two"}},
			Album:   "Test Album", AlbumID: "MPREb_album1", Duration: 225,
			CoverID: "https://lh3.googleusercontent.com/cover",
		}, lt.Track)
		assert.Equal(t, "SET1", lt.SetVideoID)
		assert.Equal(t, "LIKE", lt.LikeStatus)
		assert.True(t, lt.Explicit)
		assert.False(t, lt.Greyed)
	})
	t.Run("video row with plain artist, views and greyed out", func(t *testing.T) {
		lt, ok := TrackFromListItem(fixture(t, "search_song_row.json").Get("musicResponsiveListItemRenderer"))
		require.True(t, ok)
		assert.Equal(t, "vid00000002", lt.Track.ID)
		assert.Equal(t, []source.ArtistRef{{Name: "Plain Artist"}}, lt.Track.Artists)
		assert.Equal(t, float64(3723), lt.Track.Duration)
		assert.Empty(t, lt.Track.Album)
		assert.True(t, lt.Greyed)
		assert.Empty(t, lt.LikeStatus)
	})
}

func TestTrackFromPlaylistPanel(t *testing.T) {
	lt, ok := TrackFromPlaylistPanel(fixture(t, "panel_item.json"))
	require.True(t, ok)
	assert.Equal(t, "vid00000004", lt.Track.ID)
	assert.Equal(t, "Radio Song", lt.Track.Title)
	assert.Equal(t, "Artist One", lt.Track.Artist)
	assert.Equal(t, "MPREb_album1", lt.Track.AlbumID)
	assert.Equal(t, 2019, lt.Track.Year)
	assert.Equal(t, float64(241), lt.Track.Duration)
	// A video thumbnail has no size suffix and stays as it is.
	assert.Equal(t, "https://i.ytimg.com/vi/vid00000004/sddefault.jpg?sqp=x", lt.Track.CoverID)
}

func TestItemFromTwoRow(t *testing.T) {
	tests := []struct {
		file  string
		check func(t *testing.T, it Item)
	}{
		{"album_card.json", func(t *testing.T, it Item) {
			assert.Equal(t, ItemAlbum, it.Kind)
			assert.Equal(t, "Album", it.Type)
			assert.Equal(t, source.Album{
				ID: "MPREb_album1", Name: "Test Album", Artist: "Artist One", ArtistID: "UCone", Year: 2021,
				Artists: []source.ArtistRef{{ID: "UCone", Name: "Artist One"}}, CoverID: "https://lh3.googleusercontent.com/alb", ReleaseType: source.ReleaseAlbum,
			}, it.Album)
		}},
		{"single_card.json", func(t *testing.T, it Item) {
			assert.Equal(t, ItemSingle, it.Kind)
			assert.Equal(t, "Plain Artist", it.Album.Artist)
			assert.Equal(t, 2020, it.Album.Year)
			assert.Equal(t, source.ReleaseSingle, it.Album.ReleaseType)
		}},
		{"playlist_card.json", func(t *testing.T, it Item) {
			assert.Equal(t, ItemPlaylist, it.Kind)
			assert.Equal(t, "PLtest1", it.Playlist.ID)
			assert.Equal(t, 50, it.Playlist.TrackCount)
			assert.Equal(t, "Some Curator", it.Playlist.Owner)
		}},
		{"artist_card.json", func(t *testing.T, it Item) {
			assert.Equal(t, ItemArtist, it.Kind)
			assert.Equal(t, source.Artist{ID: "UCone", Name: "Artist One"}, it.Artist)
		}},
		{"song_card.json", func(t *testing.T, it Item) {
			assert.Equal(t, ItemTrack, it.Kind)
			assert.Equal(t, "vid00000003", it.Track.Track.ID)
			assert.Equal(t, []source.ArtistRef{{Name: "Plain A"}, {Name: "Plain B"}, {Name: "Plain C"}}, it.Track.Track.Artists)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			it, ok := ItemFromTwoRow(fixture(t, tt.file).Get("musicTwoRowItemRenderer"))
			require.True(t, ok)
			tt.check(t, it)
		})
	}
}

func TestParsersSurviveBrokenData(t *testing.T) {
	for _, row := range fixture(t, "broken_rows.json").Arr() {
		for _, r := range []Node{row, row.Get("musicResponsiveListItemRenderer"), row.Get("musicTwoRowItemRenderer")} {
			assert.NotPanics(t, func() {
				_, _ = TrackFromListItem(r)
				_, _ = TrackFromPlaylistPanel(r)
				_, _ = ItemFromTwoRow(r)
				_, _ = ItemFromListRow(r)
			})
		}
		_, ok := TrackFromPlaylistPanel(row)
		assert.False(t, ok)
	}
}

func TestThumbnailAndDuration(t *testing.T) {
	th := func(urls ...string) Node {
		arr := make([]any, len(urls))
		for i, u := range urls {
			arr[i] = map[string]any{"url": u, "width": float64(i + 1)}
		}
		return Node{map[string]any{"thumbnails": arr}}
	}
	assert.Equal(t, "https://x/a", Thumbnail(th("https://x/a=s88-c-k-c0x00ffffff-no-rj", "https://x/a=w544-h544-l90-rj")))
	assert.Equal(t, "https://x/a=foo", Thumbnail(th("https://x/a=foo")))
	assert.Empty(t, Thumbnail(th("javascript:alert(1)", "http://insecure/x")))
	assert.Empty(t, Thumbnail(Node{}))

	for in, want := range map[string]float64{"3:45": 225, "1:02:03": 3723, "0:05": 5, "2007": 0, "a:b": 0, "": 0, "1:234": 0, "1::2": 0} {
		assert.Equal(t, want, Duration(in), in)
	}
}

func TestArtistRuns(t *testing.T) {
	runs := func(texts ...string) Node {
		var rs []any
		for _, s := range texts {
			rs = append(rs, map[string]any{"text": s})
		}
		return Node{map[string]any{"runs": rs}}
	}
	names := func(n Node) []string {
		var out []string
		for _, a := range ArtistRuns(n) {
			out = append(out, a.Name)
		}
		return out
	}
	assert.Equal(t, []string{"A", "B", "C"}, names(runs("Song", " • ", "A, B & C", " • ", "3:45")))
	assert.Equal(t, []string{"A"}, names(runs("Album", " • ", "A", " • ", "2020")))
	assert.Equal(t, []string{"A"}, names(runs("A", " • ", "12 songs")))
	assert.Empty(t, names(runs("2020")))
}
