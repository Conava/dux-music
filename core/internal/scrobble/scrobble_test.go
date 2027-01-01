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
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type memSecrets map[string]string

// guards the maps a background flush reads while a test changes them
var secretsMu, libsMu sync.Mutex

func (m memSecrets) Get(lib, key string) (string, error) {
	secretsMu.Lock()
	defer secretsMu.Unlock()
	v, ok := m[lib+"/"+key]
	if !ok {
		return "", errors.New("no secret")
	}
	return v, nil
}
func (m memSecrets) Set(lib, key, value string) error {
	secretsMu.Lock()
	defer secretsMu.Unlock()
	m[lib+"/"+key] = value
	return nil
}
func (m memSecrets) forget(lib, key string) {
	secretsMu.Lock()
	defer secretsMu.Unlock()
	delete(m, lib+"/"+key)
}
func (m memSecrets) Delete(lib string) error {
	secretsMu.Lock()
	defer secretsMu.Unlock()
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
	down  bool
	gone  string // a track deleted on the server
	// announced counts "now playing" calls.
	announced int
	// mute: the server turns out not to scrobble, which the first try shows.
	mute, muted bool
}

func (s *serverSource) set(fn func(*serverSource)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func (s *serverSource) taken() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.plays)
}

func (s *serverSource) FilterCapabilities(caps []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.muted {
		return caps
	}
	return slices.DeleteFunc(slices.Clone(caps), func(c string) bool { return c == source.CapScrobble })
}

func (s *serverSource) setDown(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = v
}

func (s *serverSource) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{}, nil
}
func (s *serverSource) NowPlaying(context.Context, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.announced++
	return nil
}
func (s *serverSource) Scrobble(_ context.Context, id string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.down:
		return errors.New("server is down")
	case s.mute:
		s.muted = true
		return source.ErrUnsupported
	case id == s.gone:
		return fmt.Errorf("scrobble: %w", source.ErrNotFound)
	}
	s.plays = append(s.plays, id)
	return nil
}

// A server that can't scrobble is still a server.
type mutedServer struct{ localSource }

func (mutedServer) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }

// libs are the configured libraries: a nil one is down, a missing one removed.
type libs map[string]source.Source

func (l libs) Get(id string) (source.Source, error) {
	libsMu.Lock()
	defer libsMu.Unlock()
	if s := l[id]; s != nil {
		return s, nil
	}
	return nil, errors.New("library is down")
}

func (l libs) Library(_ context.Context, id string) (source.Library, error) {
	libsMu.Lock()
	defer libsMu.Unlock()
	if _, ok := l[id]; !ok {
		return source.Library{}, source.ErrNotFound
	}
	return source.Library{ID: id}, nil
}

func (l libs) set(id string, s source.Source) {
	libsMu.Lock()
	defer libsMu.Unlock()
	l[id] = s
}

func (l libs) remove(id string) {
	libsMu.Lock()
	defer libsMu.Unlock()
	delete(l, id)
}

func (l libs) Uncompared(string) bool { return false }

// unchecked are libraries whose new address may not be compared yet.
type unchecked struct {
	libs
	held *atomic.Bool
}

func (u unchecked) Uncompared(string) bool { return u.held.Load() }

// Plays of a server not compared yet are kept and sent once it is.
func TestPlaysWaitForAServerNotComparedYet(t *testing.T) {
	server := &serverSource{localSource: localSource{"srv"}}
	held := &atomic.Bool{}
	held.Store(true)
	s := newTestService(t, unchecked{libs{"srv": server}, held}, &fakeServices{}, t.TempDir())

	s.report(track("srv", "song"), true, time.Time{})
	s.report(track("srv", "song"), false, time.Now())
	s.Flush()

	assert.Empty(t, server.taken())
	assert.Zero(t, server.announced)
	require.Equal(t, 1, s.Status().Queued)

	held.Store(false)
	s.Flush()

	assert.Equal(t, []string{"song"}, server.taken())
}

