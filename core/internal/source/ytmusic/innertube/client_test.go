package innertube

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const loggedIn = `{"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"1"}]}]},"ok":true}`
const loggedOut = `{"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"0"}]}]}}`

func testClient(t *testing.T, h http.Handler, o Options) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	o.Base = srv.URL
	if o.Cookies == "" {
		o.Cookies = "SID=s; SAPISID=abc"
	}
	c, err := New(o)
	require.NoError(t, err)
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestPostSendsSignedRequest(t *testing.T) {
	var got *http.Request
	var body map[string]any
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(loggedIn))
	}), Options{Lang: "de"})
	c.now = func() time.Time { return time.Unix(1700000000, 0) }

	_, err := c.Browse(context.Background(), "FEmusic_liked_videos", "")
	require.NoError(t, err)

	sum := sha1.Sum([]byte("1700000000 abc https://music.youtube.com"))
	assert.Equal(t, "SAPISIDHASH 1700000000_"+hex.EncodeToString(sum[:]), got.Header.Get("Authorization"))
	assert.Equal(t, "https://music.youtube.com", got.Header.Get("X-Origin"))
	assert.Equal(t, "https://music.youtube.com", got.Header.Get("Origin"))
	assert.Equal(t, "0", got.Header.Get("X-Goog-AuthUser"))
	assert.Equal(t, "SID=s; SAPISID=abc; "+consentCookie, got.Header.Get("Cookie"))
	assert.Equal(t, "/youtubei/v1/browse", got.URL.Path)
	assert.Equal(t, "FEmusic_liked_videos", body["browseId"])
	client := Node{body}.Get("context", "client")
	assert.Equal(t, "WEB_REMIX", client.Get("clientName").Str())
	assert.Equal(t, "de", client.Get("hl").Str())
	assert.NotEmpty(t, client.Get("clientVersion").Str())
}

func TestNoCookiesNoAuthorization(t *testing.T) {
	for _, auth := range []Auth{AuthNever, AuthOptional} {
		var got *http.Request
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r
			_, _ = w.Write([]byte(`{}`))
		}))
		c, err := New(Options{Base: srv.URL})
		require.NoError(t, err)
		_, err = c.Post(context.Background(), "search", map[string]any{"query": "x"}, auth)
		srv.Close()
		require.NoError(t, err)
		assert.Empty(t, got.Header.Get("Authorization"), auth)
		assert.Equal(t, consentCookie, got.Header.Get("Cookie"))
	}
	// A signed-in client still sends nothing for AuthNever.
	var got *http.Request
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = w.Write([]byte(`{}`))
	}), Options{})
	_, err := c.Post(context.Background(), "player", nil, AuthNever)
	require.NoError(t, err)
	assert.Empty(t, got.Header.Get("Authorization"))
	assert.NotContains(t, got.Header.Get("Cookie"), "SAPISID")
}

func TestAuthRequiredSignedOut(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"logged out reply", 200, loggedOut},
		{"no tracking params", 200, `{"responseContext":{}}`},
		{"401", 401, `{}`},
		{"403", 403, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}), Options{})
			_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
			assert.ErrorIs(t, err, ErrSignedOut)
		})
	}
}

func TestAuthRequiredWithoutCookiesFailsLocally(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c, err := New(Options{Base: srv.URL})
	require.NoError(t, err)
	_, err = c.Post(context.Background(), "browse", nil, AuthRequired)
	assert.ErrorIs(t, err, ErrSignedOut)
	assert.Zero(t, hits.Load())
	assert.False(t, c.SignedIn())
}

func TestRateLimitRetriesOnce(t *testing.T) {
	var hits atomic.Int32
	var slept []time.Duration
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(loggedIn))
	}), Options{})
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
	require.NoError(t, err)
	assert.EqualValues(t, 2, hits.Load())
	assert.Equal(t, []time.Duration{7 * time.Second}, slept)
}

func TestRateLimitedAfterRetry(t *testing.T) {
	var hits atomic.Int32
	var slept []time.Duration
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}), Options{})
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
	assert.ErrorIs(t, err, ErrRateLimited)
	assert.EqualValues(t, 2, hits.Load())
	assert.Equal(t, []time.Duration{maxRetryAfter}, slept)
}

