package innertube

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func fixture(t *testing.T, name string) Node {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	n, err := ParseNode(data)
	require.NoError(t, err)
	return n
}

func TestTracksAreReadFromRows(t *testing.T) {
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
	t.Run("a queue row", func(t *testing.T) {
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
	})
	t.Run("a queue row with only its short byline, in each of its forms", func(t *testing.T) {
		row := node(t, wrapper(`{"playlistPanelVideoRenderer":{"videoId":"video000000","shortBylineText":{"runs":[{"text":"Plain A & Plain B"}]}}}`, panelRow("song0000000", "")))
		lt, ok := TrackFromPlaylistPanel(row)
		require.True(t, ok)
		assert.Equal(t, []source.ArtistRef{{Name: "Plain A"}, {Name: "Plain B"}}, lt.Track.Artists)
		assert.Equal(t, []string{"video000000", "video000000", "song0000000"}[1:], PanelIDs(row))
	})
	t.Run("a search's top result", func(t *testing.T) {
		lt, ok := TrackFromCard(node(t, `{"title":{"runs":[{"text":"Top","navigationEndpoint":{"watchEndpoint":{"videoId":"vid00000009","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"MUSIC_VIDEO_TYPE_UGC"}}}}}]},"subtitle":{"runs":[{"text":"Song"},{"text":" • "},{"text":"Plain A"},{"text":" • "},{"text":"3:00"}]}}`))
		require.True(t, ok)
		assert.Equal(t, []any{"vid00000009", "Top", "Plain A", true, 180.0}, []any{lt.Track.ID, lt.Track.Title, lt.Track.Artist, lt.Track.Video, lt.Track.Duration})
		_, ok = TrackFromCard(node(t, `{"title":{"runs":[{"text":"An artist"}]}}`))
		assert.False(t, ok)
	})
}

func TestItemsAreReadFromCardsAndRows(t *testing.T) {
	t.Run("a search row that is no track", func(t *testing.T) {
		row := func(page, sub string) Item {
			it, ok := ItemFromListRow(node(t, `{"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Name"}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[`+sub+`]}}}],`+
				`"navigationEndpoint":{"browseEndpoint":{"browseId":"VLPL1","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"`+page+`"}}}}}`))
			require.True(t, ok, page)
			return it
		}
		list := row("MUSIC_PAGE_TYPE_PLAYLIST", `{"text":"Playlist"},{"text":" • "},{"text":"Curator"},{"text":" • "},{"text":"12 songs"}`)
		assert.Equal(t, []any{ItemPlaylist, "PL1", "Curator", 12}, []any{list.Kind, list.Playlist.ID, list.Playlist.Owner, list.Playlist.TrackCount})
		assert.Equal(t, ItemSingle, row("MUSIC_PAGE_TYPE_ALBUM", `{"text":"EP"}`).Kind)
		assert.Equal(t, "VLPL1", row("MUSIC_PAGE_TYPE_ARTIST", `{"text":"Artist"}`).Artist.ID)
	})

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

func TestSmallReaders(t *testing.T) {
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

	// Google's picture hosts hold the options after the last "=", whatever they are.
	for in, want := range map[string]string{
		"https://lh3.googleusercontent.com/abc=w1024-h426-l90-rj-dcIUWWraEI": "https://lh3.googleusercontent.com/abc",
		"https://yt3.ggpht.com/abc=k-dcIUWWraEI":                             "https://yt3.ggpht.com/abc",
		"https://127.0.0.1:1/cover/a=w1024-h426-l90-rj-dcIUWWraEI":           "https://127.0.0.1:1/cover/a",
		"https://i.ytimg.com/vi/x/a.jpg?sqp=abc":                             "https://i.ytimg.com/vi/x/a.jpg?sqp=abc",
		"https://music.youtube.com/image/mixart?r=abc":                       "https://music.youtube.com/image/mixart?r=abc",
	} {
		assert.Equal(t, want, Unsized(in), in)
	}

	for in, want := range map[string]float64{"3:45": 225, "1:02:03": 3723, "0:05": 5, "2007": 0, "a:b": 0, "": 0, "1:234": 0, "1::2": 0} {
		assert.Equal(t, want, Duration(in), in)
	}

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

func panelRow(id, kind string) string {
	return `{"playlistPanelVideoRenderer":{"videoId":"` + id + `","title":{"runs":[{"text":"T"}]},` +
		`"navigationEndpoint":{"watchEndpoint":{"videoId":"` + id + `","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"` + kind + `"}}}}}}`
}

func wrapper(primary, counterpart string) string {
	return `{"playlistPanelVideoWrapperRenderer":{"primaryRenderer":` + primary + `,"counterpart":[{"counterpartRenderer":` + counterpart + `}]}}`
}

func node(t *testing.T, s string) Node {
	t.Helper()
	n, err := ParseNode([]byte(s))
	require.NoError(t, err)
	return n
}

func TestMusicVideosAreMarkedAndGiveTheirSong(t *testing.T) {
	for kind, video := range map[string]bool{"MUSIC_VIDEO_TYPE_OMV": true, "MUSIC_VIDEO_TYPE_UGC": true, "MUSIC_VIDEO_TYPE_ATV": false, "": false} {
		lt, ok := TrackFromPlaylistPanel(node(t, panelRow("aaaaaaaaaaa", kind)))
		require.True(t, ok)
		assert.Equal(t, video, lt.Track.Video, kind)
	}
	video, song := panelRow("video000000", "MUSIC_VIDEO_TYPE_OMV"), panelRow("song0000000", "MUSIC_VIDEO_TYPE_ATV")
	for name, tt := range map[string]struct{ row, want string }{
		"a video with its song":      {wrapper(video, song), "song0000000"},
		"a song with its video":      {wrapper(song, video), ""},
		"a video with another video": {wrapper(video, panelRow("video000001", "MUSIC_VIDEO_TYPE_UGC")), ""},
		"a counterpart of no kind":   {wrapper(video, panelRow("song0000000", "")), ""},
		"a video alone":              {video, ""},
	} {
		lt, ok := SongCounterpart(node(t, tt.row))
		assert.Equal(t, tt.want != "", ok, name)
		assert.Equal(t, tt.want, lt.Track.ID, name)
	}
}
