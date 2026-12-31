package ytmusic

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/playreport"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/stream"
)

// reportServer answers the player request and the two tracking addresses. The
// reply has the shape the web app gets; it was written by hand, not recorded.
type reportServer struct {
	*httptest.Server
	mu           sync.Mutex
	status       string
	reason       string
	playbackURL  string
	playerStatus int
	pingStatus   int
	signedOut    bool
	player       []*http.Request
	pings        []*http.Request
	// accounts are the items of the account switcher as Google account 0 sees
	// it; lists counts how often it was asked for.
	accounts   []map[string]any
	lists      []*http.Request
	listStatus int
	history    []string
	// languages are what the player requests asked in; silent is a path that
	// gets no answer.
	languages []string
	subreason string
	silent    string
	silenced  int
}

// switcherItem is one account of the switcher.
func switcherItem(name, handle, gaia, page string) map[string]any {
	tokens := []any{
		map[string]any{"accountStateToken": map[string]any{"obfuscatedGaiaId": gaia}},
		map[string]any{"accountSigninToken": map[string]any{"signinUrl": "https://music.youtube.com/signin?authuser=0"}},
	}
	if page != "" {
		tokens = append(tokens, map[string]any{"pageIdToken": map[string]any{"pageId": page}})
	}
	return map[string]any{"accountItem": map[string]any{"accountName": map[string]any{"simpleText": name}, "channelHandle": map[string]any{"simpleText": handle},
		"serviceEndpoint": map[string]any{"selectActiveIdentityEndpoint": map[string]any{"supportedTokens": tokens}}}}
}

func (s *reportServer) sent() (lists, players, pings int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lists), len(s.player), len(s.pings)
}

