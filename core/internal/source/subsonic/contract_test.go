package subsonic

import (
	"strconv"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/source/sourcetest"
)

func TestServerLibraryContract(t *testing.T) {
	song := func(id, title string) string {
		return `{"id":"` + id + `","title":"` + title + `","suffix":"flac","artist":"Ann","artistId":"ar1","albumId":"al1","album":"Alpha"}`
	}
	songs := song("t1", "One") + "," + song("t2", "Two")
	artist := `{"id":"ar1","name":"Ann","albumCount":1}`
	album := `{"id":"al1","name":"Alpha","artist":"Ann","artistId":"ar1","songCount":2}`
	list := `{"id":"pl1","name":"Mix","songCount":1}`
	f := newFake(t, "sesame", map[string]string{
		"getArtists":                reply(`"artists":{"index":[{"artist":[` + artist + `]}]}`),
		"getArtist":                 reply(`"artist":{"id":"ar1","name":"Ann","album":[` + album + `]}`),
		"getArtistInfo2":            reply(`"artistInfo2":{"biography":"Sings."}`),
		"getAlbum":                  reply(`"album":{"id":"al1","name":"Alpha","song":[` + songs + `]}`),
		"getSong":                   reply(`"song":` + song("t1", "One")),
		"search3":                   reply(`"searchResult3":{"artist":[` + artist + `],"album":[` + album + `],"song":[` + songs + `]}`),
		"getRandomSongs":            reply(`"randomSongs":{"song":[` + songs + `]}`),
		"getStarred2":               reply(`"starred2":{"song":[` + song("t1", "One") + `]}`),
		"getPlaylists":              reply(`"playlists":{"playlist":[` + list + `]}`),
		"getPlaylist":               reply(`"playlist":{"id":"pl1","name":"Mix","entry":[` + song("t1", "One") + `]}`),
		"createPlaylist":            reply(`"playlist":{"id":"pl2","name":"New"}`),
		"deletePlaylist":            reply(`"x":0`),
		"star":                      reply(`"x":0`),
		"unstar":                    reply(`"x":0`),
		"scrobble":                  reply(`"x":0`),
		"ping":                      reply(`"x":0`),
		"getOpenSubsonicExtensions": reply(`"openSubsonicExtensions":[` + extensions("songLyrics") + `]`),
		"getLyricsBySongId":         reply(`"lyricsList":{"structuredLyrics":[{"synced":true,"line":[{"start":1000,"value":"la"}]}]}`),
		"getCoverArt":               sourcetest.Cover,
	})
	s := newSource(t, f, "sesame")
	asked := func(change, id string) bool {
		method, param := map[string]string{"playing": "scrobble", "played": "scrobble", "favorite": "star", "unfavorite": "unstar", "delete": "deletePlaylist"}[change], "id"
		q := f.query(method)
		if method == "scrobble" && q.Get("submission") != strconv.FormatBool(change == "played") {
			return false
		}
		return q.Get(param) == id
	}
	sourcetest.Contract(t, s, "sesame", asked, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.password = "changed"
	})
}
