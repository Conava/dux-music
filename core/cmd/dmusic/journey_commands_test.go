package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

func TestJourneyEveryCommandAsTextAndJSON(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", append(album("Ada", "Dawn", 2), album("Bea", "Night", 2)...)...)
	ref := lib + ":" + j.tracks(lib)[0].ID
	j.do("player.play", params{"library": lib})
	j.playing("Dawn 1")

	for _, c := range []struct {
		line string
		want []string
		// json is the field its --json form answers; "" when it prints none.
		json string
	}{
		{"status", []string{"playing: Ada - Dawn 1 (Dawn)", "[1/4]"}, "state"},
		{"pause", []string{"paused: Ada"}, "state"},
		{"toggle", []string{"playing: Ada"}, ""},
		{"next", []string{"Dawn 2"}, "track"},
		{"previous", []string{"Ada"}, "track"},
		{"seek 5", []string{"0:05"}, "position"},
		{"seek +2", []string{"0:0"}, "position"},
		{"volume 50", []string{"volume 50"}, "volume"},
		{"volume +80", []string{"volume 100", "volume capped at 100%"}, "volume"},
		{"volume", []string{"volume 100"}, "volume"},
		{"mute on", []string{"muted"}, "muted"},
		{"mute off", []string{"playing"}, "muted"},
		{"repeat one", []string{"repeat one"}, "repeat"},
		{"continue off", []string{"playing"}, "state"},
		{"speed 1.25", []string{"Speed 1.25"}, ""},
		{"speed 1", []string{"Speed 1"}, ""},
		{"sleep 10", []string{"sleep at "}, "sleep"},
		{"sleep off", []string{"playing"}, "sleep"},
		{"queue", []string{`from library "Home"`, ">   1  Ada - Dawn 1", "[Home]"}, "items"},
		{"shuffle tracks", []string{"shuffle"}, "shuffle"},
		{"resume", []string{"playing"}, "state"},
		{"stop", []string{"stopped"}, "state"},
		{"version", []string{"dmusic dev (commit unknown"}, "version"},
		{"searches", nil, ""},
		{"searches clear", nil, ""},
		{"block list", nil, "songs"},
		{"ipc list", []string{"player.status", "* = required"}, "methods"},
		{"ipc ping", []string{"pong"}, ""},
	} {
		args := strings.Fields(c.line)
		out, err := j.run(args...)
		require.NoError(t, err, c.line)
		for _, want := range c.want {
			assert.Contains(t, out, want, c.line)
		}
		if c.json == "" {
			continue
		}
		out, err = j.run(append(args, "--json")...)
		require.NoError(t, err, c.line+" --json")
		var got map[string]any
		require.NoError(t, json.Unmarshal([]byte(out), &got), "%s --json printed %q", c.line, out)
		assert.Contains(t, got, c.json, c.line+" --json")
	}

	for line, want := range map[string]string{
		"sleep":                    "sleep needs minutes",
		"sleep after":              "give the queue number",
		"sleep after x":            "not a queue number",
		"sleep -1":                 "must be a positive number",
		"sleep 1 2":                "unexpected argument",
		"repeat sometimes":         "use off, all, one",
		"shuffle library":          "needs a name",
		"shuffle on now":           "unexpected argument",
		"preserve-pitch off":       "needs mpv",
		"preserve-pitch maybe":     "use on, off",
		"output Nowhere":           "no output is called",
		"shuffle library Nowhere":  "Nowhere",
		"seek":                     "one position",
		"seek 1 2":                 "one position",
		"seek soon":                "not a number or m:ss",
		"volume 1 2":               "one level",
		"link track " + lib + " x": "does not support links",
		"lyrics offset":            "one number of seconds",
		"lyrics offset soon":       "not a number of seconds",
		"ipc player.seek nonsense": "expected key=value",
		"import /nowhere.csv":      "no such file",
		"restore /nowhere":         "doesn't exist",
		"backup":                   "accepts 1 arg",
		"unblock song only":        "accepts 2 arg",
		"keep " + ref:              "can't keep tracks",
	} {
		_, err := j.run(strings.Fields(line)...)
		assert.ErrorContains(t, err, want, "dmusic %s", line)
	}

	for _, args := range [][]string{{"--help"}, {"seek", "--help"}, {"sleep", "-h"}, {"volume", "--help"}, {"unblock"}, {"suggestions"}} {
		assert.Contains(t, j.cmd(args...), "Usage:", strings.Join(args, " "))
	}
	for args, want := range map[string]string{"player.": "player.status", "player.seek pos": "position="} {
		assert.Contains(t, j.cmd(append([]string{"__complete", "ipc"}, strings.Split(args, " ")...)...), want)
	}
}

