package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

func TestJourneyABackupSurvivesAWipeAndIsRestored(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", album("Ada", "Dawn", 2)...)
	track := j.tracks(lib)[0]
	j.do("marks.setFavorite", params{"library": lib, "kind": "track", "id": track.ID, "favorite": true})
	j.do("localPlaylists.create", params{"name": "Road", "tracks": []string{lib + ":" + track.ID}})
	j.do("settings.set", params{"replayGainMode": "album"})

	file := filepath.Join(j.home, "all.dmbackup")
	j.cmd("backup", file)
	j.stop()
	for _, dir := range []string{"config", "data", "state", "cache"} {
		require.NoError(t, os.RemoveAll(filepath.Join(j.home, dir)))
		require.NoError(t, os.Mkdir(filepath.Join(j.home, dir), 0o700))
	}
	j.start()
	require.Empty(t, request[[]libraryInfo](j, "libraries.list", nil))

	info := request[backup.Info](j, "backup.inspect", params{"path": file})
	modes, err := restoreModes(info, nil, false)
	require.NoError(t, err)
	j.do("backup.restore", params{"path": file, "modes": modes})
	j.relaunched()

	assert.Equal(t, "Home", j.library(lib).Name)
	j.until("the music is indexed again", func() bool { return len(j.tracks(lib)) == 2 })
	assert.Contains(t, j.cmd("ipc", "marks.favorites"), track.ID)
	assert.Contains(t, j.cmd("ipc", "localPlaylists.list"), `"Road"`)
	assert.Contains(t, j.cmd("ipc", "settings.get"), `"replayGainMode": "album"`)
	assert.Contains(t, j.cmd("ipc", "backup.status"), `"libraries"`)
}

func TestJourneyARestartCarriesOnWhereItStood(t *testing.T) {
	j := newJourney(t)
	folder := filepath.Join(j.home, "music")
	writeMusic(t, folder, album("Ada", "Dawn", 2)...)
	j.cmd("play", folder)
	j.playing("Dawn 1")
	j.cmd("next")
	j.cmd("seek", "0:10")
	j.until("the new position", func() bool { return j.status().Position >= 10 })

	j.do("daemon.restart", nil)
	j.relaunched()
	j.playing("Dawn 2")
	assert.GreaterOrEqual(t, j.status().Position, 9.0)

	// Quitting keeps the queue, and resume picks it up.
	j.cmd("pause")
	j.stop()
	j.start()
	assert.NotEqual(t, player.StatePlaying, j.status().State)
	j.cmd("resume")
	j.playing("Dawn 2")
}

func TestJourneySettingsSurviveDamageAndTheMoveFromTheOldName(t *testing.T) {
	j := newJourney(t)
	j.do("settings.set", params{"replayGainMode": "off"})
	j.stop()
	config := filepath.Join(j.home, "config", "dmusic")
	path := filepath.Join(config, "settings.json")

	// A key of a later version is kept.
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(saved), "{", `{"fromTheFuture": 7,`, 1)), 0o600))
	j.start()
	j.do("settings.set", params{"gaplessMode": "no"})
	j.stop()
	saved, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(saved), "fromTheFuture")

	// A damaged file stops the start, naming it, and nothing is overwritten.
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	_, err = runDaemon()
	assert.ErrorContains(t, err, "settings.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "{", string(data))

	// The folders of the app's old name are moved on the next start.
	require.NoError(t, os.WriteFile(path, saved, 0o600))
	require.NoError(t, os.Rename(config, filepath.Join(j.home, "config", "dplayer")))
	require.NoError(t, os.RemoveAll(filepath.Join(j.home, "data", "dmusic")))
	j.start()
	assert.Contains(t, j.cmd("ipc", "settings.get"), `"replayGainMode": "off"`)
	assert.NoDirExists(t, filepath.Join(j.home, "config", "dplayer"))
}

func TestJourneyServerTracksKeptOfflineAndSavedToAFolder(t *testing.T) {
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 2)...)
	lib := j.addServer(music, 2)
	ref := lib + ":" + j.tracks(lib)[0].ID

	assert.Contains(t, j.cmd("keep", ref), "Caching 1 track(s)")
	j.until("the copy is there", func() bool {
		return strings.Contains(j.cmd("ipc", "cache.list"), `"Tides 1"`)
	})
	j.until("the copy is finished", func() bool { return strings.Contains(j.cmd("ipc", "cache.status"), `"count": 1`) })

	folder := filepath.Join(j.home, "saved")
	require.NoError(t, os.Mkdir(folder, 0o700))
	j.do("save.tracks", params{"tracks": []string{ref}, "folder": folder})
	j.until("the file is in the folder", func() bool {
		var files []string
		_ = filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && !strings.HasPrefix(info.Name(), ".") {
				files = append(files, info.Name())
			}
			return nil
		})
		return len(files) == 1
	})

	// The kept copy plays with the server gone.
	music.setDown(true)
	j.do("player.play", params{"tracks": []string{ref}})
	j.playing("Tides 1")
	assert.Contains(t, j.cmd("unkeep", ref), "Released 1 track(s)")
}

func TestJourneyLyricsFromTheFileAndFromTheServer(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", album("Ada", "Dawn", 1)...)
	beside := filepath.Join(j.home, "music", "Home", "Ada", "Dawn", "01 Dawn 1.lrc")
	require.NoError(t, os.WriteFile(beside, []byte("[00:01.00] from the file\n"), 0o600))
	music := subsonicServer(j, album("Cy", "Tides", 1)...)
	music.answer("/rest/getLyricsBySongId", `{"subsonic-response":{"status":"ok","version":"1.16.1","lyricsList":{"structuredLyrics":[{"synced":true,"lang":"en","line":[{"start":1000,"value":"from the server"}]}]}}}`)
	server := j.addServer(music, 1)

	for library, want := range map[string]string{lib: "from the file", server: "from the server"} {
		id := j.tracks(library)[0].ID
		j.until(want, func() bool { return strings.Contains(j.cmd("ipc", "lyrics.get", "library="+library, "id="+id), want) })
	}

	events := j.subscribe("lyrics")
	j.do("player.play", params{"library": lib})
	j.playing("Dawn 1")
	j.await(events, "lyrics", "from the file")
	assert.Contains(t, j.cmd("lyrics", "offset", "+1"), "Lyrics timing +1.0 s")
	assert.Contains(t, j.cmd("lyrics", "offset", "0"), "Lyrics timing reset")
}
