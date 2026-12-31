package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// drivenCast is a cast-helper whose states the test makes. Its TV "gone" is
// listed but doesn't answer; a stop ends the session.
type drivenCast struct {
	j    *journey
	log  string
	feed *os.File
}

func newDrivenCast(t *testing.T) *drivenCast {
	dir := t.TempDir()
	log, fifo := filepath.Join(dir, "log"), filepath.Join(dir, "feed")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	script := fmt.Sprintf(`#!/bin/sh
state() {
	echo '{"event":"state","devices":[{"id":"tv","name":"TV","protocol":"chromecast"},{"id":"slow","name":"Slow","protocol":"dlna"},{"id":"gone","name":"Gone","protocol":"dlna"}],"session":'"${1:-null}"'}'
}
state
exec 3<>%[2]s
cat <&3 &
feed=$!
trap 'kill $feed' EXIT
while read -r line; do
	echo "$line" >> %[1]s
	case "$line" in
	*'"cmd":"check"'*) echo '{"event":"check","protocol":9,"version":"1"}' ;;
	*'"cmd":"discover"'*) state ;;
	*'"cmd":"queue"'*'"device":"gone"'* | *'"device":"gone"'*'"cmd":"queue"'*)
		state '{"device":"gone","name":"Gone","phase":"starting","owner":{"id":"dplayer"}}'
		echo '{"event":"error","code":"deviceLost","detail":"no answer"}'
		state ;;
	*'"cmd":"stop"'*) state ;;
	esac
done
`, log, fifo)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cast-helper"), []byte(script), 0o700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	// Open both ways, so that a write never waits for the helper.
	feed, err := os.OpenFile(fifo, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = feed.Close() })
	return &drivenCast{log: log, feed: feed}
}

// start plays the first of two 30 s songs here, 10 s in.
func (d *drivenCast) start(t *testing.T) *journey {
	j := newJourney(t)
	d.j = j
	j.addFolder("Home", album("Ada", "Dawn", 2)...)
	j.cmd("play", filepath.Join(j.home, "music", "Home", "Ada", "Dawn"))
	j.playing("Dawn 1")
	j.cmd("seek", "0:10")
	j.subscribe("castDevices")
	j.until("the devices are found", func() bool { return len(request[[]any](j, "cast.devices", nil)) == 3 })
	return j
}

func (d *drivenCast) sent(cmd string) []map[string]any {
	data, _ := os.ReadFile(d.log)
	var out []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		var c map[string]any
		if json.Unmarshal([]byte(line), &c) == nil && c["cmd"] == cmd {
			out = append(out, c)
		}
	}
	return out
}

// pick picks a cast device, or "default" for this computer.
func (d *drivenCast) pick(device string) {
	d.j.Helper()
	id := device
	if device != "default" {
		id = "cast:" + device
	}
	d.j.do("devices.select", params{"outputs": []string{id}})
}

// cast picks device and waits until the queue is on its way there.
func (d *drivenCast) cast(device string) {
	d.j.Helper()
	n := len(d.sent("queue"))
	d.pick(device)
	d.j.until("the queue is sent", func() bool { return len(d.sent("queue")) > n })
}

// emit reports a session on device: connecting while playerState is "".
func (d *drivenCast) emit(device, playerState string, index int, position float64) {
	d.j.Helper()
	phase := "casting"
	if playerState == "" {
		phase = "starting"
	}
	_, err := fmt.Fprintf(d.feed, `{"event":"state","devices":[{"id":"tv","name":"TV"},{"id":"slow","name":"Slow"},{"id":"gone","name":"Gone"}],"session":{"device":%q,"name":"x","phase":%q,"playerState":%q,"index":%d,"position":%g,"duration":30,"volume":0.9,"canVolume":true,"owner":{"id":"dplayer"}}}`+"\n",
		device, phase, playerState, index, position)
	require.NoError(d.j, err)
}

// reported emits a state and waits until the player has followed it.
func (d *drivenCast) reported(device, playerState string, index int, position float64) {
	d.j.Helper()
	d.emit(device, playerState, index, position)
	d.j.until("the state is followed", func() bool {
		st := d.j.castStatus()
		return st.Session != nil && st.Session.Device == device && st.Session.Position == position
	})
}

func (j *journey) stays(state player.State, title string, position float64) {
	j.Helper()
	var st player.Status
	j.until("playback is "+string(state), func() bool {
		st = j.status()
		return !st.Casting && !st.Loading && st.State == state
	})
	assert.Equal(j, title, st.Track.Title)
	assert.InDelta(j, position, st.Position, 3)
}

// Nobody listening to a speaker expects this computer to start.
func TestAGoneDeviceAfterOneThatPlayedLeavesTheSongPaused(t *testing.T) {
	for _, tvState := range []string{"PLAYING", "PAUSED"} {
		t.Run(tvState, func(t *testing.T) {
			d := newDrivenCast(t)
			j := d.start(t)
			d.cast("tv")
			d.emit("tv", tvState, 0, 12)
			j.until("the TV has the song", func() bool { return j.status().Casting && j.status().Position == 12 })

			d.pick("gone")

			j.stays(player.StatePaused, "Dawn 1", 12)
			assert.Equal(t, "deviceLost", j.castStatus().Error.Code)
		})
	}
}

