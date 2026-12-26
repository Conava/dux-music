package innertube

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestMusicVideosAreMarked(t *testing.T) {
	for kind, video := range map[string]bool{"MUSIC_VIDEO_TYPE_OMV": true, "MUSIC_VIDEO_TYPE_UGC": true, "MUSIC_VIDEO_TYPE_ATV": false, "": false} {
		lt, ok := TrackFromPlaylistPanel(node(t, panelRow("aaaaaaaaaaa", kind)))
		require.True(t, ok)
		assert.Equal(t, video, lt.Track.Video, kind)
	}
}

func TestTheSongCounterpartIsOnlyWhatTheServiceLinks(t *testing.T) {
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
