package scrobble

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/lastfm"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

type memSecrets map[string]string

func (m memSecrets) Get(lib, key string) (string, error) {
	v, ok := m[lib+"/"+key]
	if !ok {
		return "", errors.New("no secret")
	}
	return v, nil
}
func (m memSecrets) Set(lib, key, value string) error { m[lib+"/"+key] = value; return nil }
func (m memSecrets) Delete(lib string) error {
	for k := range m {
		if len(k) > len(lib) && k[:len(lib)+1] == lib+"/" {
			delete(m, k)
		}
	}
	return nil
}

type localSource struct{ id string }

func (s localSource) Library() source.Library                             { return source.Library{ID: s.id} }
func (s localSource) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s localSource) StreamURL(context.Context, string) (string, error)   { return "/music/x.flac", nil }
func (s localSource) Close() error                                        { return nil }

type serverSource struct {
	localSource
	mu    sync.Mutex
	plays []string
}

func (s *serverSource) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{}, nil
}
func (s *serverSource) NowPlaying(context.Context, string) error { return nil }
func (s *serverSource) Scrobble(_ context.Context, id string, _ time.Time) error {
	s.mu.Lock()
	s.plays = append(s.plays, id)
	s.mu.Unlock()
	return nil
}

// A server that can't scrobble is still a server.
type mutedServer struct{ localSource }

func (mutedServer) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }

type libs map[string]source.Source

func (l libs) Get(id string) (source.Source, error) {
	if s, ok := l[id]; ok {
		return s, nil
	}
	return nil, errors.New("library is down")
}

// fakeServices records what reaches ListenBrainz and Last.fm.
type fakeServices struct {
	mu      sync.Mutex
	lb, fm  []string
	artists []string
	offline bool
}