func newReportServer(t *testing.T) *reportServer {
	t.Helper()
	s := &reportServer{status: "OK", playbackURL: "https://s.youtube.com/api/stats/playback?docid=abc&ei=secret",
		accounts: []map[string]any{switcherItem("Me", "@me", "g1", ""), switcherItem("Brand", "@brand", "g1", "123")}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if r.URL.Path == s.silent {
			s.silenced++
			s.mu.Unlock()
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		defer s.mu.Unlock()
		loggedInReply := map[string]any{"serviceTrackingParams": []any{map[string]any{"params": []any{map[string]any{"key": "logged_in", "value": "1"}}}}}
		switch r.URL.Path {
		case "/youtubei/v1/account/accounts_list":
			s.lists = append(s.lists, r)
			if s.listStatus != 0 {
				w.WriteHeader(s.listStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": s.accounts})
			return
		case "/youtubei/v1/browse":
			rows := []any{}
			for _, id := range s.history {
				rows = append(rows, map[string]any{"musicResponsiveListItemRenderer": map[string]any{"playlistItemData": map[string]any{"videoId": id}}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"responseContext": loggedInReply, "contents": rows})
			return
		}
		if r.URL.Path != "/youtubei/v1/player" {
			s.pings = append(s.pings, r)
			if s.pingStatus != 0 {
				w.Header().Set("Retry-After", "7200")
				w.WriteHeader(s.pingStatus)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.player = append(s.player, r)
		var asked struct {
			Context struct{ Client struct{ Hl string } }
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		s.languages = append(s.languages, asked.Context.Client.Hl)
		if s.playerStatus != 0 {
			w.WriteHeader(s.playerStatus)
			return
		}
		loggedIn := "1"
		if s.signedOut {
			loggedIn = "0"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"responseContext": map[string]any{"serviceTrackingParams": []any{map[string]any{"params": []any{map[string]any{"key": "logged_in", "value": loggedIn}}}}},
			"playabilityStatus": map[string]any{"status": s.status, "reason": s.reason, "errorScreen": map[string]any{
				"playerErrorMessageRenderer": map[string]any{"subreason": map[string]any{"runs": []any{map[string]any{"text": s.subreason}}}},
			}},
			"playbackTracking": map[string]any{
				"videostatsPlaybackUrl":  map[string]any{"baseUrl": s.playbackURL},
				"videostatsWatchtimeUrl": map[string]any{"baseUrl": "https://s.youtube.com/api/stats/watchtime?docid=abc"},
			},
		})
	}))
	t.Cleanup(s.Close)
	return s
}

func reportSource(t *testing.T, srv *reportServer, cookies string, config map[string]any) *Source {
	t.Helper()
	secrets := &coreSecrets{vals: map[string]string{}}
	if cookies != "" {
		secrets.vals["yt/"+source.SecretCookies] = cookies
	}
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true, Config: config},
		source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { conns.Delete(srv.URL) })
	t.Cleanup(func() { _ = s.Close() })
	return s
}

const reportCookies = "SID=s; SAPISID=abc"

func always() bool { return true }

// mine is a config naming the first account, with more keys over it.
func mine(more map[string]any) map[string]any {
	config := map[string]any{configAccountPage: nil, "username": "@me"}
	maps.Copy(config, more)
	return config
}

func TestAPlayIsReportedWithTheLibrarysAccount(t *testing.T) {
	srv := newReportServer(t)
	s := reportSource(t, srv, reportCookies, mine(map[string]any{configAccountPage: "123", "username": "@brand"}))
	ctx := context.Background()

	r, err := s.OpenPlayReport(ctx, "abcdefghijk", always)
	require.NoError(t, err)
	require.NoError(t, r.Heard(ctx, []source.Stretch{{From: 0, To: 30.9999}, {From: 60, To: 70.5}}, false))
	require.NoError(t, r.Heard(ctx, []source.Stretch{{From: 70.5, To: 90}}, true))

	require.Len(t, srv.player, 1)
	require.Len(t, srv.pings, 3)
	for _, req := range append(srv.player, srv.pings...) {
		assert.Equal(t, "123", req.Header.Get("X-Goog-PageId"), "the brand account on %s", req.URL.Path)
		assert.Contains(t, req.Header.Get("Authorization"), "SAPISIDHASH", req.URL.Path)
	}
	cpn := srv.pings[0].URL.Query().Get("cpn")
	assert.Len(t, cpn, 16)
	assert.Equal(t, url.Values{"docid": {"abc"}, "ei": {"secret"}, "ver": {"2"}, "c": {"WEB_REMIX"}, "cpn": {cpn}}, srv.pings[0].URL.Query())
	assert.Equal(t, "/api/stats/watchtime", srv.pings[1].URL.Path)
	assert.Equal(t, url.Values{"docid": {"abc"}, "ver": {"2"}, "c": {"WEB_REMIX"}, "cpn": {cpn}, "st": {"0,60"}, "et": {"30.999,70.5"}}, srv.pings[1].URL.Query())
	assert.Equal(t, "1", srv.pings[2].URL.Query().Get("final"))

	_, err = s.OpenPlayReport(ctx, "abcdefghijk", always)
	require.NoError(t, err)
	assert.NotEqual(t, cpn, srv.pings[3].URL.Query().Get("cpn"), "a repeat is a play of its own")
}

func TestOnlyASignedInLibraryReportsPlays(t *testing.T) {
	srv := newReportServer(t)
	assert.Contains(t, source.Capabilities(reportSource(t, srv, reportCookies, nil)), source.CapReportPlays)
	assert.NotContains(t, source.Capabilities(reportSource(t, srv, "", nil)), source.CapReportPlays)
	assert.NotContains(t, source.Capabilities(newAnonymous(reportSource(t, srv, "", nil))), source.CapReportPlays)
}

func TestFailedReportsSayHowSeriousTheyAre(t *testing.T) {
	for _, tc := range []struct {
		name    string
		set     func(*reportServer)
		config  map[string]any
		failure source.ReportFailure
		pings   int
	}{
		{name: "429", set: func(s *reportServer) { s.playerStatus = 429 }, failure: source.ReportRefused},
		{name: "403", set: func(s *reportServer) { s.playerStatus = 403 }, failure: source.ReportRefused},
		{name: "401", set: func(s *reportServer) { s.playerStatus = 401 }, failure: source.ReportSignedOut},
		{name: "server error", set: func(s *reportServer) { s.playerStatus = 500 }, failure: source.ReportDropped},
		{name: "logged out reply", set: func(s *reportServer) { s.signedOut = true }, failure: source.ReportSignedOut},
		{name: "bot check", set: func(s *reportServer) { s.status, s.reason = "LOGIN_REQUIRED", "Sign in to confirm you're not a bot" }, failure: source.ReportDistrusted},
		{name: "reload", set: func(s *reportServer) { s.status, s.reason = "UNPLAYABLE", "The page needs to be reloaded." }, failure: source.ReportDistrusted},
		{name: "content", set: func(s *reportServer) { s.status, s.reason = "UNPLAYABLE", "This content isn't available" }, failure: source.ReportUnavailable},
		{name: "age gate", set: func(s *reportServer) { s.status, s.reason = "LOGIN_REQUIRED", "Sign in to confirm your age" }, failure: source.ReportSong},
		{name: "a private song", set: func(s *reportServer) { s.status, s.reason = "LOGIN_REQUIRED", "This video is private" }, failure: source.ReportSong},
		{name: "a song that is gone", set: func(s *reportServer) { s.status, s.reason = "ERROR", "Video unavailable" }, failure: source.ReportSong},
		{name: "the block behind a harmless reason", set: func(s *reportServer) {
			s.status, s.reason, s.subreason = "UNPLAYABLE", "Video unavailable", "This content isn't available, try again later."
		}, failure: source.ReportUnavailable},
		{name: "please sign in", set: func(s *reportServer) { s.status, s.reason = "LOGIN_REQUIRED", "Please sign in" }, failure: source.ReportSong},
		{name: "an unknown reason", set: func(s *reportServer) { s.status, s.reason = "UNPLAYABLE", "Something new" }, failure: source.ReportRefused},
		{name: "no status at all", set: func(s *reportServer) { s.status = "" }, failure: source.ReportRefused},
		{name: "another host", set: func(s *reportServer) { s.playbackURL = "https://s.youtube.com.evil.test/api/stats/playback" }, failure: source.ReportNoTracking},
		{name: "plain http", set: func(s *reportServer) { s.playbackURL = "http://s.youtube.com/api/stats/playback" }, failure: source.ReportNoTracking},
		{name: "another path", set: func(s *reportServer) { s.playbackURL = "https://s.youtube.com/api/stats/delete" }, failure: source.ReportNoTracking},
		{name: "the start is refused", set: func(s *reportServer) { s.pingStatus = 429 }, failure: source.ReportRefused, pings: 1},
		{name: "the account list is refused", set: func(s *reportServer) { s.listStatus = 403 }, failure: source.ReportRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newReportServer(t)
			s := reportSource(t, srv, reportCookies, mine(tc.config))
			tc.set(srv)
			_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
			var failed *source.ReportError
			require.ErrorAs(t, err, &failed)
			assert.Equal(t, tc.failure, failed.Failure, failed.Reason)
			assert.NotContains(t, err.Error(), "secret")
			assert.LessOrEqual(t, len(srv.player), 1, "never a second try")
			assert.Len(t, srv.pings, tc.pings)
			if tc.pings == 1 {
				assert.Equal(t, "2h0m0s", failed.RetryAfter.String())
			}
		})
	}
}

// The account list is asked first, and nothing else is sent unless it shows
// that the requests act as the library's own account.
func TestOnlyACertainAccountIsReportedTo(t *testing.T) {
	key := "gg1:"
	for _, tc := range []struct {
		name    string
		config  map[string]any
		other   bool // another person is at the index by now
		reports bool
	}{
		{name: "a stored null page", config: mine(nil), reports: true},
		{name: "no page key", config: map[string]any{"username": "@me"}, reports: true},
		{name: "as stored", config: mine(map[string]any{configAccountIndex: float64(0), configAccountKey: key}), reports: true},
		{name: "a brand account", config: mine(map[string]any{configAccountPage: "123", configAccountKey: "gg1:123"}), reports: true},
		{name: "a damaged page", config: mine(map[string]any{configAccountPage: "not a page id"})},
		{name: "a page of another type", config: mine(map[string]any{configAccountPage: 7.0})},
		{name: "a negative index", config: mine(map[string]any{configAccountIndex: -1.0})},
		{name: "an index as text", config: mine(map[string]any{configAccountIndex: "1"})},
		{name: "half an index", config: mine(map[string]any{configAccountIndex: 0.5})},
		{name: "an index out of range", config: mine(map[string]any{configAccountIndex: 99.0})},
		{name: "a null index", config: mine(map[string]any{configAccountIndex: nil})},
		{name: "no id and no username", config: map[string]any{}},
		{name: "another username", config: map[string]any{"username": "@you"}},
		{name: "another person at the index", config: mine(map[string]any{configAccountKey: key}), other: true},
		{name: "another person, told by name", config: mine(nil), other: true},
		{name: "the account moved to another index", config: mine(map[string]any{configAccountIndex: 1.0, configAccountKey: key})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newReportServer(t)
			if tc.other {
				srv.accounts = []map[string]any{switcherItem("You", "@you", "g2", "")}
			}
			s := reportSource(t, srv, reportCookies, tc.config)
			for range 2 {
				_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
				assert.Equal(t, tc.reports, err == nil, "%v", err)
			}
			lists, players, pings := srv.sent()
			assert.LessOrEqual(t, lists, 1, "the list is asked once")
			if !tc.reports {
				assert.Zero(t, players+pings)
			}
		})
	}
}

