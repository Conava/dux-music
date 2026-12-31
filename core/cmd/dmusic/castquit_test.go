package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// fakeCastHelper is a cast-helper with one TV that notes every command, and
// whose cast outlives it as a real one does. It returns the commands so far and the file that
// is there while it casts.
func fakeCastHelper(t *testing.T) (commands func() string, running string) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	running = filepath.Join(dir, "running")
	script := fmt.Sprintf(`#!/bin/sh
state() {
	session=null
	[ -e %[2]s ] && session='{"device":"tv","name":"TV","phase":"casting","playerState":"PLAYING","duration":30,"position":1,"volume":0.9,"canVolume":true,"owner":{"id":"dplayer"},"queue":[{"status":"ready"}]}'
	echo '{"event":"state","devices":[{"id":"tv","name":"TV","protocol":"chromecast"}],"session":'"$session"'}'
}
state
while read -r line; do
	echo "$line" >> %[1]s
	case "$line" in
	*'"cmd":"check"'*) echo '{"event":"check","protocol":9,"version":"1"}' ;;
	*'"cmd":"discover"'*) state ;;
	*'"cmd":"queue"'*) : > %[2]s; state ;;
	*'"cmd":"stop"'*) rm -f %[2]s; state ;;
	esac
done
`, log, running)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cast-helper"), []byte(script), 0o700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() string {
		data, _ := os.ReadFile(log)
		return string(data)
	}, running
}

func (j *journey) castTo(device string) {
	j.Helper()
	j.subscribe("castDevices") // the TV is looked for while someone looks at the list
	j.until("the TV is found", func() bool { return len(request[[]any](j, "cast.devices", nil)) > 0 })
	j.do("devices.select", params{"outputs": []string{"cast:" + device}})
	j.until("the TV plays", func() bool { st := j.status(); return st.Casting && st.Volume == 90 })
}

func TestTheTVStopsWithTheDaemon(t *testing.T) {
	commands, running := fakeCastHelper(t)
	j := newJourney(t)
	j.addFolder("Home", album("Ada", "Dawn", 2)...)
	stops := func() int { return strings.Count(commands(), `"cmd":"stop"`) }
	play := func() {
		j.cmd("play", filepath.Join(j.home, "music", "Home", "Ada", "Dawn", "01 Dawn 1.wav"))
		j.playing("Dawn 1")
		j.cmd("volume", "20")
		j.castTo("tv")
	}

	play()
	j.do("daemon.restart", nil)
	j.relaunched()
	assert.Equal(t, 1, stops(), "a restart")
	j.until("the song is loaded", func() bool { return j.status().State == player.StatePaused })
	assert.Equal(t, 20.0, j.status().Volume)

	play()
	j.restart()
	assert.Equal(t, 2, stops(), "a quit")
	assert.Equal(t, player.StateStopped, j.status().State)

	// As a crash leaves it.
	j.stop()
	for _, path := range []string{running, filepath.Join(j.home, "state", "dmusic", "casting")} {
		require.NoError(t, os.WriteFile(path, nil, 0o600))
	}
	j.start()
	j.until("the start stops what the crash left", func() bool { return stops() == 3 })
}