func TestJourneyFavoriteAndShuffleToggle(t *testing.T) {
	j := newJourney(t)
	_, err := j.run("favorite")
	require.ErrorContains(t, err, "nothing is playing")

	lib := j.addFolder("Home", album("Ada", "Dawn", 3)...)
	j.do("player.play", params{"library": lib})
	j.playing("Dawn 1")
	for _, on := range []bool{true, false} {
		j.cmd("favorite")
		assert.Equal(t, on, j.status().Track.Favorite)
		assert.Equal(t, on, j.tracks(lib)[0].Favorite)
		j.cmd("shuffle", "toggle")
		assert.Equal(t, on, j.status().Shuffle)
	}
	assert.Equal(t, "Dawn 1", j.status().Track.Title)
}

func TestJourneyAScriptFollowsWhatPlays(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", album("Ada", "Dawn", 2)...)

	read, write, err := os.Pipe()
	require.NoError(t, err)
	stdout := os.Stdout
	os.Stdout = write
	watchFormat, watchTopics = "%library%: %title% (%state%)", []string{player.TopicStatus}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watch(ctx) }()
	// What watch prints is collected, so it never blocks the pipe.
	lines := make(chan string, 64)
	go collectLines(read, lines)
	// It is subscribed once it prints a change.
	j.until("watch prints", func() bool {
		_ = call(false, "player.play", params{"library": lib}, nil)
		select {
		case line := <-lines:
			return strings.HasPrefix(line, "Home: Dawn 1")
		default:
			_ = call(false, "player.stop", nil, nil)
			return false
		}
	})
	cancel()
	require.NoError(t, <-done)
	os.Stdout = stdout
	watchFormat = ""
	require.NoError(t, write.Close())

	// Without a daemon it says so instead of starting one.
	j.stop()
	_, err = j.run("watch")
	assert.ErrorContains(t, err, "not running")
}

func TestJourneyOpeningFilesAndFolders(t *testing.T) {
	j := newJourney(t)
	j.screen()
	folder := filepath.Join(j.home, "new")
	files := writeMusic(t, folder, album("Ada", "Dawn", 2)...)

	j.cmd("open", files[1])
	j.playing("Dawn 2")
	j.cmd("open", "file://"+folder)
	j.playing("Dawn 1")
	_, err := j.run("open", filepath.Join(j.home, "absent.mp3"))
	assert.Error(t, err)
	_, err = j.run("open", "https://music.youtube.com/watch?v=dQw4w9WgXcQ")
	assert.ErrorContains(t, err, "YouTube Music")

	stat := j.cmd("ipc", "files.list", "path="+filepath.Dir(files[0]))
	assert.Contains(t, stat, "01 Dawn 1.wav")
	assert.Contains(t, j.cmd("ipc", "files.stat", "path="+files[0]), `"size"`)
	assert.Contains(t, j.cmd("ipc", "files.count", "paths="+filepath.Dir(files[0])), `"count": 2`)
	assert.Contains(t, j.cmd("ipc", "files.userDirs"), j.home)
	assert.Contains(t, j.cmd("ipc", "system.components"), "keyring")
}

func TestJourneyTheWindowIsOpenedRaisedAndReopened(t *testing.T) {
	j := newJourney(t)
	j.screen()
	events := j.subscribe("ui")
	running := func() bool { return strings.Contains(j.cmd("ipc", "ui.status"), "true") }
	assert.False(t, running())
	j.cmd()
	j.until("the window runs", running)
	// A second call raises the open one.
	j.cmd("show")
	j.await(events, "ui", "")
	j.cmd("mini")
	j.await(events, "ui", "mini")
	j.do("ui.window", params{"window": "mini"})

	// A restart brings the window back.
	j.do("daemon.restart", nil)
	j.relaunched()
	j.until("the window is back", running)
	j.do("ui.closing", nil)
}

func TestJourneyThePitchSwitchFromTheCommandLine(t *testing.T) {
	// An mpv on the PATH is enough: nothing plays, so none is started.
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "mpv"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
	j := newJourney(t, func() {
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("DMUSIC_BACKEND", "")
	})

	for _, c := range []struct {
		line, want string
		kept       bool
	}{
		{"preserve-pitch off", "Preserve pitch off", false},
		{"preserve-pitch off", "Preserve pitch off", false},
		{"preserve-pitch on", "Preserve pitch on", true},
		{"preserve-pitch", "Preserve pitch off", false},
		{"preserve-pitch", "Preserve pitch on", true},
	} {
		out, err := j.run(strings.Fields(c.line)...)
		require.NoError(t, err, c.line)
		assert.Contains(t, out, c.want, c.line)
		got := request[struct{ Settings struct{ PreservePitch bool } }](j, "settings.get", nil)
		assert.Equal(t, c.kept, got.Settings.PreservePitch, c.line)
	}
}