func TestAFailedAccountListIsAskedAgainOnlyLater(t *testing.T) {
	srv := newReportServer(t)
	srv.listStatus = 500
	s := reportSource(t, srv, reportCookies, mine(nil))
	open := func() error {
		_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
		return err
	}
	require.Error(t, open())
	srv.listStatus = 0
	require.Error(t, open())
	lists, players, _ := srv.sent()
	assert.Equal(t, 1, lists)
	assert.Zero(t, players)

	s.own.failed = time.Now().Add(-accountRetry)
	require.NoError(t, open())
}

// The switch is asked before every request, and a refused session sends none.
func TestNoRequestLeavesWhenNotAllowed(t *testing.T) {
	for allowedRequests := range 3 {
		srv := newReportServer(t)
		s := reportSource(t, srv, reportCookies, mine(nil))
		asked := 0
		_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", func() bool {
			asked++
			return asked <= allowedRequests
		})
		require.Error(t, err)
		lists, players, pings := srv.sent()
		assert.Equal(t, allowedRequests, lists+players+pings)
	}

	srv := newReportServer(t)
	s := reportSource(t, srv, reportCookies, mine(nil))
	s.refused.Store(true)
	_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
	var failed *source.ReportError
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, source.ReportSignedOut, failed.Failure)
	lists, players, _ := srv.sent()
	assert.Zero(t, lists+players)
}

