package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

func TestJourneyFromAFirstStartToTheFirstSong(t *testing.T) {
	j := newJourney(t)
	assert.Contains(t, j.cmd("status"), "stopped, queue empty")
	assert.Contains(t, j.cmd("queue"), "queue empty")

	folder := filepath.Join(j.home, "new")
	files := writeMusic(t, folder, album("Ada", "Dawn", 2)...)
	j.cmd("play", folder)
	j.playing("Dawn 1")
	assert.Contains(t, j.cmd("status"), "playing: Ada - Dawn 1 (Dawn)")
	var st player.Status
	require.NoError(t, json.Unmarshal([]byte(j.cmd("status", "--json")), &st))
	assert.Equal(t, 2, st.Length)

	j.addFolder("Home", album("Bea", "Night", 1)...)
	libs := request[[]libraryInfo](j, "libraries.list", nil)
	require.NotEmpty(t, libs)

	j.cmd("play", files[1])
	j.playing("Dawn 2")
	j.cmd("pause")
	assert.Contains(t, j.cmd("status"), "paused: Ada - Dawn 2")
	assert.Equal(t, "Dawn 2\n", j.cmd("status", "--format", "%title%"))
}

func TestJourneyThroughTheQueueRepeatSleepAndStopAfter(t *testing.T) {
	j := newJourney(t)
	folder := filepath.Join(j.home, "music")
	songs := album("Ada", "Dawn", 3)
	writeMusic(t, folder, songs...)
	j.cmd("repeat", "all")
	j.cmd("play", folder)
	j.playing("Dawn 1")
	// At its end the next song follows by itself.
	j.cmd("seek", "0:29")
	j.playing("Dawn 2")

	j.cmd("next")
	j.playing("Dawn 3")
	j.cmd("next")
	j.playing("Dawn 1")
	j.cmd("previous")
	j.playing("Dawn 1")
	j.cmd("next")
	j.playing("Dawn 2")
	j.cmd("previous")
	j.playing("Dawn 1")
	j.cmd("next")
	j.cmd("next")
	j.playing("Dawn 3")

	j.do("queue.move", params{"from": 2, "to": 0})
	j.do("queue.remove", params{"index": 2})
	queue := j.cmd("queue")
	assert.Contains(t, queue, "repeat all")
	assert.Contains(t, queue, ">   1  Ada - Dawn 3")
	assert.Contains(t, queue, "    2  Ada - Dawn 1")
	assert.NotContains(t, queue, "Dawn 2")

	assert.Contains(t, j.cmd("sleep", "30"), "sleep at ")
	assert.NotContains(t, j.cmd("sleep", "off"), "sleep")
	assert.Contains(t, j.cmd("sleep", "after", "1"), "sleep after a queue entry")
	assert.Contains(t, j.cmd("sleep", "end"), "sleep at end of track")
	j.cmd("seek", "0:29")
	j.until("the stop at the end of the track", func() bool { return j.status().State != player.StatePlaying })
	assert.NotEqual(t, player.StatePlaying, j.status().State)

	assert.Contains(t, j.cmd("volume", "40"), "volume 40")
	assert.Contains(t, j.cmd("volume", "-10"), "volume 30")
	assert.Contains(t, j.cmd("mute"), "muted")
	j.cmd("toggle")
	j.cmd("stop")
	assert.Equal(t, player.StateStopped, j.status().State)
}

func TestJourneyWithASubsonicServerThatGoesAwayAndComesBack(t *testing.T) {
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 3)...)
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "subsonic", "name": "Server", "url": music.URL, "username": "me", "password": "hunter2"})
	j.until("the first sync", func() bool { return j.library(lib.ID).Synced })
	found := request[struct{ Tracks []struct{ Title, ID string } }](j, "browse.search", params{"library": lib.ID, "query": "Tides 2"})
	require.NotEmpty(t, found.Tracks)

	j.cmd("shuffle", "library", "Server")
	j.until("a server track plays", func() bool { return j.status().State == player.StatePlaying })
	j.until("the server is asked for the sound", func() bool { return music.asked("/rest/stream") > 0 })

	music.setDown(true)
	_, err := j.run("ipc", "libraries.ping", "library="+lib.ID)
	require.Error(t, err)
	j.until("the library shows as unavailable", func() bool {
		// A scan that can't reach the server marks the library, unless one still runs.
		_ = call(false, "libraries.scan", params{"library": lib.ID}, nil)
		return j.library(lib.ID).Error != ""
	})
	// The app's copy of the catalog stays browsable.
	assert.Len(t, j.tracks(lib.ID), 3)

	music.setDown(false)
	j.do("libraries.retry", params{"library": lib.ID})
	j.until("the library is back", func() bool { return j.library(lib.ID).Error == "" })
	j.cmd("play", "--json")
	j.until("playback again", func() bool { return j.status().State == player.StatePlaying })
}
