package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const (
	albumID    = "f7e6d83954e06a0d46724a6068fa21ff"
	playlistID = "d970eee82134b487f1df37d753fab1f9"
	userID     = "4ed1b8b42a7c4ea682f0fe5d08d4e278"
)

type request struct {
	method, path string
	query        url.Values
	auth         string
	body         string
}

// fake answers from testdata recorded from the Jellyfin demo server (playlist
// entry ids changed to differ from item ids, as before Jellyfin 12), accepts
// only the token it last issued, and records requests.
type fake struct {
	*httptest.Server
	mu       sync.Mutex
	token    string
	logins   int
	requests []request
	// entries, when set, is how long the playlist is instead of the recorded one.
	entries int
	// playlist, when set, is a playlist that additions and removals change.
	playlist []entry
	// sameIDs gives an entry its item's id, as Jellyfin 12 does.
	sameIDs bool
	// adds is how many additions go through before one fails.
	adds, nextEntry int
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	routes := map[string]string{
		"/Users/" + userID + "/Items/" + albumID: "album.json",
		"/Playlists/" + playlistID + "/Items":    "playlist_items.json",
		"/Artists/AlbumArtists":                  "album_artists.json",
		"/Items/seed1/InstantMix":                "album_tracks.json",
		"/Users/" + userID + "/Items/windows":    "original_windows.json",
		"/Users/" + userID + "/Items/nopath":     "original_nopath.json",
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, request{r.Method, r.URL.Path, r.URL.Query(), r.Header.Get("Authorization"), string(body)})
		token := f.token
		f.mu.Unlock()
		if r.URL.Path == "/Users/AuthenticateByName" {
			// Slow enough that parallel sign-ins overlap.
			time.Sleep(20 * time.Millisecond)
			f.mu.Lock()
			f.logins++
			f.token = fmt.Sprintf("tok%d", f.logins)
			token = f.token
			f.mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"AccessToken":%q,"User":{"Id":%q}}`, token, userID)
			return
		}
		if !strings.Contains(r.Header.Get("Authorization"), `Token="`+token+`"`) || token == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/Playlists" {
			_, _ = w.Write([]byte(`{"Id":"new1"}`))
			return
		}
		if f.entries > 0 && r.Method == http.MethodGet && r.URL.Path == "/Playlists/"+playlistID+"/Items" {
			items := make([]string, f.entries)
			for i := range items {
				items[i] = fmt.Sprintf(`{"Id":"%032d","PlaylistItemId":"%032d","Type":"Audio"}`, i, i)
			}
			_, _ = fmt.Fprintf(w, `{"Items":[%s],"TotalRecordCount":%d}`, strings.Join(items, ","), f.entries)
			return
		}
		if f.playlist != nil && r.URL.Path == "/Playlists/"+playlistID+"/Items" {
			f.edit(w, r)
			return
		}
		file := routes[r.URL.Path]
		if r.URL.Path == "/Users/"+userID+"/Items" && r.URL.Query().Get("ParentId") == albumID {
			file = "album_tracks.json"
		}
		if file == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		data, err := os.ReadFile(filepath.Join("testdata", file))
		require.NoError(t, err)
		_, _ = w.Write(data)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) edit(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		items := []map[string]string{}
		for _, e := range f.playlist {
			items = append(items, map[string]string{"Id": e.item, "PlaylistItemId": e.id, "Type": "Audio"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": len(items)})
	case http.MethodPost:
		if f.adds == 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.adds--
		for _, item := range strings.Split(r.URL.Query().Get("Ids"), ",") {
			f.add(item)
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		gone := strings.Split(r.URL.Query().Get("EntryIds"), ",")
		f.playlist = slices.DeleteFunc(f.playlist, func(e entry) bool { return slices.Contains(gone, e.id) })
		w.WriteHeader(http.StatusNoContent)
	}
}

type entry struct{ id, item string }

func (f *fake) add(item string) {
	e := entry{item, item}
	if !f.sameIDs {
		f.nextEntry++
		e.id = fmt.Sprintf("entry%d", f.nextEntry)
	}
	f.playlist = append(f.playlist, e)
}

func (f *fake) items() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, e := range f.playlist {
		out = append(out, e.item)
	}
	return out
}

func (f *fake) last(path string) request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i].path == path {
			return f.requests[i]
		}
	}
	return request{}
}

type memSecrets map[string]string

var memMu sync.Mutex

func (m memSecrets) Get(lib, key string) (string, error) {
	memMu.Lock()
	defer memMu.Unlock()
	v, ok := m[lib+"/"+key]
	if !ok {
		return "", fmt.Errorf("no %s: %w", key, source.ErrNoSecret)
	}
	return v, nil
}
func (m memSecrets) Set(lib, key, value string) error {
	memMu.Lock()
	defer memMu.Unlock()
	m[lib+"/"+key] = value
	return nil
}
func (m memSecrets) Delete(string) error { return nil }

func newSource(t *testing.T, f *fake, secrets memSecrets) *Source {
	lib := source.Library{ID: "jf", Kind: Kind, Name: "JF", Config: map[string]any{"url": f.URL, "username": "demo"}}
	src, err := Factory(lib, source.Env{Secrets: secrets, CacheDir: t.TempDir(), Version: "1.2.3"})
	require.NoError(t, err)
	s := src.(*Source)
	s.client.http = f.Client()
	return s
}

// The token is kept and renewed once: Jellyfin revokes the device's previous
// token on every sign-in, and a stored session belongs to the user it was made
// for.
func TestSignInIsKeptAndRenewedOnce(t *testing.T) {
	ts := testenv.NewSteps(t)
	f := newFake(t)
	secrets := memSecrets{"jf/password": ""}
	ctx := context.Background()

	_, err := newSource(ts.T, f, secrets).Album(ctx, albumID)
	require.NoError(ts, err)
	assert.Equal(ts, "tok1", secrets["jf/token"], "the token goes to the keyring")
	auth := f.last("/Users/" + userID + "/Items/" + albumID).auth
	for _, part := range []string{`MediaBrowser Client="Dux Music"`, `DeviceId="dplayer-jf"`, `Version="1.2.3"`, `Token="tok1"`} {
		assert.Contains(ts, auth, part)
	}

	// A restart reuses the stored token: no new login.
	_, err = newSource(ts.T, f, secrets).Album(ctx, albumID)
	require.NoError(ts, err)
	assert.Equal(ts, 1, f.logins)

	// A revoked token means one new login, then the call goes through.
	f.mu.Lock()
	f.token = "revoked"
	f.mu.Unlock()
	_, err = newSource(ts.T, f, secrets).Album(ctx, albumID)
	require.NoError(ts, err)
	assert.Equal(ts, 2, f.logins)
	assert.Equal(ts, "tok2", secrets["jf/token"])

	ts.Step("parallel requests with a stale token share one sign-in")
	secrets = memSecrets{"jf/password": "", "jf/token": "stale", "jf/userId": userID, "jf/sessionFor": f.URL + "\x00demo"}
	src := newSource(ts.T, f, secrets)
	f.mu.Lock()
	f.logins = 0
	f.mu.Unlock()
	var wg sync.WaitGroup
	errs := make(chan error, 9)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := src.Album(ctx, albumID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(ts, err)
	}
	assert.Equal(ts, 1, f.logins)

	ts.Step("a stale token is renewed before the player gets a stream address")
	f.mu.Lock()
	f.token = "revoked"
	f.mu.Unlock()
	fresh := newSource(ts.T, f, memSecrets{"jf/password": "", "jf/token": "stale", "jf/userId": userID, "jf/sessionFor": f.URL + "\x00demo"})
	_, err = fresh.StreamURL(ctx, "x")
	require.NoError(ts, err)
	assert.Equal(ts, 2, f.logins)

	ts.Step("another user name signs in anew")
	secrets = memSecrets{"jf/password": ""}
	_, err = newSource(ts.T, f, secrets).Album(ctx, albumID)
	require.NoError(ts, err)
	before := f.logins
	lib := source.Library{ID: "jf", Kind: Kind, Name: "JF", Config: map[string]any{"url": f.URL, "username": "someone"}}
	other, err := Factory(lib, source.Env{Secrets: secrets, CacheDir: ts.TempDir()})
	require.NoError(ts, err)
	s := other.(*Source)
	s.client.http = f.Client()
	_, err = s.Album(ctx, albumID)
	require.NoError(ts, err)
	assert.Equal(ts, before+1, f.logins)
}

func TestBrowseRecordedResponses(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, memSecrets{"jf/password": ""})
	ctx := context.Background()

	album, err := s.Album(ctx, albumID)
	require.NoError(t, err)
	assert.Equal(t, "Nemesis", album.Name)
	assert.Equal(t, "Leap Fidei", album.Artist)
	assert.True(t, album.Favorite)
	require.Len(t, album.Tracks, 1)
	gain := -4.3999996
	assert.Equal(t, source.Track{
		Library: "jf", ID: "90b750a2cec4eb338c0dab3b40b8bb13", Title: "Jellyfin", Artist: "Leap Fidei",
		ArtistID: "78e6763b3d9b58c349a58ce5eb7877c1", Album: "Nemesis", AlbumID: albumID, AlbumArtist: "Leap Fidei",
		Artists: []source.ArtistRef{{ID: "78e6763b3d9b58c349a58ce5eb7877c1", Name: "Leap Fidei"}},
		TrackNo: 10, Year: 2024, Genre: "Rap", Duration: 183.0508539, CoverID: "90b750a2cec4eb338c0dab3b40b8bb13",
		ReplayGain: &source.ReplayGain{Track: &gain}, PlayCount: 8,
		Format: "FLAC", Added: 1709287200,
	}, album.Tracks[0])

	artists, err := s.Artists(ctx)
	require.NoError(t, err)
	assert.NotEmpty(t, artists)
	assert.Equal(t, userID, f.last("/Artists/AlbumArtists").query.Get("UserId"), "the user id is filled in after sign-in")
}

// Edits name entry ids, not item ids, and an empty new playlist sends Ids as
// [], not null.
func TestPlaylistEditsUseEntryIDs(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, memSecrets{"jf/password": ""})
	ctx := context.Background()
	require.NoError(t, s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{RemoveIndexes: []int{1}, Add: []string{"x"}}))
	del := f.last("/Playlists/" + playlistID + "/Items")
	assert.Equal(t, http.MethodPost, del.method, "add comes after remove")
	assert.Equal(t, "x", del.query.Get("Ids"))
	var removed request
	for _, r := range f.requests {
		if r.method == http.MethodDelete {
			removed = r
		}
	}
	assert.Equal(t, "entry1", removed.query.Get("EntryIds"))

	require.NoError(t, s.MovePlaylistTrack(ctx, playlistID, 0, 2, nil))
	assert.Equal(t, http.MethodPost, f.last("/Playlists/"+playlistID+"/Items/entry0/Move/2").method)
	assert.Error(t, s.MovePlaylistTrack(ctx, playlistID, 0, 3, nil))
	assert.Error(t, s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{RemoveIndexes: []int{5}}))

	pl, err := s.CreatePlaylist(context.Background(), "Mix", nil)
	require.NoError(t, err)
	assert.Equal(t, "new1", pl.ID)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(f.last("/Playlists").body), &body))
	assert.Equal(t, []any{}, body["Ids"])
	assert.Equal(t, "Mix", body["Name"])
	assert.Equal(t, userID, body["UserId"])
}

// writes are the requests that change a playlist.
func (f *fake) writes() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.requests), func(r request) bool {
		return r.method == http.MethodGet || !strings.HasPrefix(r.path, "/Playlists/")
	})
}

// The client saw a b c d a. Whatever another device did to a row the edit
// names, nothing of the edit is sent.
func TestAnEditForAnOlderPlaylistIsRefused(t *testing.T) {
	ctx := context.Background()
	name := "New"
	removeC := func(s *Source) error {
		return s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{Name: &name, Add: []string{"x"}, RemoveIndexes: []int{2}, Expect: source.PlaylistRows{2: "c"}})
	}
	removeFirstA := func(s *Source) error {
		return s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{RemoveIndexes: []int{0}, Expect: source.PlaylistRows{0: "a", 4: "a"}})
	}
	moveCUp := func(s *Source) error {
		return s.MovePlaylistTrack(ctx, playlistID, 2, 0, source.PlaylistRows{2: "c", 0: "a"})
	}
	addAtEnd := func(s *Source) error {
		return s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{Add: []string{"x"}, Expect: source.PlaylistRows{4: "a", 5: ""}})
	}
	for _, tc := range []struct {
		name, now string
		edit      func(*Source) error
		writes    []string // methods; none when the edit is refused
	}{
		{"nothing changed, remove", "abcda", removeC, []string{"DELETE", "POST", "POST"}},
		{"nothing changed, move", "abcda", moveCUp, []string{"POST"}},
		{"nothing changed, a twice-listed track", "abcda", removeFirstA, []string{"DELETE"}},
		{"nothing changed, add", "abcda", addAtEnd, []string{"POST"}},
		{"only later rows changed", "abcdna", removeC, []string{"DELETE", "POST", "POST"}},
		{"track inserted before, remove", "nabcda", removeC, nil},
		{"track inserted before, move", "nabcda", moveCUp, nil},
		{"track removed before, remove", "bcda", removeC, nil},
		{"track removed before, move", "bcda", moveCUp, nil},
		{"track moved, remove", "abdca", removeC, nil},
		{"track moved, move", "abdca", moveCUp, nil},
		{"other neighbour at the target", "bacda", moveCUp, nil},
		{"one of two copies gone", "abcd", removeFirstA, nil},
		{"track added after the end", "abcdan", addAtEnd, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.adds = 1
			for _, item := range tc.now {
				f.add(string(item))
			}
			s := newSource(t, f, memSecrets{"jf/password": ""})
			err := tc.edit(s)
			var methods []string
			for _, r := range f.writes() {
				methods = append(methods, r.method)
			}
			assert.Equal(t, tc.writes, methods)
			if tc.writes == nil {
				assert.ErrorIs(t, err, source.ErrPlaylistChanged)
				return
			}
			assert.NoError(t, err)
		})
	}
}

// Where an entry has its item's id, the server would remove every copy of a
// track and always move the first one.
func TestACopyTheServerCantTellApartIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	f.sameIDs = true
	for _, item := range []string{"a", "b", "a"} {
		f.add(item)
	}
	s := newSource(t, f, memSecrets{"jf/password": ""})
	assert.ErrorIs(t, s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{RemoveIndexes: []int{2}}), errSameEntry)
	assert.ErrorIs(t, s.MovePlaylistTrack(ctx, playlistID, 2, 0, nil), errSameEntry)
	assert.Empty(t, f.writes())

	assert.NoError(t, s.MovePlaylistTrack(ctx, playlistID, 0, 1, nil))
	assert.NoError(t, s.UpdatePlaylist(ctx, playlistID, source.PlaylistEdit{RemoveIndexes: []int{0, 2}}))
	assert.Equal(t, []string{"b"}, f.items())
}

// Jellyfin takes the ids of a playlist edit in the address only, which a
// server or proxy cuts off at 8 KB.
func TestLargePlaylistEditsGoInSeveralRequests(t *testing.T) {
	const n = 250
	f := newFake(t)
	f.entries = n
	s := newSource(t, f, memSecrets{"jf/password": ""})
	var ids []string
	var positions []int
	for i := range n {
		ids = append(ids, fmt.Sprintf("%032d", i))
		positions = append(positions, i)
	}
	require.NoError(t, s.UpdatePlaylist(context.Background(), playlistID, source.PlaylistEdit{RemoveIndexes: positions, Add: ids}))

	sent := map[string][]string{}
	for _, r := range f.requests {
		if r.method == http.MethodGet || r.path != "/Playlists/"+playlistID+"/Items" {
			continue
		}
		assert.Less(t, len(r.query.Encode()), 6000, "%s is too long for a request line", r.method)
		param := map[string]string{http.MethodPost: "Ids", http.MethodDelete: "EntryIds"}[r.method]
		sent[r.method] = append(sent[r.method], strings.Split(r.query.Get(param), ",")...)
	}
	assert.Equal(t, ids, sent[http.MethodDelete])
	assert.Equal(t, ids, sent[http.MethodPost], "added in order")
}

// Taking a failed addition back never removes what was there before, also
// when the addition names one of those tracks again. Where an entry has its
// item's id, that second copy can't be told apart and stays.
func TestAHalfAddedSelectionIsTakenBack(t *testing.T) {
	ids := make([]string, 250)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032d", i)
	}
	for name, sameIDs := range map[string]bool{"own entry ids": false, "item ids": true} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.playlist, f.sameIDs, f.adds = []entry{}, sameIDs, 2
			f.add(ids[7])
			f.add("old")
			s := newSource(t, f, memSecrets{"jf/password": ""})

			require.Error(t, s.UpdatePlaylist(context.Background(), playlistID, source.PlaylistEdit{Add: ids}))
			want := []string{ids[7], "old"}
			if sameIDs {
				want = append(want, ids[7])
			}
			assert.Equal(t, want, f.items())
		})
	}
}

// A play of a deleted track is told apart from a 404 that says nothing about
// the track.
func TestScrobbleOfADeletedTrackIsNotFound(t *testing.T) {
	for name, c := range map[string]struct {
		items   string
		deleted bool
	}{
		"deleted":           {`{"Items":[],"TotalRecordCount":0}`, true},
		"still there":       {`{"Items":[{"Id":"a1","Type":"Audio"}],"TotalRecordCount":1}`, false},
		"server restarting": {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			s := newSource(t, f, memSecrets{"jf/password": ""})
			_, err := s.Album(context.Background(), albumID) // signs in
			require.NoError(t, err)
			inner := f.Config.Handler
			f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/Users/"+userID+"/PlayedItems/a1":
					w.WriteHeader(http.StatusNotFound)
				case r.URL.Path == "/Users/"+userID+"/Items" && c.items != "":
					_, _ = w.Write([]byte(c.items))
				case r.URL.Path == "/Users/"+userID+"/Items":
					w.WriteHeader(http.StatusNotFound)
				default:
					inner.ServeHTTP(w, r)
				}
			})
			err = s.Scrobble(context.Background(), "a1", time.Unix(0, 0))
			require.Error(t, err)
			assert.Equal(t, c.deleted, errors.Is(err, source.ErrNotFound), "%v", err)
		})
	}
}

// A 404 for a song's lookup says the song is gone only when the item list
// agrees: a proxy answers 404 too while the server restarts.
func TestTrackOfADeletedSongIsNotFound(t *testing.T) {
	for name, deleted := range map[string]bool{"deleted": true, "server restarting": false} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			s := newSource(t, f, memSecrets{"jf/password": ""})
			_, err := s.Album(context.Background(), albumID) // signs in
			require.NoError(t, err)
			inner := f.Config.Handler
			f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/Users/"+userID+"/Items/a1":
					w.WriteHeader(http.StatusNotFound)
				case r.URL.Path == "/Users/"+userID+"/Items" && deleted:
					_, _ = w.Write([]byte(`{"Items":[],"TotalRecordCount":0}`))
				case r.URL.Path == "/Users/"+userID+"/Items":
					w.WriteHeader(http.StatusNotFound)
				default:
					inner.ServeHTTP(w, r)
				}
			})

			_, err = s.Track(context.Background(), "a1")

			require.Error(t, err)
			assert.Equal(t, deleted, errors.Is(err, source.ErrNotFound), "%v", err)
		})
	}
}

// Stream addresses carry the token and name the formats; errors carry neither
// token nor address.
func TestStreamURLAndErrorsKeepTheTokenPrivate(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, memSecrets{"jf/password": ""})
	u, err := s.StreamURL(context.Background(), "a1")
	require.NoError(t, err)
	q, _ := url.Parse(u)
	assert.Equal(t, "tok1", q.Query().Get("ApiKey"))
	assert.Equal(t, "tok1", q.Query().Get("api_key"))

	// only the named formats play as they are, the rest is transcoded to Opus
	u, err = s.StreamURLFor(context.Background(), "a1", []string{"flac", "mp3"})
	require.NoError(t, err)
	q, _ = url.Parse(u)
	assert.Equal(t, "flac,mp3", q.Query().Get("Container"))
	assert.Equal(t, "opus", q.Query().Get("AudioCodec"))
	assert.Equal(t, "tok1", q.Query().Get("ApiKey"))

	// the original file is not transcoded
	for id, want := range map[string]string{"windows": ".m4a", "nopath": "mov,mp4,m4a,3gp"} {
		u, suffix, err := s.OriginalFileURL(context.Background(), id)
		require.NoError(t, err)
		assert.Equal(t, want, suffix)
		got, _ := url.Parse(u)
		assert.Equal(t, "/Audio/"+id+"/stream", got.Path)
		assert.Equal(t, "true", got.Query().Get("static"))
		assert.Equal(t, "tok1", got.Query().Get("ApiKey"))
		assert.Empty(t, got.Query().Get("AudioCodec"))
	}

	c, err := NewClient("http://127.0.0.1:1", "demo", "pw", "dev", "1", nil)
	require.NoError(t, err)
	c.setSession("secret-token", userID)
	err = c.get(context.Background(), "/Users/{user}/Items/abc", nil, nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-token")
	assert.NotContains(t, err.Error(), userID)
	assert.NotContains(t, err.Error(), "127.0.0.1:1/")
}

func TestSimilarTracksIsTheInstantMix(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, memSecrets{"jf/password": ""})
	ctx := context.Background()

	got, err := s.SimilarTracks(ctx, source.Track{ID: "seed1"}, 1000)
	require.NoError(t, err)
	require.NotEmpty(t, got)
	assert.Equal(t, "90b750a2cec4eb338c0dab3b40b8bb13", got[0].ID)
	q := f.last("/Items/seed1/InstantMix").query
	assert.Equal(t, userID, q.Get("UserId"))
	assert.Equal(t, "50", q.Get("Limit"), "the count is clamped")

	got, err = s.SimilarTracks(ctx, source.Track{ID: "seed1"}, 1)
	require.NoError(t, err)
	assert.Len(t, got, 1, "a server that ignores Limit is cut to n")

	f.Close()
	_, err = s.SimilarTracks(ctx, source.Track{ID: "seed1"}, 5)
	assert.Error(t, err)
}

func TestAProxyWithoutItsServerCountsAsUnreachable(t *testing.T) {
	var code atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(code.Load())) }))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "demo", "pw", "dev", "1", nil)
	require.NoError(t, err)
	c.setSession("tok", userID)
	for status, away := range map[int32]bool{502: true, 500: false} {
		code.Store(status)
		err := c.get(t.Context(), "/Users/{user}/Items/abc", nil, nil)
		require.Error(t, err)
		assert.Equal(t, away, errors.Is(source.Unreachable(err), source.ErrNoConnection), status)
	}
}

func TestPublicCoverURLHasNoToken(t *testing.T) {
	c, err := NewClient("https://jf.example.com/jellyfin", "demo", "pw", "dev", "1", nil)
	require.NoError(t, err)
	c.setSession("secret-token", userID)
	s := &Source{client: c}
	got, err := s.PublicCoverURL(context.Background(), source.Track{CoverID: albumID})
	require.NoError(t, err)
	assert.Equal(t, "https://jf.example.com/jellyfin/Items/"+albumID+"/Images/Primary?maxHeight=300&maxWidth=300", got)

	local, err := NewClient("https://192.168.1.4:8096", "demo", "pw", "dev", "1", nil)
	require.NoError(t, err)
	got, err = (&Source{client: local}).PublicCoverURL(context.Background(), source.Track{CoverID: albumID})
	require.NoError(t, err)
	assert.Empty(t, got, "Discord can't reach a server on the local network")
}

// Only a picture the server doesn't have lets another be looked for.
func TestAPictureThatIsNotThereIsToldApart(t *testing.T) {
	for status, gone := range map[int]bool{http.StatusNotFound: true, http.StatusBadGateway: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(srv.Close)
		c, err := NewClient(srv.URL, "demo", "pw", "dev", "1", nil)
		require.NoError(t, err)
		_, _, err = c.Image(t.Context(), "nothing", 0)
		require.Error(t, err)
		assert.Equal(t, gone, errors.Is(err, source.ErrNotFound), status)
	}
}
