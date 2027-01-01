package main

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Keep playing fills from the other sources when the one playing is away.
func TestKeepPlayingFallsBackWhenTheServerIsAway(t *testing.T) {
	j := newJourney(t)
	home := j.addFolder("Home", album("Ada", "Dawn", 8)...)
	music := subsonicServer(j, album("Bea", "Dusk", 8)...)
	lib := j.addServer(music, 8)
	j.do("player.play", params{"tracks": j.trackID(lib, "Dusk 1")})
	j.do("settings.set", params{"autoContinue": "random"})
	queued := func() []player.Item { return request[player.QueueSnapshot](j, "queue.list", nil).Items }
	j.until("the queue is filled while the server is there", func() bool { return len(queued()) > 1 })
	before := len(queued())
	j.cmd("keep-playing", "off")
	music.setDown(true)

	j.cmd("keep-playing", "on")
	// Next at the end asks for more. It stays on the track while an unreachable
	// one is checked, so it is pressed until several rounds have arrived.
	var added []source.Track
	ok := testenv.Poll(func() bool {
		j.cmd("next")
		added = added[:0]
		for _, it := range queued()[before:] {
			added = append(added, it.Track)
		}
		return before+len(added) >= 13 && slices.ContainsFunc(added, func(t source.Track) bool { return t.Library == home })
	})
	require.True(j, ok, "the queue never filled from the other source: %s", asJSON(titles(added)))
	assert.Equal(t, "random", request[struct{ Settings struct{ AutoContinue string } }](j, "settings.get", nil).Settings.AutoContinue)
}
