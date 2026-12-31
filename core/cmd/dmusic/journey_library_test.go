package main

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

func (j *journey) addServer(s *server, songs int) string {
	j.Helper()
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "subsonic", "name": "Server", "url": s.URL, "username": "me", "password": "hunter2"})
	j.until("the first sync", func() bool { return j.library(lib.ID).Synced })
	require.Len(j, j.tracks(lib.ID), songs)
	return lib.ID
}

// listenBrainz takes listens for the token "lb-token".
type listenBrainz struct{ got chan string }

func (l listenBrainz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/1/validate-token":
		_, _ = io.WriteString(w, `{"valid":true,"user_name":"ada"}`)
	case "/1/submit-listens":
		body, _ := io.ReadAll(r.Body)
		l.got <- string(body)
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	default:
		http.NotFound(w, r)
	}
}

func TestJourneyAListenIsKeptForLaterAndSentToEveryAccount(t *testing.T) {
	lb := listenBrainz{got: make(chan string, 16)}
	web.serve(t, "api.listenbrainz.org", lb)
	fast(t)
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 2)...)
	lib := j.addServer(music, 2)
	j.do("scrobble.connect", params{"service": "listenbrainz", "token": "lb-token"})
	assert.Contains(t, j.secrets.Values(), "lb-token")

	web.setDown("api.listenbrainz.org", true)
	j.do("player.play", params{"library": lib})
	// Half of the first song is heard: a play for the history, the server and the account.
	j.until("the play in the history", func() bool {
		return strings.Contains(j.cmd("ipc", "history.list"), "Tides 1")
	})
	j.until("the play on the server", func() bool { return music.asked("submission=true") > 0 })
	j.until("the listen waits", func() bool { return strings.Contains(j.cmd("ipc", "scrobble.status"), `"queued": 1`) })
	j.cmd("stop")

	web.setDown("api.listenbrainz.org", false)
	j.do("scrobble.test", params{"service": "listenbrainz"})
	j.until("the queued listen is sent", func() bool {
		for {
			select {
			case body := <-lb.got:
				if strings.Contains(body, `"single"`) || strings.Contains(body, `"import"`) {
					return strings.Contains(body, "Tides 1")
				}
			default:
				return false
			}
		}
	})
}

func TestJourneyFavoritesSetOfflineReachTheServerLater(t *testing.T) {
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 2)...)
	lib := j.addServer(music, 2)
	track := j.tracks(lib)[0]

	music.setDown(true)
	j.do("marks.setFavorite", params{"library": lib, "kind": "track", "id": track.ID, "favorite": true})
	favorites := func() string { return j.cmd("ipc", "marks.favorites") }
	assert.Contains(t, favorites(), track.ID)

	music.setDown(false)
	j.restart()
	j.until("the server has the heart", func() bool { return music.asked("/rest/star") > 0 })
	assert.Contains(t, favorites(), track.ID)
}

func TestJourneyBlockedSongsAndArtistsStayOut(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", append(album("Ada", "Dawn", 2), album("Bea", "Night", 2)...)...)
	j.cmd("shuffle", "library", "Home")
	j.until("playing", func() bool { return j.status().State == player.StatePlaying })
	blocked := *j.status().Track
	assert.Contains(t, j.cmd("block"), "Blocked "+blocked.Title)
	other := "Bea"
	if blocked.Artist == "Bea" {
		other = "Ada"
	}
	assert.Contains(t, j.cmd("block", "artist", other), "Blocked "+other)
	list := j.cmd("block", "list")
	assert.Contains(t, list, "song\t"+lib+"\t"+blocked.ID)
	assert.Contains(t, list, "artist\t"+other)

	j.cmd("shuffle", "library", "Home")
	// One song is allowed. Keep playing queues it a second time, which shows that
	// the continuation leaves the blocked ones out too.
	var queue player.QueueSnapshot
	j.until("the queue continues", func() bool {
		queue = request[player.QueueSnapshot](j, "queue.list", nil)
		return len(queue.Items) > 1
	})
	require.Len(t, queue.Items, 2)
	for _, it := range queue.Items {
		assert.Equal(t, blocked.Artist, it.Track.Artist, "not by the blocked artist")
		assert.NotEqual(t, blocked.ID, it.Track.ID, "not the blocked song")
	}

	assert.Contains(t, j.cmd("unblock", "song", lib, blocked.ID), "Unblocked")
	assert.Contains(t, j.cmd("unblock", "artist", other), "Unblocked "+other)
	assert.Empty(t, j.cmd("block", "list"))
	assert.Contains(t, j.cmd("suggestions", "less", "Ada"), "Suggesting Ada less")
	assert.Contains(t, j.cmd("suggestions", "undo", "Ada"), "Took back")
}