func TestRateLimitPastTheDeadlineIsNamedAtOnce(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}), Options{})
	c.sleep = sleepCtx
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := c.Post(ctx, "browse", nil, AuthRequired)
	assert.ErrorIs(t, err, ErrRateLimited)
	assert.NoError(t, ctx.Err(), "didn't wait for the deadline")
}

func TestHTTPErrorHidesRequestDetails(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"SAPISID=abc"}`))
	}), Options{})
	_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
	var he HTTPError
	require.ErrorAs(t, err, &he)
	assert.Equal(t, 500, he.Status)
	for _, secret := range []string{"abc", "SAPISID", "127.0.0.1", "browse"} {
		assert.NotContains(t, err.Error(), secret)
	}
}

func TestSetCookieRotationNotifiesOncePerMinute(t *testing.T) {
	var n atomic.Int32
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "v" + string(rune('0'+n.Add(1))), Domain: ".youtube.com"})
		http.SetCookie(w, &http.Cookie{Name: "other", Value: "x", Domain: ".example.com"})
		_, _ = w.Write([]byte(loggedIn))
	}), Options{})
	var mu sync.Mutex
	var headers []string
	c.opts.OnCookies = func(h string) { mu.Lock(); headers = append(headers, h); mu.Unlock() }
	now := time.Unix(1700000000, 0)
	c.now = func() time.Time { return now }

	post := func() {
		_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
		require.NoError(t, err)
	}
	post()
	require.Len(t, headers, 1)
	assert.Equal(t, "SID=s; SAPISID=abc; __Secure-1PSIDTS=v1", headers[0])

	now = now.Add(10 * time.Second)
	post() // rotated again, too soon
	assert.Len(t, headers, 1)

	now = now.Add(time.Minute)
	post() // the value is the same as sent on the last call, but differs from the notified one
	require.Len(t, headers, 2)
	assert.Equal(t, "SID=s; SAPISID=abc; __Secure-1PSIDTS=v3", headers[1])

	now = now.Add(2 * time.Minute)
	c2 := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(loggedIn)) }), Options{})
	called := false
	c2.opts.OnCookies = func(string) { called = true }
	_, err := c2.Post(context.Background(), "browse", nil, AuthRequired)
	require.NoError(t, err)
	assert.False(t, called, "an unchanged jar is never reported")
}

// A rotation held back by the once-a-minute limit is reported when the minute is up, or by Flush.
func TestAHeldBackRotationIsReportedLater(t *testing.T) {
	for name, tc := range map[string]struct {
		wait    time.Duration // left of the minute at the second reply
		flush   bool
		absorb  string
		reports []string
	}{
		"when the minute is up": {wait: 20 * time.Millisecond,
			reports: []string{"SID=s; SAPISID=abc; __Secure-1PSIDTS=v1", "SID=s; SAPISID=abc; __Secure-1PSIDTS=v2"}},
		"at flush": {wait: time.Hour, flush: true,
			reports: []string{"SID=s; SAPISID=abc; __Secure-1PSIDTS=v1", "SID=s; SAPISID=abc; __Secure-1PSIDTS=v2"}},
		"absorbed from a helper": {wait: time.Hour, flush: true, absorb: "__Secure-1PSIDTS=v9; SID=s; NEW=x",
			reports: []string{"SID=s; SAPISID=abc; __Secure-1PSIDTS=v1", "SID=s; SAPISID=abc; __Secure-1PSIDTS=v9"}},
	} {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int32
			c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "v" + string(rune('0'+n.Add(1))), Domain: ".youtube.com"})
				_, _ = w.Write([]byte(loggedIn))
			}), Options{})
			var mu sync.Mutex
			var reports []string
			c.opts.OnCookies = func(h string) { mu.Lock(); reports = append(reports, h); mu.Unlock() }
			got := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), reports...) }
			start := time.Unix(1700000000, 0)
			c.now = func() time.Time { return start }
			_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
			require.NoError(t, err)
			c.now = func() time.Time { return start.Add(cookieNotifyEvery - tc.wait) }
			_, err = c.Post(context.Background(), "browse", nil, AuthRequired)
			require.NoError(t, err)
			if tc.absorb != "" {
				c.Absorb(tc.absorb)
			}
			if tc.flush {
				assert.Len(t, got(), 1, "held back")
				c.Flush()
			}
			assert.Eventually(t, func() bool { return len(got()) == len(tc.reports) }, 2*time.Second, 5*time.Millisecond)
			assert.Equal(t, tc.reports, got())
			c.Flush()
			assert.Equal(t, tc.reports, got(), "an unchanged jar isn't reported again")
		})
	}
}

func TestAccount(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/youtubei/v1/account/account_menu", r.URL.Path)
		_, _ = w.Write([]byte(`{"responseContext":{"serviceTrackingParams":[{"params":[{"key":"logged_in","value":"1"}]}]},
"actions":[{"openPopupAction":{"popup":{"multiPageMenuRenderer":{"header":{"activeAccountHeaderRenderer":{
"accountName":{"runs":[{"text":"Test User"}]},"channelHandle":{"runs":[{"text":"@testuser"}]}}}}}}}]}`))
	}), Options{})
	acc, err := c.Account(context.Background())
	require.NoError(t, err)
	assert.Equal(t, Account{Name: "Test User", Handle: "@testuser"}, acc)
}

func TestBodyCapped(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"x":"` + strings.Repeat("a", 1<<20) + `"}`))
	}), Options{})
	c.maxBody = 1 << 10
	_, err := c.Post(context.Background(), "browse", nil, AuthNever)
	assert.Error(t, err)
}

