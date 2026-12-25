package ytmusic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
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
}

func newReportServer(t *testing.T) *reportServer {
	t.Helper()
	s := &reportServer{status: "OK", playbackURL: "https://s.youtube.com/api/stats/playback?docid=abc&ei=secret"}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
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
		if s.playerStatus != 0 {
			w.WriteHeader(s.playerStatus)
			return
		}
		loggedIn := "1"
		if s.signedOut {
			loggedIn = "0"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"responseContext":   map[string]any{"serviceTrackingParams": []any{map[string]any{"params": []any{map[string]any{"key": "logged_in", "value": loggedIn}}}}},
			"playabilityStatus": map[string]any{"status": s.status, "reason": s.reason},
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

func TestAPlayIsReportedWithTheLibrarysAccount(t *testing.T) {
	srv := newReportServer(t)
	s := reportSource(t, srv, reportCookies, map[string]any{configAccountPage: "123"})
	ctx := context.Background()

	r, err := s.OpenPlayReport(ctx, "abcdefghijk")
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

	_, err = s.OpenPlayReport(ctx, "abcdefghijk")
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
		{name: "age gate", set: func(s *reportServer) { s.status, s.reason = "LOGIN_REQUIRED", "Sign in to confirm your age" }, failure: source.ReportDropped},
		{name: "another host", set: func(s *reportServer) { s.playbackURL = "https://s.youtube.com.evil.test/api/stats/playback" }, failure: source.ReportNoTracking},
		{name: "plain http", set: func(s *reportServer) { s.playbackURL = "http://s.youtube.com/api/stats/playback" }, failure: source.ReportNoTracking},
		{name: "another path", set: func(s *reportServer) { s.playbackURL = "https://s.youtube.com/api/stats/delete" }, failure: source.ReportNoTracking},
		{name: "the start is refused", set: func(s *reportServer) { s.pingStatus = 429 }, failure: source.ReportRefused, pings: 1},
		{name: "a broken brand account", set: func(*reportServer) {}, config: map[string]any{configAccountPage: "not a page id"}, failure: source.ReportDropped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newReportServer(t)
			s := reportSource(t, srv, reportCookies, tc.config)
			tc.set(srv)
			_, err := s.OpenPlayReport(context.Background(), "abcdefghijk")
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
