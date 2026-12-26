package ytmusic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestARadioPlaysTheLinkedSongInsteadOfAMusicVideo(t *testing.T) {
	row := func(id, kind string) string {
		return `{"playlistPanelVideoRenderer":{"videoId":"` + id + `","title":{"runs":[{"text":"T"}]},` +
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
	assert.Equal(t, []string{"seedVideo01", "nextVideo01", "nextSong001", "aloneVideo1", "brokeVideo1"}, radio())
}
