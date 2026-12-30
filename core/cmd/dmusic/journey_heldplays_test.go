package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A play the server couldn't take goes out again when the network changes, and
// when the server is back.
func TestJourneyHeldPlaysAreSentLater(t *testing.T) {
	fast(t)
	net := vpnNetwork(t)
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 2)...)
	lib := j.addServer(music, 2)
	j.do("settings.set", params{"autoContinue": "off"})

	const path = "/rest/scrobble"
	refuse := func() {
		music.answer(path, `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":0,"message":"busy"}}}`)
	}
	accept := func() {
		music.mu.Lock()
		defer music.mu.Unlock()
		delete(music.answers, path)
	}
	queued := func(n string) func() bool {
		return func() bool { return strings.Contains(j.cmd("ipc", "scrobble.status"), `"queued": `+n) }
	}
	held := func(title string) {
		refuse()
		j.do("player.play", params{"tracks": j.trackID(lib, title)})
		j.until("the play waits", queued("1"))
		j.cmd("stop")
		accept()
	}

	held("Tides 1")
	sent := music.asked("submission=true")
	net.move(music, "192.168.1.5")
	j.until("sent after the change of network", queued("0"))
	assert.Greater(t, music.asked("submission=true"), sent)

	held("Tides 2")
	sent = music.asked("submission=true")
	changes := j.subscribe("libraries")
	music.setDown(true)
	j.until("the server shows as away", func() bool {
		_ = call(false, "libraries.scan", params{"library": lib}, nil)
		return j.library(lib).Error != ""
	})
	// Back before this was announced, nothing would have changed.
	j.await(changes, "libraries", `"changed"`)
	music.setDown(false)
	j.do("libraries.retry", params{"library": lib})
	j.until("sent once the server is back", queued("0"))
	assert.Greater(t, music.asked("submission=true"), sent)
}