func (f *fakeServices) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/1/validate-token", func(w http.ResponseWriter, r *http.Request) {
		valid := r.Header.Get("Authorization") == "Token good"
		_ = json.NewEncoder(w).Encode(map[string]any{"valid": valid, "user_name": "ann"})
	})
	mux.HandleFunc("/1/submit-listens", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ListenType string `json:"listen_type"`
			Payload    []struct {
				Meta struct {
					Track  string `json:"track_name"`
					Artist string `json:"artist_name"`
				} `json:"track_metadata"`
			} `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.offline {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.lb = append(f.lb, body.ListenType+" "+body.Payload[0].Meta.Track)
		m := body.Payload[0].Meta
		f.artists = append(f.artists, fmt.Sprintf("lb %s %q", body.ListenType, m.Artist))
	})
	mux.HandleFunc("/2.0/", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		p := r.Form
		// Last.fm's signature, computed here on its own.
		var names []string
		for k := range p {
			if k != "format" && k != "api_sig" {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		s := ""
		for _, k := range names {
			s += k + p.Get(k)
		}
		sum := md5.Sum([]byte(s + "shh"))
		if p.Get("api_sig") != hex.EncodeToString(sum[:]) {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": 13, "message": "Invalid method signature supplied"})
			return
		}
		switch p.Get("method") {
		case "auth.getToken":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok"})
		case "auth.getSession":
			_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"name": "bob", "key": "sess"}})
		case "track.scrobble", "track.updateNowPlaying":
			if p.Get("sk") != "sess" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 9, "message": "Invalid session key"})
				return
			}
			if p.Get("method") == "track.scrobble" && p.Get("track") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 6, "message": "Invalid parameters"})
				return
			}
			f.mu.Lock()
			f.fm = append(f.fm, p.Get("method")+" "+p.Get("track"))
			f.artists = append(f.artists, "fm "+p.Get("method")+" "+p.Get("artist"))
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	})
	return mux
}

func (f *fakeServices) setOffline(v bool) {
	f.mu.Lock()
	f.offline = v
	f.mu.Unlock()
}

func (f *fakeServices) take() (lb, fm []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lb, fm = f.lb, f.fm
	f.lb, f.fm = nil, nil
	return lb, fm
}

func newTestService(t *testing.T, l libs, f *fakeServices, dir string) *Service {
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	return New(context.Background(), Config{ConfigDir: dir, StateDir: dir, Libraries: l, Secrets: secrets(t, dir),
		Publish: func(string, any) {}, ListenBrainzURL: srv.URL, LastFMURL: srv.URL + "/2.0/", LastFMAuthURL: "https://auth.example/"})
}

var secretStores = map[string]memSecrets{}

func secrets(t *testing.T, dir string) memSecrets {
	if s, ok := secretStores[dir]; ok {
		return s
	}
	s := memSecrets{}
	secretStores[dir] = s
	t.Cleanup(func() { delete(secretStores, dir) })
	return s
}

func track(lib, title string) source.Track {
	return source.Track{Library: lib, ID: title, Title: title, Artist: "x", Duration: 200}
}

func TestPlaysGoToTheRightPlace(t *testing.T) {
	ctx := context.Background()
	f := &fakeServices{}
	server := &serverSource{localSource: localSource{"srv"}}
	s := newTestService(t, libs{"loc": localSource{"loc"}, "srv": server, "mute": mutedServer{localSource{"mute"}}}, f, t.TempDir())

	require.Error(t, s.ConnectListenBrainz(ctx, "bad"))
	require.NoError(t, s.ConnectListenBrainz(ctx, "good"))
	page, err := s.StartLastFM(ctx, "key", "shh")
	require.NoError(t, err)
	assert.Equal(t, "https://auth.example/?api_key=key&token=tok", page)
	require.NoError(t, s.FinishLastFM(ctx))
	assert.Equal(t, "bob", s.Status().LastFM.User)

	s.report(track("loc", "local song"), false, time.Now())
	s.report(track("srv", "server song"), false, time.Now())
	s.report(track("mute", "unscrobbled server song"), false, time.Now())
	lb, fm := f.take()
	assert.Equal(t, []string{"single local song", "single server song", "single unscrobbled server song"}, lb)
	assert.Equal(t, []string{"track.scrobble local song", "track.scrobble server song", "track.scrobble unscrobbled server song"}, fm)
	assert.Equal(t, []string{"server song"}, server.plays, "the server hears of its plays as well")

	require.NoError(t, s.SetLibraryAccounts("srv", false))
	s.report(track("srv", "kept on the server"), false, time.Now())
	lb, fm = f.take()
	assert.Empty(t, lb)
	assert.Empty(t, fm)
	assert.Equal(t, []string{"server song", "kept on the server"}, server.plays)
	require.NoError(t, s.SetLibraryAccounts("srv", true))

	require.NoError(t, s.SetLibraryServer("srv", false))
	s.report(track("srv", "accounts only"), false, time.Now())
	lb, fm = f.take()
	assert.Equal(t, []string{"single accounts only"}, lb)
	assert.Equal(t, []string{"track.scrobble accounts only"}, fm)
	assert.Equal(t, []string{"server song", "kept on the server"}, server.plays, "the server doesn't hear of it")

	require.NoError(t, s.SetLibraryAccounts("srv", false))
	s.report(track("srv", "nowhere"), false, time.Now())
	lb, fm = f.take()
	assert.Empty(t, lb)
	assert.Empty(t, fm)
	assert.Equal(t, []string{"server song", "kept on the server"}, server.plays)

	require.NoError(t, s.SetLibraryAccounts("loc", false))
	s.report(track("loc", "muted library"), false, time.Now())
	lb, fm = f.take()
	assert.Empty(t, lb)
	assert.Empty(t, fm)
}

// The old lists become the two switches: a library that was off reports
// nowhere, a server-only one keeps its server. Keys this version doesn't
// know survive a save.
func TestLibrarySwitchesMigrate(t *testing.T) {
	cases := []struct {
		name                 string
		file                 string
		noServer, noAccounts []string
	}{
		{"library off", `{"disabledLibraries":["a"]}`, []string{"a"}, []string{"a"}},
		{"server only", `{"serverOnlyLibraries":["b"]}`, []string{}, []string{"b"}},
		{"both lists", `{"disabledLibraries":["a"],"serverOnlyLibraries":["a","b"]}`, []string{"a"}, []string{"a", "b"}},
		{"current format", `{"noServerLibraries":["c"],"noAccountsLibraries":["d"]}`, []string{"c"}, []string{"d"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, settingsFile)
			var raw map[string]any
			require.NoError(t, json.Unmarshal([]byte(c.file), &raw))
			raw["future"] = "kept"
			data, err := json.Marshal(raw)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, data, 0o600))

			s := newTestService(t, libs{}, &fakeServices{}, dir)
			st := s.Status()
			assert.Equal(t, c.noServer, st.NoServerLibraries)
			assert.ElementsMatch(t, c.noAccounts, st.NoAccountsLibraries)

			require.NoError(t, s.SetLibraryServer("other", true))
			data, err = os.ReadFile(file)
			require.NoError(t, err)
			var saved map[string]any
			require.NoError(t, json.Unmarshal(data, &saved))
			assert.Equal(t, "kept", saved["future"])
			assert.NotContains(t, saved, "disabledLibraries")
			assert.NotContains(t, saved, "serverOnlyLibraries")
			assert.Equal(t, st.NoServerLibraries, newTestService(t, libs{}, &fakeServices{}, dir).Status().NoServerLibraries)
			assert.ElementsMatch(t, c.noAccounts, newTestService(t, libs{}, &fakeServices{}, dir).Status().NoAccountsLibraries)
		})
	}
}

func TestFailedPlaysWaitAndSurviveARestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	f := &fakeServices{}
	l := libs{"loc": localSource{"loc"}}
	s := newTestService(t, l, f, dir)
	require.NoError(t, s.ConnectListenBrainz(ctx, "good"))

	f.setOffline(true)
	s.report(track("loc", "one"), false, time.Now())
	s.report(track("loc", "two"), false, time.Now())
	s.report(track("gone", "on a library that is down"), false, time.Now())
	assert.Equal(t, 3, s.Status().Queued)

	f.setOffline(false)
	// A new service retries the saved queue at start.
	s = newTestService(t, l, f, dir)
	assert.Eventually(t, func() bool { return s.Status().Queued == 1 }, 5*time.Second, 10*time.Millisecond,
		"sent what it could; the down library's play waits for it")
	lb, _ := f.take()
	assert.Equal(t, []string{"single one", "single two"}, lb)

	// Turning a destination off drops its waiting plays.
	f.setOffline(true)
	s.report(track("loc", "three"), false, time.Now())
	require.Equal(t, 2, s.Status().Queued)
	require.NoError(t, s.SetLibraryAccounts("loc", false))
	f.setOffline(false)
	assert.Eventually(t, func() bool { s.Flush(); return s.Status().Queued == 1 }, 5*time.Second, 10*time.Millisecond)
	lb, _ = f.take()
	assert.Empty(t, lb)

	q := openQueue(dir + "/" + queueFile)
	for range maxQueued + 5 {
		q.add(pending{Target: ListenBrainz})
	}
	assert.Equal(t, maxQueued, q.len())
}

// Now playing goes out once per track start, also when repeat one starts
// the track over; played plays come from the player's played event.
func TestNowPlaying(t *testing.T) {
	f := &fakeServices{}
	s := newTestService(t, libs{"loc": localSource{"loc"}}, f, t.TempDir())
	require.NoError(t, s.ConnectListenBrainz(context.Background(), "good"))
	a, b := track("loc", "a"), track("loc", "b")
	s.PlayerStatus(player.Status{State: player.StatePaused, Track: &a})
	s.PlayerStatus(player.Status{State: player.StatePlaying, Track: &a})
	s.PlayerStatus(player.Status{State: player.StatePaused, Track: &a, Position: 10})
	s.PlayerStatus(player.Status{State: player.StatePlaying, Track: &a, Position: 10})
	for pos := 11.0; pos < 60; pos++ {
		s.Position(pos)
	}
	s.Position(0.5)
	s.PlayerStatus(player.Status{State: player.StatePlaying, Track: &b})
	s.Played(b, time.Now())
	var got []string
	assert.Eventually(t, func() bool {
		lb, _ := f.take()
		got = append(got, lb...)
		return len(got) >= 4
	}, 5*time.Second, 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	late, _ := f.take()
	got = append(got, late...)
	sort.Strings(got)
	assert.Equal(t, []string{"playing_now a", "playing_now a", "playing_now b", "single b"}, got)
}

// A play the server took shows in its index at once; a play that only went
// to the online services isn't the index's business.
func TestServerPlayIsCounted(t *testing.T) {
	f := &fakeServices{}
	server := &serverSource{localSource: localSource{"srv"}}
	s := newTestService(t, libs{"srv": server, "loc": localSource{"loc"}}, f, t.TempDir())
	var counted []string
	s.cfg.Counted = func(_ context.Context, lib, id string, _ time.Time) { counted = append(counted, lib+"/"+id) }
	s.report(track("srv", "song"), false, time.Now())
	s.report(track("loc", "other"), false, time.Now())
	assert.Equal(t, []string{"srv/song"}, counted)
}

func TestLastFMBuiltInAccount(t *testing.T) {
	old, oldSecret := lastfm.APIKey, lastfm.APISecret
	t.Cleanup(func() { lastfm.APIKey, lastfm.APISecret = old, oldSecret })
	ctx := context.Background()
	start := func(t *testing.T, builtIn bool, key, secret string, stored map[string]string) (*Service, string, error) {
		lastfm.APIKey, lastfm.APISecret = "", ""
		if builtIn {
			lastfm.APIKey, lastfm.APISecret = "builtin", "shh"
		}
		dir := t.TempDir()
		for k, v := range stored {
			secrets(t, dir)[secretsFM+"/"+k] = v
		}
		s := newTestService(t, libs{}, &fakeServices{}, dir)
		page, err := s.StartLastFM(ctx, key, secret)
		return s, page, err
	}

	t.Run("built-in", func(t *testing.T) {
		s, page, err := start(t, true, "", "", nil)
		require.NoError(t, err)
		assert.Equal(t, "https://auth.example/?api_key=builtin&token=tok", page)
		assert.True(t, s.Status().LastFMBuiltIn)
		require.NoError(t, s.FinishLastFM(ctx))
		assert.True(t, s.Status().LastFM.Connected)
	})
	t.Run("own key wins", func(t *testing.T) {
		s, page, err := start(t, true, "mine", "shh", nil)
		require.NoError(t, err)
		assert.Equal(t, "https://auth.example/?api_key=mine&token=tok", page)
		require.NoError(t, s.FinishLastFM(ctx))
		k, err := s.apiKeys()
		require.NoError(t, err)
		assert.Equal(t, "mine", k.key)
	})
	stale := map[string]string{"apiKey": "old", "apiSecret": "old2"}
	t.Run("an abandoned built-in sign-in keeps the own key", func(t *testing.T) {
		s, _, err := start(t, true, "", "", stale)
		require.NoError(t, err)
		k, err := s.apiKeys()
		require.NoError(t, err)
		assert.Equal(t, "old", k.key)
	})
	t.Run("a finished built-in sign-in replaces the own key", func(t *testing.T) {
		s, _, err := start(t, true, "", "", stale)
		require.NoError(t, err)
		require.NoError(t, s.FinishLastFM(ctx))
		k, err := s.fmKeys()
		require.NoError(t, err)
		assert.Equal(t, "builtin", k.key)
		assert.Equal(t, "sess", k.session)
	})
	t.Run("none", func(t *testing.T) {
		s, _, err := start(t, false, "", "", nil)
		require.Error(t, err)
		assert.False(t, s.Status().LastFMBuiltIn)
	})
}

// A play from a library that was down goes wherever that library's plays go once it is back.
func TestPlayFromADownLibraryReachesEveryTarget(t *testing.T) {
	ctx := context.Background()
	f := &fakeServices{}
	server := &serverSource{localSource: localSource{"srv"}}
	l := libs{}
	s := newTestService(t, l, f, t.TempDir())
	require.NoError(t, s.ConnectListenBrainz(ctx, "good"))

	s.report(track("srv", "offline song"), false, time.Now())
	require.Equal(t, 1, s.Status().Queued)

	l["srv"] = server
	s.Flush()
	lb, _ := f.take()
	assert.Equal(t, []string{"single offline song"}, lb)
	assert.Equal(t, []string{"offline song"}, server.plays)
	assert.Zero(t, s.Status().Queued)
}

func TestServicesGetTheRightArtist(t *testing.T) {
	ctx := context.Background()
	two := track("loc", "duo")
	two.Artist = "Galactixx • Zany"
	two.Artists = []source.ArtistRef{{Name: "Galactixx"}, {Name: "Zany"}}
	bare := track("loc", "bare")
	bare.Artist = "Galactixx • Zany"
	solo := track("loc", "solo")
	solo.Artist = "Solo"

	cases := []struct {
		name string
		tr   source.Track
		want []string
	}{
		{"two artists", two, []string{
			`lb single "Galactixx, Zany"`, "fm track.scrobble Galactixx",
			`lb playing_now "Galactixx, Zany"`, "fm track.updateNowPlaying Galactixx"}},
		{"no artist list", bare, []string{
			`lb single "Galactixx, Zany"`, "fm track.scrobble Galactixx • Zany",
			`lb playing_now "Galactixx, Zany"`, "fm track.updateNowPlaying Galactixx • Zany"}},
		{"one artist", solo, []string{
			`lb single "Solo"`, "fm track.scrobble Solo",
			`lb playing_now "Solo"`, "fm track.updateNowPlaying Solo"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeServices{}
			s := newTestService(t, libs{"loc": localSource{"loc"}}, f, t.TempDir())
			require.NoError(t, s.ConnectListenBrainz(ctx, "good"))
			_, err := s.StartLastFM(ctx, "key", "shh")
			require.NoError(t, err)
			require.NoError(t, s.FinishLastFM(ctx))
			s.report(c.tr, false, time.Now())
			s.report(c.tr, true, time.Now())
			f.mu.Lock()
			defer f.mu.Unlock()
			assert.ElementsMatch(t, c.want, f.artists)
		})
	}
}

func TestLastFMSessionCheck(t *testing.T) {
	ctx := context.Background()
	f := &fakeServices{}
	dir := t.TempDir()
	s := newTestService(t, libs{}, f, dir)
	_, err := s.StartLastFM(ctx, "key", "shh")
	require.NoError(t, err)
	require.NoError(t, s.FinishLastFM(ctx))

	user, err := s.Test(ctx, LastFM)
	require.NoError(t, err)
	assert.Equal(t, "bob", user)

	secrets(t, dir)[secretsFM+"/session"] = "revoked"
	_, err = s.Test(ctx, LastFM)
	assert.EqualError(t, err, "Last.fm: Invalid session key (9)")

	_, fm := f.take()
	assert.Empty(t, fm, "a check records nothing")
}

// connected signs both accounts in without their sign-in flows.
func connected(t *testing.T, s *Service) {
	require.NoError(t, s.update(func(st *Settings) {
		st.ListenBrainz = Account{Connected: true, Enabled: true}
		st.LastFM = Account{Connected: true, Enabled: true}
	}))
}

func TestAccountsModeDecidesTheTargets(t *testing.T) {
	sources := libs{
		"loc":  localSource{"loc"},
		"srv":  &serverSource{localSource: localSource{"srv"}},
		"off":  &serverSource{localSource: localSource{"off"}},
		"mute": mutedServer{localSource{"mute"}},
	}
	accounts := []string{ListenBrainz, LastFM}
	server := []string{targetLibrary}
	both := []string{targetLibrary, ListenBrainz, LastFM}
	var none []string
	cases := []struct {
		name, mode, library string
		on, off             []string // with the library's account switch on and off
	}{
		{"per library, local", "library", "loc", accounts, none},
		{"per library, reporting server", "library", "srv", both, server},
		{"per library, server reporting switched off", "library", "off", accounts, none},
		{"per library, server without scrobbling", "library", "mute", accounts, none},
		{"all, local", "all", "loc", accounts, accounts},
		{"all, reporting server", "all", "srv", both, both},
		{"all, server reporting switched off", "all", "off", accounts, accounts},
		{"all, server without scrobbling", "all", "mute", accounts, accounts},
		{"serverless, local", "serverless", "loc", accounts, accounts},
		{"serverless, reporting server", "serverless", "srv", server, server},
		{"serverless, server reporting switched off", "serverless", "off", accounts, accounts},
		{"serverless, server without scrobbling", "serverless", "mute", accounts, accounts},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestService(t, sources, &fakeServices{}, t.TempDir())
			connected(t, s)
			require.NoError(t, s.SetLibraryServer("off", false))
			require.NoError(t, s.SetAccountsMode(c.mode))
			assert.Equal(t, c.on, s.targets(sources[c.library], c.library), "account switch on")
			require.NoError(t, s.SetLibraryAccounts(c.library, false))
			assert.Equal(t, c.off, s.targets(sources[c.library], c.library), "account switch off")
		})
	}
}

// A play waits either for ListenBrainz (queued with its library up) or, its
// library down, for whatever then takes it.
func TestQueuedPlaysFollowTheModeInForce(t *testing.T) {
	cases := []struct {
		name          string
		before, after string // the mode when the play happens and when it is retried
		serverOff     bool
		accountsOff   bool // the library's account switch
		downAtPlay    bool
		downAtRetry   bool // down for a first retry, then back
		reporting     bool // the server can scrobble
		sent          []string
		serverPlays   []string
	}{
		{name: "serverless drops a reporting server's play", after: "serverless", reporting: true},
		{name: "serverless sends the play of a server without scrobbling", after: "serverless", sent: []string{"single song"}},
		{name: "serverless sends the play of a server that isn't told", after: "serverless", reporting: true, serverOff: true,
			sent: []string{"single song"}},
		{name: "serverless waits for a down library to say what it reports", after: "serverless", reporting: true, downAtRetry: true},
		{name: "per library drops what the switch turns off", after: "library", accountsOff: true, reporting: true},
		{name: "all ignores the switch", after: "all", accountsOff: true, reporting: true, sent: []string{"single song"}},
		{name: "queued while down, serverless, reporting server", before: "serverless", after: "serverless", downAtPlay: true,
			reporting: true, serverPlays: []string{"song"}},
		{name: "queued while down, serverless, server without scrobbling", before: "serverless", after: "serverless", downAtPlay: true,
			sent: []string{"single song"}},
		{name: "queued while down with both switches off, all", before: "all", after: "all", serverOff: true, accountsOff: true,
			downAtPlay: true, reporting: true, sent: []string{"single song"}},
		{name: "queued while down with both switches off, serverless", before: "serverless", after: "serverless", serverOff: true,
			accountsOff: true, downAtPlay: true, reporting: true, sent: []string{"single song"}},
		{name: "nothing takes it, so it isn't queued", before: "library", after: "all", serverOff: true, accountsOff: true,
			downAtPlay: true, reporting: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeServices{}
			server := &serverSource{localSource: localSource{"srv"}}
			var src source.Source = server
			if !c.reporting {
				src = mutedServer{localSource{"srv"}}
			}
			l := libs{}
			s := newTestService(t, l, f, t.TempDir())
			require.NoError(t, s.ConnectListenBrainz(context.Background(), "good"))
			require.NoError(t, s.SetLibraryServer("srv", !c.serverOff))
			require.NoError(t, s.SetLibraryAccounts("srv", !c.accountsOff))
			if c.downAtPlay {
				require.NoError(t, s.SetAccountsMode(c.before))
				s.report(track("srv", "song"), false, time.Now())
			} else {
				s.queue.add(pending{Target: ListenBrainz, Listen: listenOf(track("srv", "song"), time.Now())})
			}

			require.NoError(t, s.SetAccountsMode(c.after))
			if c.downAtRetry {
				s.Flush()
				require.Equal(t, 1, s.Status().Queued, "kept while the library is down")
			}
			l["srv"] = src
			s.Flush()
			lb, _ := f.take()
			assert.Equal(t, c.sent, lb)
			assert.Equal(t, c.serverPlays, server.plays)
			assert.Zero(t, s.Status().Queued)
		})
	}
}

func TestAccountsModeIsSaved(t *testing.T) {
	cases := []struct {
		name, file, set, want, saved string
		refused                      bool
	}{
		{name: "absent", file: `{}`, want: "library"},
		{name: "empty", file: `{"accountsMode":""}`, want: "library"},
		{name: "unknown stays in the file", file: `{"accountsMode":"weekly"}`, want: "library", saved: "weekly"},
		{name: "all", file: `{}`, set: "all", want: "all", saved: "all"},
		{name: "serverless", file: `{}`, set: "serverless", want: "serverless", saved: "serverless"},
		{name: "back to per library", file: `{"accountsMode":"all"}`, set: "library", want: "library", saved: "library"},
		{name: "invalid", file: `{"accountsMode":"all"}`, set: "none", want: "all", saved: "all", refused: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, settingsFile)
			require.NoError(t, os.WriteFile(file, []byte(c.file), 0o600))
			s := newTestService(t, libs{}, &fakeServices{}, dir)
			if c.set != "" {
				assert.Equal(t, c.refused, s.SetAccountsMode(c.set) != nil)
			}
			require.NoError(t, s.SetLibraryServer("other", true)) // any save

			data, err := os.ReadFile(file)
			require.NoError(t, err)
			var saved struct {
				Mode string `json:"accountsMode"`
			}
			require.NoError(t, json.Unmarshal(data, &saved))
			assert.Equal(t, c.saved, saved.Mode)
			assert.Equal(t, c.want, newTestService(t, libs{}, &fakeServices{}, dir).Status().AccountsMode)
		})
	}
}
