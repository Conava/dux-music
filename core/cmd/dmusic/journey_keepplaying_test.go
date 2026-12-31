package main

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Keep playing fills from the other sources when the one playing is away.
func TestKeepPlayingFallsBackWhenTheServerIsAway(t *testing.T) {
	j := newJourney(t)
	home := j.addFolder("Home", album("Ada", "Dawn", 8)...)
	music := subsonicServer(j, album("Bea", "Dusk", 8)...)
	lib := j.addServer(music, 8)
	j.do("player.play", params{"tracks": j.trackID(lib, "Dusk 1")})
	j.do("settings.set", params{"autoContinue": "random"})
	j.cmd("keep-playing", "off")
	music.setDown(true)

	j.cmd("keep-playing", "on")
	// Next at the end asks for more; several rounds of it.
	for range 12 {
		j.cmd("next")
	}

	queue := request[player.QueueSnapshot](j, "queue.list", nil)
	added := []source.Track{}
	for _, it := range queue.Items[6:] {
		added = append(added, it.Track)
	}
	assert.GreaterOrEqual(t, len(queue.Items), 13)
	assert.True(t, slices.ContainsFunc(added, func(t source.Track) bool { return t.Library == home }))
	assert.Equal(t, "random", request[struct{ Settings struct{ AutoContinue string } }](j, "settings.get", nil).Settings.AutoContinue)
}