func TestTheHistoryIsReadWithTheLibrarysAccount(t *testing.T) {
	srv := newReportServer(t)
	srv.history = []string{"abcdefghijk", "bbbbbbbbbbb"}
	s := reportSource(t, srv, reportCookies, mine(nil))
	got, err := s.History(context.Background(), always)
	require.NoError(t, err)
	assert.Equal(t, srv.history, got)
	lists, _, _ := srv.sent()
	assert.Equal(t, 1, lists, "not before the account is certain")
}

// The reply's texts are read, so the request asks for English whatever the
// system speaks. What isn't known there counts against the account.
func TestThePlayerIsAskedInEnglish(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANG", "de_DE.UTF-8")
	srv := newReportServer(t)
	s := reportSource(t, srv, reportCookies, mine(nil))
	_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
	require.NoError(t, err)
	assert.Equal(t, []string{"en"}, srv.languages)
}

func TestTheAccountIsAskedAgainAfterADayAndOnAnotherNetwork(t *testing.T) {
	srv := newReportServer(t)
	var address atomic.Value
	address.Store(link.Address{V4: netip.MustParseAddr("192.0.2.1")})
	conns.Store(srv.URL, stream.NewConn(link.NewAt(func() link.Address { return address.Load().(link.Address) })))
	s := reportSource(t, srv, reportCookies, mine(nil))
	asked := func() int {
		_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
		require.NoError(t, err)
		lists, _, _ := srv.sent()
		return lists
	}
	assert.Equal(t, 1, asked())
	assert.Equal(t, 1, asked())
	s.own.at = s.own.at.Add(-accountTrusted)
	assert.Equal(t, 2, asked(), "a day later")
	address.Store(link.Address{V4: netip.MustParseAddr("198.51.100.1")})
	assert.Equal(t, 3, asked(), "another network")
}

func TestAnAccountListThatProvesNothing(t *testing.T) {
	for name, accounts := range map[string][]map[string]any{
		"empty":                       {},
		"two entries for one account": {switcherItem("Me", "@me", "g1", ""), switcherItem("Me", "@me", "g2", "")},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newReportServer(t)
			srv.accounts = accounts
			s := reportSource(t, srv, reportCookies, mine(nil))
			_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
			var failed *source.ReportError
			require.ErrorAs(t, err, &failed)
			assert.Equal(t, source.ReportUncertain, failed.Failure)
			_, players, pings := srv.sent()
			assert.Zero(t, players+pings)
			assert.Equal(t, len(accounts) == 0, !s.own.asked, "an empty list is asked again")
		})
	}
}

