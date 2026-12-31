package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/cast"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// flakyCastHelper has a TV that plays at 12 s and one that is listed but gone.
// A pause sent to the TV ends the helper. It returns the commands so far.
func flakyCastHelper(t *testing.T) (commands func() string) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := fmt.Sprintf(`#!/bin/sh
state() {
	echo '{"event":"state","devices":[{"id":"tv","name":"TV","protocol":"chromecast"},{"id":"gone","name":"Gone","protocol":"dlna"}],"session":'"${1:-null}"'}'
}
state
while read -r line; do
	echo "$line" >> %[1]s
	case "$line" in
	*'"cmd":"check"'*) echo '{"event":"check","protocol":9,"version":"1"}' ;;
	*'"cmd":"discover"'*) state ;;
	*'"cmd":"queue"'*'"device":"gone"'* | *'"device":"gone"'*'"cmd":"queue"'*)
		state '{"device":"gone","name":"Gone","phase":"starting","position":0,"owner":{"id":"dplayer"}}'
		echo '{"event":"error","code":"deviceLost","detail":"no answer"}'
		state ;;
	*'"cmd":"queue"'*) state '{"device":"tv","name":"TV","phase":"casting","playerState":"PLAYING","duration":30,"position":12,"volume":0.9,"canVolume":true,"owner":{"id":"dplayer"},"queue":[{"status":"ready"}]}' ;;
	*'"cmd":"pause"'*) exit 1 ;;
	*'"cmd":"stop"'*) state ;;
	esac
done
`, log)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cast-helper"), []byte(script), 0o700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() string {
		data, _ := os.ReadFile(log)
		return string(data)
	}
}

func castingJourney(t *testing.T) *journey {
	j := newJourney(t)
	j.addFolder("Home", album("Ada", "Dawn", 2)...)
	j.cmd("play", filepath.Join(j.home, "music", "Home", "Ada", "Dawn", "01 Dawn 1.wav"))
	j.playing("Dawn 1")
	j.subscribe("castDevices")
	j.until("the devices are found", func() bool { return len(request[[]any](j, "cast.devices", nil)) == 2 })
	return j
}

func (j *journey) castStatus() cast.Status { return request[cast.Status](j, "cast.status", nil) }

// pickGone picks the device that doesn't answer and waits until the cast is off.
func (j *journey) pickGone() {
	j.Helper()
	j.do("devices.select", params{"outputs": []string{"cast:gone"}})
	j.until("the cast is given up", func() bool {
		st := j.castStatus()
		return !st.Casting && st.Error != nil && st.Error.Code == "deviceLost" && !j.status().Casting
	})
}

func TestPickingADeviceThatIsGoneChangesNothingHere(t *testing.T) {
	for name, tc := range map[string]struct {
		before func(j *journey)
		want   player.State
	}{
		"playing": {func(*journey) {}, player.StatePlaying},
		"paused":  {func(j *journey) { j.cmd("pause") }, player.StatePaused},
		"stopped": {func(j *journey) { j.cmd("stop") }, player.StateStopped},
	} {
		t.Run(name, func(t *testing.T) {
			flakyCastHelper(t)
			j := castingJourney(t)
			j.cmd("seek", "0:10")
			tc.before(j)
			was := j.status().Position

			j.pickGone()

			j.until("playback is as before", func() bool {
				st := j.status()
				return st.State == tc.want && !st.Loading
			})
			st := j.status()
			assert.Equal(t, "Dawn 1", st.Track.Title)
			assert.InDelta(t, was, st.Position, 3)
		})
	}
}

func TestTheHelperDyingDuringACastIsSaid(t *testing.T) {
	flakyCastHelper(t)
	j := castingJourney(t)
	j.do("devices.select", params{"outputs": []string{"cast:tv"}})
	j.until("the TV plays", func() bool { return j.status().Casting && j.status().Position >= 12 })

	j.cmd("pause")

	j.until("the cast ends", func() bool { return !j.status().Casting })
	st := j.castStatus()
	assert.False(t, st.Casting)
	assert.Nil(t, st.Session)
	require.NotNil(t, st.Error)
	assert.Equal(t, "helperStopped", st.Error.Code)
}

func TestACastDeviceThatIsntListedIsRefused(t *testing.T) {
	commands := flakyCastHelper(t)
	j := castingJourney(t)

	sock, err := ipc.FindRunningSocket()
	require.NoError(t, err)
	conn, err := net.Dial("unix", sock)
	require.NoError(t, err)
	defer conn.Close()
	_, err = io.WriteString(conn, asJSON(params{"id": 7, "method": "devices.select", "params": params{"outputs": []string{"cast:left"}}})+"\n")
	require.NoError(t, err)
	var reply struct {
		ID    int    `json:"id"`
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, 1<<20)
	for reply.ID != 7 && lines.Scan() {
		require.NoError(t, json.Unmarshal(lines.Bytes(), &reply))
	}

	assert.Equal(t, "deviceNotFound", reply.Code)
	assert.Contains(t, reply.Error, "no longer on the network")
	st := j.status()
	assert.Equal(t, player.StatePlaying, st.State)
	assert.False(t, st.Casting)
	assert.False(t, strings.Contains(commands(), `"cmd":"queue"`))
}

func TestACastRepeatsTheSongAsAsked(t *testing.T) {
	commands := flakyCastHelper(t)
	j := castingJourney(t)
	j.do("devices.select", params{"outputs": []string{"cast:tv"}})
	j.until("the TV plays", func() bool { return j.status().Casting && j.status().Position >= 12 })

	j.cmd("repeat", "one")

	j.until("the TV is told", func() bool { return strings.Contains(commands(), `"cmd":"repeat","repeat":"item"`) })
	assert.Equal(t, 1, strings.Count(commands(), `"cmd":"queue"`))
}
