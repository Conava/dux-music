package ytmusic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestARadioPlaysTheLinkedSongInsteadOfAMusicVideo(t *testing.T) {
	row := func(id, kind string) string {
		return `{"playlistPanelVideoRenderer":{"videoId":"` + id + `","title":{"runs":[{"text":"T"}]},` +
			`"shortBylineText":{"runs":[{"text":"A"}]},"lengthText":{"runs":[{"text":"3:00"}]},` +
			`"navigationEndpoint":{"watchEndpoint":{"videoId":"` + id + `","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"` + kind + `"}}}}}}`
	}
	pair := func(video, song string) string {
		return `{"playlistPanelVideoWrapperRenderer":{"primaryRenderer":` + row(video, "MUSIC_VIDEO_TYPE_OMV") +
			`,"counterpart":[{"counterpartRenderer":` + row(song, "MUSIC_VIDEO_TYPE_ATV") + `}]}}`
	}
	page := `{"playlistPanelRenderer":{"contents":[` + pair("seedVideo01", "seedSong001") + `,` + pair("nextVideo01", "nextSong001") + `,` +
		row("nextSong001", "MUSIC_VIDEO_TYPE_ATV") + `,` + row("aloneVideo1", "MUSIC_VIDEO_TYPE_OMV") + `,` + pair("brokeVideo1", "bad") + `]}}`
	d, _, _ := newTestDiscovery(t, map[string]string{"next seedVideo01 RDAMVMseedVideo01": page})
	radio := func() []string {
		got, err := d.Radio(t.Context(), "seedVideo01", 10)
		require.NoError(t, err)
		return discIDs(got, discTrackID)
	}

	assert.Equal(t, []string{"seedVideo01", "nextSong001", "aloneVideo1", "brokeVideo1"}, radio(),
		"the seed stays what was played, and a row without a usable song stays itself")
	d.SetPreferSongs(false)
	assert.Equal(t, []string{"seedVideo01", "nextVideo01", "aloneVideo1", "brokeVideo1"}, radio())
}

func TestASongIsInARadioOnce(t *testing.T) {
	full := func(id, kind, extra string) string {
		return `{"playlistPanelVideoRenderer":{"videoId":"` + id + `","title":{"runs":[{"text":"T"}]},` + extra +
			`"navigationEndpoint":{"watchEndpoint":{"videoId":"` + id + `","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"` + kind + `"}}}}}}`
	}
	const meta = `"shortBylineText":{"runs":[{"text":"A"}]},"lengthText":{"runs":[{"text":"3:00"}]},`
	video := func(id string) string { return full(id, "MUSIC_VIDEO_TYPE_OMV", meta) }
	song := func(id string) string { return full(id, "MUSIC_VIDEO_TYPE_ATV", meta) }
	pair := func(primary, other string) string {
		return `{"playlistPanelVideoWrapperRenderer":{"primaryRenderer":` + primary + `,"counterpart":[{"counterpartRenderer":` + other + `}]}}`
	}
	page := `{"playlistPanelRenderer":{"contents":[` + pair(video("seedVideo01"), song("seedSong001")) + `,` + song("seedSong001") + `,` +
		pair(video("nextVideo01"), song("nextSong001")) + `,` + video("nextVideo01") + `,` +
		song("lastSong001") + `,` + pair(video("lastVideo01"), song("lastSong001")) + `,` +
		pair(video("bareVideo01"), full("bareSong001", "MUSIC_VIDEO_TYPE_ATV", "")) + `]}}`
	d, _, _ := newTestDiscovery(t, map[string]string{"next seedVideo01 RDAMVMseedVideo01": page})
	radio := func() []string {
		got, err := d.Radio(t.Context(), "seedVideo01", 20)
		require.NoError(t, err)
		return discIDs(got, discTrackID)
	}

	assert.Equal(t, []string{"seedVideo01", "nextSong001", "lastSong001", "bareVideo01"}, radio(),
		"neither form of a song comes twice, and a linked song without details replaces nothing")
	d.SetPreferSongs(false)
	assert.Equal(t, []string{"seedVideo01", "nextVideo01", "lastSong001", "bareVideo01"}, radio())
}