func TestPublicCallsSendNoSession(t *testing.T) {
	var got *http.Request
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = w.Write([]byte(`{}`))
	}), Options{})
	calls := map[string]func() error{
		"search":        func() error { _, err := c.Search(context.Background(), "x", ""); return err },
		"browse":        func() error { _, err := c.BrowseAnon(context.Background(), "UC1", ""); return err },
		"continue":      func() error { _, err := c.ContinueAnon(context.Background(), "tok"); return err },
		"personal home": func() error { _, err := c.Browse(context.Background(), "FEmusic_home", ""); return err },
	}
	for name, call := range calls {
		got = nil
		require.NoError(t, call(), name)
		signed := got.Header.Get("Authorization") != ""
		assert.Equal(t, name == "personal home", signed, name)
	}
}

func TestBaseFromEnvAcceptsLoopbackOnly(t *testing.T) {
	tests := map[string]string{
		"https://127.0.0.1:4433":  "https://127.0.0.1:4433",
		"http://127.1.2.3:80/x":   "http://127.1.2.3:80/x",
		"http://[::1]:9":          "http://[::1]:9",
		"http://localhost:9":      "http://localhost:9",
		" https://127.0.0.1:1 ":   "https://127.0.0.1:1",
		"":                        "",
		"https://evil.example":    "",
		"https://127.0.0.1.evil/": "",
		"http://10.0.0.1:80":      "",
		"http://user@127.0.0.1":   "",
		"ftp://127.0.0.1":         "",
		"127.0.0.1:80":            "",
		"::":                      "",
	}
	for in, want := range tests {
		t.Setenv("DMUSIC_YTMUSIC_BASE", in)
		assert.Equal(t, want, BaseFromEnv(), in)
	}
}

func TestCookieHeaderFollowsRotationAndIsEmptyWhenAnonymous(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "rotated", Domain: ".youtube.com"})
		_, _ = w.Write([]byte(loggedIn))
	}), Options{})
	assert.Equal(t, "SID=s; SAPISID=abc", c.CookieHeader())
	_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
	require.NoError(t, err)
	assert.Equal(t, "SID=s; SAPISID=abc; __Secure-1PSIDTS=rotated", c.CookieHeader())

	anon, err := New(Options{})
	require.NoError(t, err)
	assert.Equal(t, "", anon.CookieHeader())
}
