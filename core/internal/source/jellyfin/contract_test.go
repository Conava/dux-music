package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source/sourcetest"
)

func TestServerLibraryContract(t *testing.T) {
	const items = `{"Items":[%s],"TotalRecordCount":%d}`
	song := func(id, title string) string {
		return `{"Id":"` + id + `","Name":"` + title + `","Type":"Audio","AlbumId":"al1","Album":"Alpha","MediaSources":[{"Container":"flac"}]}`
	}
	one, two := song("t1", "One"), song("t2", "Two")
	artist := `{"Id":"ar1","Name":"Ann","Type":"MusicArtist","Overview":"Sings."}`
	album := `{"Id":"al1","Name":"Alpha","Type":"MusicAlbum","ChildCount":2}`
	list := `{"Id":"pl1","Name":"Mix","Type":"Playlist","ChildCount":1}`
	var (
		mu      sync.Mutex
		got     []string
		revoked bool
	)
	f := newFake(t)
	inner := f.Config.Handler
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("ItemId"))
		lost := revoked
		mu.Unlock()
		if lost {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/Users/AuthenticateByName" {
			inner.ServeHTTP(w, r)
			return
		}
		list1 := func(found ...string) {
			body := ""
			for i, item := range found {
				if i > 0 {
					body += ","
				}
				body += item
			}
			_, _ = fmt.Fprintf(w, items, body, len(found))
		}
		user, q := "/Users/"+userID+"/Items", r.URL.Query()
		switch r.URL.Path {
		case "/Artists/AlbumArtists", "/Artists":
			list1(artist)
		case "/Artists/ar1/Similar":
			list1()
		case user + "/ar1":
			_, _ = w.Write([]byte(artist))
		case user + "/al1":
			_, _ = w.Write([]byte(album))
		case user + "/t1":
			_, _ = w.Write([]byte(one))
		case user + "/pl1":
			_, _ = w.Write([]byte(list))
		case user:
			switch {
			case q.Get("Filters") == "IsFavorite":
				list1(one)
			case q.Get("IncludeItemTypes") == "MusicAlbum":
				list1(album)
			case q.Get("IncludeItemTypes") == "Playlist":
				list1(list)
			default:
				list1(one, two)
			}
		case "/Playlists/pl1/Items":
			list1(one)
		case "/Playlists":
			_, _ = w.Write([]byte(`{"Id":"pl2"}`))
		case "/Audio/t1/Lyrics":
			_, _ = w.Write([]byte(`{"Metadata":{"IsSynced":true},"Lyrics":[{"Start":10000000,"Text":"la"}]}`))
		case "/Items/c1/Images/Primary":
			_, _ = w.Write([]byte(sourcetest.Cover))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	s := newSource(t, f, memSecrets{"jf/password": "sesame"})
	asked := func(change, id string) bool {
		want := map[string]string{
			"playing":    "POST /Sessions/Playing/Progress ",
			"played":     "POST /Users/" + userID + "/PlayedItems/" + id + " ",
			"favorite":   "POST /Users/" + userID + "/FavoriteItems/" + id + " ",
			"unfavorite": "DELETE /Users/" + userID + "/FavoriteItems/" + id + " ",
			"delete":     "DELETE /Items/" + id + " ",
		}[change]
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(got, want)
	}
	played, err := s.PlayStats(context.Background())
	require.NoError(t, err)
	assert.Len(t, played, 2)
	assert.False(t, s.CatalogBusy(context.Background()))
	sourcetest.Contract(t, s, "sesame", asked, func() {
		mu.Lock()
		defer mu.Unlock()
		revoked = true
	})
}
