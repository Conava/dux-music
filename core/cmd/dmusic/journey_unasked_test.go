package main

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// A new installation used from the command line sends nothing for lyrics or
// artist pictures until the question about online services is answered.
func TestJourneyNothingGoesOutBeforeTheQuestionIsAnswered(t *testing.T) {
	empty := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	web.serve(t, "musicbrainz.org", empty)
	j := newJourney(t)
	lib := j.addFolder("Home", album("Ada", "Dawn", 1)...)
	track := j.tracks(lib)[0]
	events := j.subscribe("lyrics")
	j.do("player.play", params{"library": lib})
	j.until("the song plays", func() bool { return j.status().State == player.StatePlaying })
	j.await(events, "lyrics", `"ready"`)
	artist := params{"library": lib, "id": track.ArtistID, "name": track.Artist}
	var picture struct{ Path string }
	require.NoError(t, call(false, "browse.artistImage", artist, &picture))
	assert.Empty(t, picture.Path, "no picture without asking")
	assert.Zero(t, web.asked("musicbrainz.org", ""))

	j.do("services.confirm", nil)
	// The fake internet has no lyrics provider, so asking them fails.
	j.await(events, "lyrics", `"error"`)
	_ = call(false, "browse.artistImage", artist, nil)
	assert.NotZero(t, web.asked("musicbrainz.org", ""))
}
