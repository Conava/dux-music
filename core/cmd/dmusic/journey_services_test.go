package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// youtube is the fake YouTube Music of the headless runs, serving silence.
type youtube struct{ base string }

// startYouTube points the daemon's YouTube Music client at the fake.
func startYouTube(t *testing.T) youtube {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	dir := t.TempDir()
	// The songs are one short file under every id the fake knows.
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "scripts", "headless", "fakeytmusic.py"))
	require.NoError(t, err)
	ids, err := exec.Command(python, "-I", "-c", "import runpy,sys; m=runpy.run_path(sys.argv[1]); m['build_catalog'](); print(*m['tracks'])", script).Output()
	require.NoError(t, err)
	// A play is reported once half of it is heard.
	tone := writeMusic(t, dir, song{Title: "tone", Artist: "a", Album: "b", Track: 1, Seconds: 4})[0]
	for _, id := range strings.Fields(string(ids)) {
		for _, ext := range []string{".m4a", ".webm"} {
			require.NoError(t, os.Symlink(tone, filepath.Join(dir, id+ext)))
		}
	}
	pair := web.safe.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	require.NoError(t, err)
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), 0o600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600))
	port := startPython(t, "fakeytmusic.py", func(portFile string) []string { return []string{"serve", dir, portFile, certFile, keyFile} })
	y := youtube{base: "https://127.0.0.1:" + port}
	t.Setenv("DMUSIC_YTMUSIC_BASE", y.base)
	return y
}

// state is what the fake counted and was told.
func (y youtube) state(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	res, err := http.Get(y.base + "/state")
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &out))
	return out
}

func TestJourneyYouTubeMusicWithoutAnAccount(t *testing.T) {
	startYouTube(t)
	j := newJourney(t)
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "ytmusic", "name": "YTM", "anonymous": true}).ID
	// Nothing is searched for before the question about online services is answered.
	j.do("services.confirm", nil)
	found := j.cmd("ipc", "catalog.search", "library="+lib, "query=tailwind")
	assert.Contains(t, found, "Tailwind")
	var results []struct{ Tracks []struct{ ID string } }
	require.NoError(t, json.Unmarshal([]byte(found), &results))
	require.NotEmpty(t, results)
	hits := results[0]
	require.NotEmpty(t, hits.Tracks)
	j.do("player.play", params{"tracks": []string{lib + ":" + hits.Tracks[0].ID}})
	j.until("the song plays", func() bool { return j.status().State == player.StatePlaying })
	assert.NotContains(t, j.cmd("ipc", "catalog.radio", "library="+lib, "id="+hits.Tracks[0].ID, "kind=track"), `"tracks": []`)
	assert.Empty(t, j.secrets.Values(), "no session is stored without an account")
}

func TestJourneyYouTubeMusicWithAnAccountAndPlayReports(t *testing.T) {
	yt := startYouTube(t)
	j := newJourney(t)
	ticket := request[struct{ Ticket, Account string }](j, "libraries.importSession", params{"kind": "ytmusic", "cookies": "SAPISID=headless; SID=one"})
	require.NotEmpty(t, ticket.Ticket)
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "ytmusic", "name": "YTM", "session": ticket.Ticket}).ID
	assert.Contains(t, strings.Join(j.secrets.Values(), " "), "SAPISID=headless")
	j.until("the library is synced", func() bool { return j.library(lib).Synced })
	require.NotEmpty(t, j.tracks(lib))
	assert.Contains(t, j.cmd("ipc", "playlists.list", "library="+lib), "Road Mix")

	// Nothing is reported before the services were shown once.
	j.do("services.confirm", nil)
	j.do("settings.set", params{"reportPlays": true})
	j.do("player.play", params{"library": lib})
	reports := func() string { return string(yt.state(t)["reports"]) }
	j.until("the play is reported", func() bool { return reports() != "[]" })
	assert.Contains(t, reports(), "headless")
}

// jellyfinServer answers with the responses the parsers are tested against, and
// plays silence.
func jellyfinServer(t *testing.T) *server {
	t.Helper()
	const user = "4ed1b8b42a7c4ea682f0fe5d08d4e278"
	const album = "f7e6d83954e06a0d46724a6068fa21ff"
	// A page of a recorded list, its total the number of items in it.
	recorded := func(w http.ResponseWriter, r *http.Request, name string) {
		data, err := os.ReadFile(filepath.Join("..", "..", "internal", "source", "jellyfin", "testdata", name))
		assert.NoError(t, err)
		var list map[string]any
		assert.NoError(t, json.Unmarshal(data, &list))
		if items, ok := list["Items"].([]any); ok {
			start, _ := strconv.Atoi(r.URL.Query().Get("StartIndex"))
			list["Items"], list["TotalRecordCount"] = items[min(start, len(items)):], len(items)
			data = []byte(asJSON(list))
		}
		_, _ = w.Write(data)
	}
	silence := writeMusic(t, t.TempDir(), song{Title: "s", Artist: "a", Album: "b", Track: 1, Seconds: 30})[0]
	return newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := r.URL.Path; {
		case path == "/Users/AuthenticateByName":
			_, _ = io.WriteString(w, `{"AccessToken":"tok","User":{"Id":"`+user+`"}}`)
		case strings.HasPrefix(path, "/Audio/"):
			http.ServeFile(w, r, silence)
		case path == "/Artists/AlbumArtists" || path == "/Artists":
			recorded(w, r, "album_artists.json")
		case path == "/Users/"+user+"/Items/"+album:
			recorded(w, r, "album.json")
		case path == "/Users/"+user+"/Items" && strings.Contains(r.URL.Query().Get("IncludeItemTypes"), "Audio"):
			recorded(w, r, "album_tracks.json")
		case path == "/Users/"+user+"/Items" || path == "/Playlists" || strings.HasPrefix(path, "/Playlists/"):
			_, _ = io.WriteString(w, `{"Items":[],"TotalRecordCount":0}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func TestJourneyAJellyfinServer(t *testing.T) {
	srv := jellyfinServer(t)
	j := newJourney(t)
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "jellyfin", "name": "Jelly", "url": srv.URL, "username": "me", "password": "hunter2"}).ID
	j.until("the first sync", func() bool { return j.library(lib).Synced })
	tracks := j.tracks(lib)
	require.NotEmpty(t, tracks)
	assert.Contains(t, j.cmd("ipc", "browse.album", "library="+lib, "id="+tracks[0].AlbumID), tracks[0].Title)
	j.cmd("shuffle", "library", "Jelly")
	j.until("a track plays", func() bool { return j.status().State == player.StatePlaying })
	j.until("the server is asked for the sound", func() bool { return srv.asked("/Audio/") > 0 })
	assert.Contains(t, strings.Join(j.secrets.Values(), " "), "hunter2")

	j.restart()
	assert.Len(t, j.tracks(lib), len(tracks), "the copy of the catalog is kept")
	j.do("libraries.remove", params{"library": lib})
	assert.Empty(t, request[[]libraryInfo](j, "libraries.list", nil))
	assert.Empty(t, j.secrets.Values(), "removing a library forgets its password")
}