// A connection that goes silent doesn't get a report's request a second time.
func TestAPlayIsOneStart(t *testing.T) {
	for _, path := range []string{"/youtubei/v1/player", "/api/stats/playback"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel() // each only waits out its timeout
			srv := newReportServer(t)
			s := reportSource(t, srv, reportCookies, mine(nil))
			_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
			require.NoError(t, err)
			srv.mu.Lock()
			srv.silent = path
			srv.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
			defer cancel()
			_, err = s.OpenPlayReport(ctx, "abcdefghijk", always)
			require.Error(t, err)
			srv.mu.Lock()
			defer srv.mu.Unlock()
			assert.Equal(t, 1, srv.silenced)
		})
	}
}

func TestAskedWaitsAreKeptUpToADay(t *testing.T) {
	for asked, want := range map[string]time.Duration{"7200": 2 * time.Hour, "999999": 24 * time.Hour} {
		for _, status := range []int{429, 403} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", asked)
				w.WriteHeader(status)
			}))
			s := reportSource(t, &reportServer{Server: srv}, reportCookies, mine(nil))
			_, err := s.OpenPlayReport(context.Background(), "abcdefghijk", always)
			var failed *source.ReportError
			require.ErrorAs(t, err, &failed)
			assert.Equal(t, want, failed.RetryAfter, "%d %s", status, asked)
			srv.Close()
		}
	}
}

// A whole play, from the player's events to what arrives.
func TestAPlayArrivesAsOneReport(t *testing.T) {
	srv := newReportServer(t)
	s := reportSource(t, srv, reportCookies, mine(map[string]any{configAccountIndex: 0.0, configAccountKey: "gg1:"}))
	var on atomic.Bool
	on.Store(true)
	r := playreport.New(playreport.Config{Dir: t.TempDir(), Enabled: on.Load,
		Reporter: func(string) (source.PlayReporter, bool) { return s, true }, SwitchOff: func() {}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	at, pos := int64(1000), 0.0
	status := func(state player.State, id string) {
		r.Status(player.Status{State: state, Volume: 100, Track: &source.Track{Library: "yt", ID: id, Duration: 200}})
	}
	listen := func(n int) {
		for range n {
			at, pos = at+1000, pos+1
			r.Position(player.Position{Position: pos, Playing: true, Speed: 1, At: at})
		}
	}
	arrived := func(pings int) {
		require.Eventually(t, func() bool { _, _, n := srv.sent(); return n == pings }, 5*time.Second, time.Millisecond)
	}
	status(player.StatePlaying, "abcdefghijk")
	r.Position(player.Position{Playing: true, Speed: 1, At: at})
	listen(75)
	arrived(3)
	status(player.StateStopped, "abcdefghijk")
	arrived(4)

	lists, players, _ := srv.sent()
	assert.Equal(t, 1, lists)
	assert.Equal(t, 1, players)
	cpn := srv.pings[0].URL.Query().Get("cpn")
	for _, req := range append(append(srv.lists, srv.player...), srv.pings...) {
		assert.Equal(t, "0", req.Header.Get("X-Goog-AuthUser"), req.URL.Path)
		assert.Empty(t, req.Header.Get("X-Goog-PageId"), req.URL.Path)
		assert.Contains(t, req.Header.Get("Authorization"), "SAPISIDHASH", req.URL.Path)
	}
	for _, req := range srv.pings {
		assert.Equal(t, cpn, req.URL.Query().Get("cpn"))
	}
	assert.Equal(t, "1", srv.pings[3].URL.Query().Get("final"))

	// Off in the middle of a play, then on: nothing in between, nor about that
	// time later.
	at, pos = at+1000, 0
	status(player.StatePlaying, "bbbbbbbbbbb")
	r.Position(player.Position{Playing: true, Speed: 1, At: at})
	listen(35)
	arrived(6)
	on.Store(false)
	r.Switch(false)
	listen(60)
	on.Store(true)
	r.Switch(true)
	listen(60)
	status(player.StatePaused, "bbbbbbbbbbb")
	status(player.StatePlaying, "ccccccccccc")
	at, pos = at+1000, 0
	r.Position(player.Position{Playing: true, Speed: 1, At: at})
	listen(30)
	arrived(8)
	_, players, _ = srv.sent()
	assert.Equal(t, 3, players)
}