// Tracks names each ref after its id; a library that is down answers nothing.
func (l libs) Tracks(_ context.Context, refs []source.Ref) ([]source.Track, error) {
	if _, err := l.Get(refs[0].Library); err != nil {
		return nil, err
	}
	return []source.Track{track(refs[0].Library, refs[0].ID)}, nil
}

// fakeServices records what reaches ListenBrainz and Last.fm.
type fakeServices struct {
	mu      sync.Mutex
	lb, fm  []string
	artists []string
	offline bool
	revoked bool // ListenBrainz refuses the token
	hearts  []string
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
		if f.revoked {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.offline {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.lb = append(f.lb, body.ListenType+" "+body.Payload[0].Meta.Track)
		m := body.Payload[0].Meta
		f.artists = append(f.artists, fmt.Sprintf("lb %s %q", body.ListenType, m.Artist))
	})
	mux.HandleFunc("/1/metadata/lookup/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.offline {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		name := r.URL.Query().Get("recording_name")
		if name == "unknown" || r.URL.Query().Get("artist_name") != "x" {
			_, _ = w.Write([]byte("{}"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"recording_mbid": "mbid-" + name})
	})
	mux.HandleFunc("/1/feedback/recording-feedback", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MBID  string `json:"recording_mbid"`
			Score *int   `json:"score"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.offline || body.Score == nil || r.Header.Get("Authorization") != "Token good" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.hearts = append(f.hearts, fmt.Sprintf("%s %d", body.MBID, *body.Score))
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

func newTestService(t *testing.T, l Libraries, f *fakeServices, dir string) *Service {
	return New(context.Background(), testConfig(t, l, f, dir))
}

func testConfig(t *testing.T, l Libraries, f *fakeServices, dir string) Config {
	return Config{ConfigDir: dir, StateDir: dir, Libraries: l, Secrets: secrets(t, dir),
		Publish: func(string, any) {}, HTTP: &http.Client{Transport: inProcess{f.handler(t)}},
		ListenBrainzURL: "http://lb.example", LastFMURL: "http://fm.example/2.0/", LastFMAuthURL: "https://auth.example/"}
}

// inProcess answers requests without a connection, which synctest can't wait for.
type inProcess struct{ http.Handler }

func (h inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body == nil {
		r = r.Clone(r.Context())
		r.Body = http.NoBody
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result(), nil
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

func TestMain(m *testing.M) { testenv.Main(m) }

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
	l := libs{"loc": localSource{"loc"}, "gone": nil}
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
	assert.Eventually(t, func() bool { return s.Status().Queued == 1 }, testenv.Wait, 10*time.Millisecond,
		"sent what it could; the down library's play waits for it")
	lb, _ := f.take()
	assert.Equal(t, []string{"single one", "single two"}, lb)

	// Turning a destination off drops its waiting plays.
	f.setOffline(true)
	s.report(track("loc", "three"), false, time.Now())
	require.Equal(t, 2, s.Status().Queued)
	require.NoError(t, s.SetLibraryAccounts("loc", false))
	f.setOffline(false)
	assert.Eventually(t, func() bool { s.Flush(); return s.Status().Queued == 1 }, testenv.Wait, 10*time.Millisecond)
	lb, _ = f.take()
	assert.Empty(t, lb)

	q := openQueue(dir + "/" + queueFile)
	// filled by hand: a save per play is slow
	q.items = make([]pending, maxQueued)
	for range 5 {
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
	}, testenv.Wait, 10*time.Millisecond)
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
	ctx := context.Background()
	start := func(t *testing.T, builtIn bool, key, secret string, stored map[string]string) (*Service, string, error) {
		dir := t.TempDir()
		for k, v := range stored {
			secrets(t, dir)[secretsFM+"/"+k] = v
		}
		cfg := testConfig(t, libs{}, &fakeServices{}, dir)
		if builtIn {
			cfg.LastFMKey, cfg.LastFMSecret = "builtin", "shh"
		}
		s := New(ctx, cfg)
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
	l := libs{"srv": nil}
	s := newTestService(t, l, f, t.TempDir())
	require.NoError(t, s.ConnectListenBrainz(ctx, "good"))

	s.report(track("srv", "offline song"), false, time.Now())
	require.Equal(t, 1, s.Status().Queued)

	l.set("srv", server)
	s.Flush()
	lb, _ := f.take()
	assert.Equal(t, []string{"single offline song"}, lb)
	assert.Equal(t, []string{"offline song"}, server.plays)
	assert.Zero(t, s.Status().Queued)
}

// Last.fm takes no track under 30 seconds, by whatever route the play reaches it.
func TestShortTracksStayOffLastFM(t *testing.T) {
	synctest.Test(t, testShortTracksStayOffLastFM)
}

func testShortTracksStayOffLastFM(t *testing.T) {
	ctx := context.Background()
	steps := testenv.NewSteps(t)
	f := &fakeServices{}
	server := &serverSource{localSource: localSource{"srv"}}
	l := libs{"srv": server}
	s := newTestService(t, l, f, t.TempDir())
	require.NoError(steps, s.ConnectListenBrainz(ctx, "good"))
	_, err := s.StartLastFM(ctx, "key", "shh")
	require.NoError(steps, err)
	require.NoError(steps, s.FinishLastFM(ctx))
	lasting := func(title string, seconds float64) source.Track {
		tr := track("srv", title)
		tr.Duration = seconds
		return tr
	}

	steps.Step("a short play goes everywhere else")
	s.report(lasting("short", 29.9), false, time.Now())
	s.report(lasting("thirty", 30), false, time.Now())
	s.report(lasting("unknown length", 0), false, time.Now())
	lb, fm := f.take()
	assert.Equal(steps, []string{"single short", "single thirty", "single unknown length"}, lb)
	assert.Equal(steps, []string{"track.scrobble thirty", "track.scrobble unknown length"}, fm)
	assert.Equal(steps, []string{"short", "thirty", "unknown length"}, server.taken())

	steps.Step("now playing still names it")
	s.report(lasting("short", 20), true, time.Time{})
	_, fm = f.take()
	assert.Equal(steps, []string{"track.updateNowPlaying short"}, fm)

	steps.Step("a play queued while its library was down")
	l.set("srv", nil)
	s.report(lasting("queued", 20), false, time.Now())
	l.set("srv", server)
	s.Flush()
	synctest.Wait()
	lb, fm = f.take()
	assert.Equal(steps, []string{"single queued"}, lb)
	assert.Empty(steps, fm)
	assert.Zero(steps, s.Status().Queued)

	steps.Step("a play queued for a server that is replaced")
	l.set("srv", nil)
	s.report(lasting("replaced", 20), false, time.Now())
	s.DropServerPlays("srv")
	assert.Equal(steps, 1, s.Status().Queued, "for ListenBrainz alone")
	s.Flush()
	synctest.Wait()
	lb, fm = f.take()
	assert.Equal(steps, []string{"single replaced"}, lb)
	assert.Empty(steps, fm)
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

// One target that fails holds back only its own plays, and nothing but
// disconnecting an account drops what waits for it.
func TestAFailingTargetHoldsBackOnlyItsOwnPlays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		steps := testenv.NewSteps(t)
		f := &fakeServices{}
		down, up := &serverSource{localSource: localSource{"down"}}, &serverSource{localSource: localSource{"up"}}
		l := libs{"down": down, "up": up, "loc": localSource{"loc"}}
		dir := t.TempDir()
		s := newTestService(t, l, f, dir)
		require.NoError(steps, s.ConnectListenBrainz(ctx, "good"))
		_, err := s.StartLastFM(ctx, "key", "shh")
		require.NoError(steps, err)
		require.NoError(steps, s.FinishLastFM(ctx))

		steps.Step("plays wait while a server and both accounts fail")
		down.setDown(true)
		up.setDown(true)
		f.setOffline(true)
		session := secrets(t, dir)[secretsFM+"/session"]
		secrets(t, dir).forget(secretsFM, "session")
		s.report(track("down", "one"), false, time.Now())
		s.report(track("up", "two"), false, time.Now())
		s.report(track("loc", "three"), false, time.Now())
		require.Equal(steps, 8, s.Status().Queued)

		steps.Step("what can be sent goes past what can't")
		up.setDown(false)
		f.setOffline(false)
		s.Flush()
		lb, fm := f.take()
		assert.Equal(steps, []string{"single one", "single two", "single three"}, lb)
		assert.Empty(steps, fm)
		assert.Equal(steps, []string{"two"}, up.taken())
		assert.Equal(steps, 4, s.Status().Queued, "one for the down server, three for Last.fm")

		steps.Step("a removed library's plays still reach the accounts")
		f.setOffline(true)
		s.report(track("up", "four"), false, time.Now())
		// The play the server took starts a flush of its own.
		synctest.Wait()
		l.remove("up")
		f.setOffline(false)
		s.Flush()
		lb, _ = f.take()
		assert.Equal(steps, []string{"single four"}, lb)
		l.set("up", up)

		steps.Step("a refused token keeps the plays")
		f.mu.Lock()
		f.revoked = true
		f.mu.Unlock()
		s.report(track("loc", "five"), false, time.Now())
		s.Flush()
		f.mu.Lock()
		f.revoked = false
		f.mu.Unlock()
		f.take()
		s.Flush()
		lb, _ = f.take()
		assert.Equal(steps, []string{"single five"}, lb)

		steps.Step("Last.fm gets its plays once it signs in again, each once")
		require.NoError(steps, secrets(t, dir).Set(secretsFM, "session", session))
		s.Flush()
		_, fm = f.take()
		assert.Equal(steps, []string{"track.scrobble one", "track.scrobble two", "track.scrobble three", "track.scrobble four", "track.scrobble five"}, fm)

		steps.Step("disconnecting drops that account's plays and no other's")
		f.setOffline(true)
		secrets(t, dir).forget(secretsFM, "session")
		s.report(track("loc", "six"), false, time.Now())
		queued := s.Status().Queued
		require.NoError(steps, s.Disconnect(ListenBrainz))
		assert.Equal(steps, queued-1, s.Status().Queued)
		f.setOffline(false)
		s.Flush()
		lb, _ = f.take()
		assert.Empty(steps, lb)

		steps.Step("a dead server's play is still there when it returns")
		down.setDown(false)
		s.Flush()
		assert.Equal(steps, []string{"one"}, down.taken())
	})
}

// A play the server will never take leaves the queue without reaching either
// account a second time.
func TestAPlayTheServerWillNeverTakeLeavesTheQueue(t *testing.T) {
	ctx := context.Background()
	steps := testenv.NewSteps(t)
	f := &fakeServices{}
	server := &serverSource{localSource: localSource{"srv"}}
	l := libs{"srv": server}
	s := newTestService(t, l, f, t.TempDir())
	require.NoError(steps, s.ConnectListenBrainz(ctx, "good"))
	_, err := s.StartLastFM(ctx, "key", "shh")
	require.NoError(steps, err)
	require.NoError(steps, s.FinishLastFM(ctx))

	var lb, fm []string
	take := func() {
		a, b := f.take()
		lb, fm = append(lb, a...), append(fm, b...)
	}
	// drain flushes until queued plays are left, and what reached the accounts is exactly want.
	drain := func(queued int, want ...string) {
		assert.Eventually(steps, func() bool { s.Flush(); return s.Status().Queued == queued }, testenv.Wait, 10*time.Millisecond)
		take()
		var singles, scrobbles []string
		for _, w := range want {
			singles, scrobbles = append(singles, "single "+w), append(scrobbles, "track.scrobble "+w)
		}
		assert.Equal(steps, singles, lb)
		assert.Equal(steps, scrobbles, fm)
		lb, fm = nil, nil
	}
	play := func(title string) { s.report(track("srv", title), false, time.Now()) }

	steps.Step("a track deleted on the server doesn't hold back the next one")
	server.set(func(s *serverSource) { s.down, s.gone = true, "deleted" })
	play("deleted")
	play("kept")
	server.set(func(s *serverSource) { s.down = false })
	drain(0, "deleted", "kept")
	assert.Equal(steps, []string{"kept"}, server.taken())

	steps.Step("a library that is only down keeps its plays")
	server.set(func(s *serverSource) { s.down = true })
	play("server down")
	l.set("srv", nil)
	play("library down")
	drain(2, "server down")

	steps.Step("once it is removed, the accounts get what they haven't had, each once")
	f.setOffline(true) // ListenBrainz only
	l.remove("srv")
	assert.Eventually(steps, func() bool {
		s.Flush()
		take()
		return len(fm) == 1 && s.Status().Queued == 1
	}, testenv.Wait, 10*time.Millisecond)
	f.setOffline(false)
	drain(0, "library down")

	steps.Step("a server that turns out not to scrobble doesn't repeat the play")
	l.set("srv", server)
	server.set(func(s *serverSource) { s.down, s.mute = false, true })
	play("unsupported")
	drain(0, "unsupported")
}

// slowServer holds every scrobble until release closes.
type slowServer struct {
	*serverSource
	release chan struct{}
}

func (s slowServer) Scrobble(ctx context.Context, id string, at time.Time) error {
	<-s.release
	return s.serverSource.Scrobble(ctx, id, at)
}

// The network can come back while a resend is still running, past the plays it
// has already given up on.
func TestASignalDuringAResendRunsItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeServices{}
		srv := &serverSource{localSource: localSource{"srv"}}
		l := libs{"srv": srv, "loc": localSource{"loc"}}
		s := newTestService(t, l, f, t.TempDir())
		require.NoError(t, s.ConnectListenBrainz(context.Background(), "good"))
		f.setOffline(true)
		srv.setDown(true)
		s.report(track("loc", "one"), false, time.Now())
		s.report(track("srv", "two"), false, time.Now())
		require.Equal(t, 3, s.Status().Queued)

		srv.setDown(false)
		release := make(chan struct{})
		l.set("srv", slowServer{srv, release})
		go s.Flush()
		synctest.Wait()
		f.setOffline(false)
		s.Flush()
		close(release)
		synctest.Wait()

		assert.Zero(t, s.Status().Queued)
		lb, _ := f.take()
		assert.Equal(t, []string{"single one", "single two"}, lb)
	})
}

// A library whose server is another one now takes its waiting plays with it:
// the ids they name are the old server's. The accounts still get theirs.
func TestPlaysOfAReplacedServerAreDropped(t *testing.T) {
	server := &serverSource{localSource: localSource{"srv"}}
	other := &serverSource{localSource: localSource{"other"}}
	held := &atomic.Bool{}
	held.Store(true)
	l := libs{"srv": server, "other": other}
	f := &fakeServices{}
	s := newTestService(t, unchecked{l, held}, f, t.TempDir())
	require.NoError(t, s.ConnectListenBrainz(context.Background(), "good"))
	f.setOffline(true)
	s.report(track("srv", "held"), false, time.Now())
	s.report(track("other", "of another library"), false, time.Now())
	l.remove("srv")
	s.report(track("srv", "while down"), false, time.Now())
	l.set("srv", server)

	s.DropServerPlays("srv")
	held.Store(false)
	f.setOffline(false)
	s.Flush()

	assert.Empty(t, server.taken())
	assert.Equal(t, []string{"of another library"}, other.taken())
	lb, _ := f.take()
	assert.ElementsMatch(t, []string{"single held", "single of another library", "single while down"}, lb)
	assert.Zero(t, s.Status().Queued)
}

func TestDroppingAServersPlaysWhilePlaysAreKeptDoesNotHang(t *testing.T) {
	l := libs{"srv": &serverSource{localSource: localSource{"srv"}}}
	s := newTestService(t, l, &fakeServices{}, t.TempDir())
	l.remove("srv") // its plays are kept for later
	var work sync.WaitGroup
	var kept atomic.Bool
	work.Go(func() {
		defer kept.Store(true)
		for i := range 2000 {
			s.report(track("srv", "x"), false, time.Unix(int64(i), 0))
		}
	})
	work.Go(func() {
		for !kept.Load() {
			s.DropServerPlays("srv")
		}
	})
	done := make(chan struct{})
	go func() { work.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(testenv.Wait):
		t.Fatal("deadlock")
	}
}