func TestJourneyLocalPlaylistsWithFoldersImportAndExport(t *testing.T) {
	j := newJourney(t)
	dir := filepath.Join(j.home, "music", "Home")
	files := writeMusic(t, dir, album("Ada", "Dawn", 3)...)
	lib := j.addFolder("Home", album("Ada", "Dawn", 3)...)
	m3u := filepath.Join(j.home, "Road.m3u")
	require.NoError(t, os.WriteFile(m3u, []byte("#EXTM3U\n"+files[1]+"\n"+files[0]+"\n"), 0o600))

	assert.Contains(t, j.cmd("import", m3u), `Imported "Road". Not found: 0.`)
	j.do("player.play", params{"library": lib})
	assert.Contains(t, j.cmd("queue", "save", "All"), "saved \"All\" as playlist")

	list := request[[]struct {
		ID, Name   string
		TrackCount int
	}](j, "localPlaylists.list", nil)
	ids := map[string]string{}
	for _, p := range list {
		ids[p.Name] = p.ID
	}
	require.Len(t, ids, 2)
	folder := request[struct{ ID string }](j, "playlistFolders.create", params{"name": "Trips", "playlist": ids["Road"]})
	assert.Contains(t, j.cmd("ipc", "playlistFolders.list"), ids["Road"])
	j.do("playlistFolders.rename", params{"folder": folder.ID, "name": "Holidays"})
	j.do("localPlaylists.rename", params{"id": ids["Road"], "name": "Coast"})

	out := filepath.Join(j.home, "coast.m3u8")
	j.do("localPlaylists.export", params{"id": ids["Road"], "path": out})
	data, err := os.ReadFile(out)
	require.NoError(t, err)
	assert.Less(t, strings.Index(string(data), "02 Dawn 2"), strings.Index(string(data), "01 Dawn 1"))

	j.restart()
	j.do("localPlaylists.play", params{"id": ids["Road"], "shuffle": true})
	j.until("the playlist plays", func() bool { return j.status().State == player.StatePlaying })
	assert.Contains(t, j.cmd("ipc", "playlistFolders.list"), "Holidays")
	j.do("playlistFolders.delete", params{"folder": folder.ID})
	j.do("player.stop", nil)
	assert.Contains(t, j.cmd("shuffle", "playlist", "coast"), "playing", "a local playlist is shuffled by its name")
	assert.Contains(t, j.cmd("queue"), "from playlist \"Coast\"")
	j.do("localPlaylists.delete", params{"id": ids["All"]})
	assert.NotContains(t, j.cmd("ipc", "localPlaylists.list"), `"All"`)
}

func TestJourneyServerPlaylistsAreEditedOnTheServer(t *testing.T) {
	j := newJourney(t)
	music := subsonicServer(j, album("Cy", "Tides", 3)...)
	lib := j.addServer(music, 3)
	tracks := j.tracks(lib)
	made := request[struct{ ID string }](j, "playlists.create", params{"library": lib, "name": "Mine", "tracks": []string{tracks[0].ID}})
	require.NotEmpty(t, made.ID)
	j.do("playlists.update", params{"library": lib, "id": made.ID, "name": "Ours", "add": []string{tracks[1].ID}})
	listed := j.cmd("ipc", "playlists.list", "library="+lib)
	assert.Contains(t, listed, "Ours")
	assert.Contains(t, listed, "Server Mix")
	j.cmd("shuffle", "playlist", "Ours")
	j.until("the playlist plays", func() bool { return j.status().State == player.StatePlaying })
	// The fake lacks deletePlaylist, as some servers do: the reason shows.
	_, err := j.run("ipc", "playlists.delete", "library="+lib, "id="+made.ID)
	assert.ErrorContains(t, err, "the server doesn't support this")
	assert.Contains(t, j.cmd("ipc", "playlists.list", "library="+lib), "Ours")
}

// A heart on the playing song is owed to its file across a quit.
func TestJourneyAHeartOnThePlayingSongSurvivesAQuit(t *testing.T) {
	j := newJourney(t)
	lib := j.addFolder("Home", album("Ada", "Dawn", 1)...)
	j.do("marks.setWriteToFiles", params{"library": lib, "enabled": true})
	j.do("player.play", params{"library": lib})
	j.playing("Dawn 1")
	pending := func() int { return request[tagwrite.Status](j, "marks.fileStatus", nil).Pending }
	track := j.tracks(lib)[0]
	var path string
	require.NoError(t, filepath.WalkDir(filepath.Join(j.home, "music", "Home"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			path = p
		}
		return err
	}))

	j.do("marks.setFavorite", params{"library": lib, "kind": "track", "id": track.ID, "favorite": true})
	j.until("the write waits for the song", func() bool { return pending() == 1 })
	j.stop()
	loved := func() bool {
		tags, err := taglib.ReadTags(path)
		return err == nil && len(tags["LOVE RATING"]) > 0
	}
	require.False(t, loved(), "not while the song plays")

	j.start()

	j.until("the file is written", loved)
}