func TestPickingThisComputerWhileADeviceConnects(t *testing.T) {
	for name, tc := range map[string]struct {
		before string
		// reported: the device connecting has a session already.
		reported bool
		want     player.State
	}{
		"paused here":                  {"pause", true, player.StatePaused},
		"playing here, nothing sent":   {"", false, player.StatePlaying},
		"playing here":                 {"", true, player.StatePlaying},
		"paused on the TV":             {"tv paused", true, player.StatePaused},
		"playing on the TV":            {"tv", true, player.StatePlaying},
		"paused here, nothing sent":    {"pause", false, player.StatePaused},
		"paused while it connects too": {"then pause", true, player.StatePaused},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrivenCast(t)
			j := d.start(t)
			switch tc.before {
			case "pause":
				j.cmd("pause")
			case "tv", "tv paused":
				d.cast("tv")
				state := "PLAYING"
				if tc.before == "tv paused" {
					state = "PAUSED"
				}
				d.emit("tv", state, 0, 10)
				j.until("the TV has the song", func() bool { return j.castStatus().Session != nil })
			}
			stops := len(d.sent("stop"))
			d.pick("slow")
			if tc.before == "tv" || tc.before == "tv paused" {
				j.until("the TV is left", func() bool { return len(d.sent("stop")) > stops && len(d.sent("queue")) == 2 })
			}
			if tc.reported {
				j.until("the queue is sent", func() bool { return len(d.sent("queue")) > 0 })
				d.reported("slow", "", 0, 0)
			}
			if tc.before == "then pause" {
				j.cmd("pause")
			}

			d.pick("default")

			j.stays(tc.want, "Dawn 1", 10)
		})
	}
}

func TestBeforeTheDevicePlays(t *testing.T) {
	connecting := func(t *testing.T, args ...string) (*drivenCast, *journey) {
		d := newDrivenCast(t)
		j := d.start(t)
		if len(args) > 0 {
			j.cmd(args...)
		}
		d.cast("slow")
		d.reported("slow", "", 0, 0)
		return d, j
	}
	seeks := func(d *drivenCast) (out []any) {
		for _, c := range d.sent("seek") {
			out = append(out, c["position"])
		}
		return out
	}
	track := func(j *journey) string { return j.status().Track.Title }

	t.Run("a seek waits for it", func(t *testing.T) {
		d, j := connecting(t)
		j.cmd("seek", "0:20")
		d.emit("slow", "PLAYING", 0, 0)
		j.until("it is sent", func() bool { return len(seeks(d)) > 0 })
		assert.Equal(t, []any{20.0}, seeks(d))
		assert.InDelta(t, 20, j.status().Position, 1)
	})

	t.Run("its move to the next song starts that one at the start", func(t *testing.T) {
		d, j := connecting(t)
		d.emit("slow", "PLAYING", 1, 0)
		j.until("the next song", func() bool { return track(j) == "Dawn 2" })
		d.reported("slow", "PLAYING", 1, 1)
		assert.Empty(t, seeks(d))
	})

	t.Run("the position stays until the seek has landed", func(t *testing.T) {
		d, j := connecting(t)
		d.emit("slow", "PLAYING", 0, 0)
		j.until("the seek is sent", func() bool { return len(seeks(d)) == 1 })
		d.reported("slow", "PLAYING", 0, 0.5)
		assert.InDelta(t, 10, j.status().Position, 0.01)
		d.reported("slow", "PLAYING", 0, 10.5)
		j.until("it follows again", func() bool { return j.status().Position == 10.5 })
	})

	t.Run("a seek that never lands is given up", func(t *testing.T) {
		d, j := connecting(t)
		d.emit("slow", "PLAYING", 0, 0)
		j.until("the seek is sent", func() bool { return len(seeks(d)) == 1 })
		j.until("the device's position counts", func() bool {
			d.emit("slow", "PLAYING", 0, 2)
			return j.status().Position == 2
		})
	})

	t.Run("a skip doesn't jump back", func(t *testing.T) {
		// With repeat all the receiver keeps its queue, so the index says which song.
		d, j := connecting(t, "repeat", "all")
		j.cmd("next")
		j.until("the jump is sent", func() bool { return len(d.sent("jump")) == 1 })
		d.reported("slow", "", 0, 0.25)
		assert.Equal(t, "Dawn 2", track(j))
		d.reported("slow", "PLAYING", 0, 0.5)
		assert.Equal(t, "Dawn 2", track(j))
		d.reported("slow", "PLAYING", 1, 1)
		assert.Equal(t, "Dawn 2", track(j))
		d.emit("slow", "PLAYING", 0, 3)
		j.until("from then on it is followed", func() bool { return track(j) == "Dawn 1" })
	})

	t.Run("a device that never takes the jump is followed", func(t *testing.T) {
		d, j := connecting(t, "repeat", "all")
		j.cmd("next")
		j.until("it is followed again", func() bool {
			d.emit("slow", "PLAYING", 0, 3)
			return track(j) == "Dawn 1"
		})
	})
}
