package innertube

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

// sent is one request as it left the client.
type sent struct {
	*http.Request
	body Node
}

// recording answers every request as a signed-in service and keeps what left.
func recording(t *testing.T, o Options, cookies string) (*Client, func() []sent) {
	t.Helper()
	var mu sync.Mutex
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var v any
		_ = json.Unmarshal(raw, &v)
		mu.Lock()
		got = append(got, sent{r, Node{v}})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"responseContext":{"serviceTrackingParams":[{"params":[{"key":"logged_in","value":"1"}]}]},
"actions":[{"openPopupAction":{"popup":{"multiPageMenuRenderer":{"header":{"activeAccountHeaderRenderer":{
"accountName":{"runs":[{"text":"Test User"}]},"channelHandle":{"runs":[{"text":"@testuser"}]}}}}}}}],
"q":[{"playlistPanelVideoRenderer":{"videoId":"vid00000001","lengthText":{"runs":[{"text":"3:45"}]}}},{"playlistPanelVideoRenderer":{"videoId":"vid00000002"}}]}`))
	}))
	t.Cleanup(srv.Close)
	o.Base, o.Cookies, o.Rate = srv.URL, cookies, 1000
	c, err := New(o)
	require.NoError(t, err)
	c.now = func() time.Time { return time.Unix(1700000000, 0) }
	return c, func() []sent {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
}

// Which session headers leave the client, for every call it has.
func TestWhatEachCallSends(t *testing.T) {
	const session = "SID=s; SAPISID=abc"
	sum := sha1.Sum([]byte("1700000000 abc https://music.youtube.com"))
	hash := "SAPISIDHASH 1700000000_" + hex.EncodeToString(sum[:])
	brand := Identity{AuthUser: 2, PageID: "123"}
	c, took := recording(t, Options{Lang: "de", Identity: brand}, session)
	anon, anonTook := recording(t, Options{Lang: "de"}, "")
	const signed, none = true, false

	calls := []struct {
		name string
		call func(context.Context, *Client) error
		path string
		sign bool
		lang string
	}{
		{"browse", func(ctx context.Context, c *Client) error { _, err := c.Browse(ctx, "FEmusic_home", "p"); return err }, "browse", signed, "de"},
		{"continue", func(ctx context.Context, c *Client) error { _, err := c.Continue(ctx, "tok"); return err }, "browse", signed, "de"},
		{"next", func(ctx context.Context, c *Client) error { _, err := c.Next(ctx, "v", "l", "p"); return err }, "next", signed, "de"},
		{"account", func(ctx context.Context, c *Client) error {
			acc, err := c.Account(ctx)
			if err == nil {
				assert.Equal(t, Account{Name: "Test User", Handle: "@testuser"}, acc)
			}
			return err
		}, "account/account_menu", signed, "de"},
		{"signed once", func(ctx context.Context, c *Client) error {
			_, _, err := c.SignedOnce(ctx, "like/like", map[string]any{})
			return err
		}, "like/like", signed, "en"},
		{"accounts once", func(ctx context.Context, c *Client) error { _, _, err := c.AccountsOnce(ctx); return err }, "account/accounts_list", signed, "de"},
		{"browse anonymously", func(ctx context.Context, c *Client) error { _, err := c.BrowseAnon(ctx, "UC1", ""); return err }, "browse", none, "de"},
		{"continue anonymously", func(ctx context.Context, c *Client) error { _, err := c.ContinueAnon(ctx, "tok"); return err }, "browse", none, "de"},
		{"browse in English", func(ctx context.Context, c *Client) error { _, err := c.BrowseAnonEnglish(ctx, "UC1", ""); return err }, "browse", none, "en"},
		{"continue in English", func(ctx context.Context, c *Client) error { _, err := c.ContinueAnonEnglish(ctx, "tok"); return err }, "browse", none, "en"},
		{"search", func(ctx context.Context, c *Client) error { _, err := c.Search(ctx, "x", "p"); return err }, "search", none, "de"},
		{"queue", func(ctx context.Context, c *Client) error {
			d, err := c.Durations(ctx, []string{"vid00000001", "vid00000002"})
			assert.Equal(t, map[string]float64{"vid00000001": 225}, d, "a video without a length is left out")
			return err
		}, "music/get_queue", none, "de"},
		{"a call that sends no session", func(ctx context.Context, c *Client) error {
			_, err := c.Post(ctx, "player", nil, AuthNever)
			return err
		}, "player", none, "de"},
	}
	for _, tt := range calls {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.call(t.Context(), c))
			got := took()
			require.Len(t, got, 1)
			r := got[0]
			assert.Equal(t, "/youtubei/v1/"+tt.path, r.URL.Path)
			client := r.body.Get("context", "client")
			assert.Equal(t, "WEB_REMIX", client.Get("clientName").Str())
			assert.NotEmpty(t, client.Get("clientVersion").Str())
			assert.Equal(t, tt.lang, client.Get("hl").Str())
			assert.Equal(t, "https://music.youtube.com", r.Header.Get("Origin"))
			if tt.sign {
				assert.Equal(t, hash, r.Header.Get("Authorization"))
				assert.Equal(t, "https://music.youtube.com", r.Header.Get("X-Origin"))
				assert.Equal(t, session+"; "+consentCookie, r.Header.Get("Cookie"))
				assert.Equal(t, "2", r.Header.Get("X-Goog-AuthUser"))
				page := "123"
				if tt.path == "account/accounts_list" {
					page = "" // the switcher is asked as the Google account
				}
				assert.Equal(t, page, r.Header.Get("X-Goog-PageId"))
				assert.Equal(t, page, r.body.Get("context", "user", "onBehalfOfUser").Str())
			} else {
				assert.Empty(t, r.Header.Get("Authorization"))
				assert.Equal(t, consentCookie, r.Header.Get("Cookie"))
				assert.Empty(t, r.Header.Get("X-Goog-AuthUser"))
				assert.Empty(t, r.Header.Get("X-Goog-PageId"))
				assert.False(t, r.body.Get("context", "user", "onBehalfOfUser").Has())
			}

			// The same call without a session sends none, or nothing at all.
			err := tt.call(t.Context(), anon)
			got = anonTook()
			if len(got) == 0 {
				assert.ErrorIs(t, err, ErrSignedOut)
				return
			}
			assert.Empty(t, got[0].Header.Get("Authorization"))
			assert.Equal(t, consentCookie, got[0].Header.Get("Cookie"))
			assert.Empty(t, got[0].Header.Get("X-Goog-PageId"))
		})
	}

	t.Run("ping", func(t *testing.T) {
		_, err := c.Ping(t.Context(), c.opts.Base+"/api/stats/playback?x=1")
		require.NoError(t, err)
		got := took()
		require.Len(t, got, 1)
		assert.Equal(t, hash, got[0].Header.Get("Authorization"))
		assert.Equal(t, session+"; "+consentCookie, got[0].Header.Get("Cookie"))
		_, err = anon.Ping(t.Context(), c.opts.Base)
		assert.ErrorIs(t, err, ErrSignedOut)
		assert.Empty(t, anonTook())
	})
	t.Run("a visitor is named only without a session", func(t *testing.T) {
		ctx := AsVisitor(t.Context(), node(t, `{"responseContext":{"visitorData":"v1"}}`))
		for client, want := range map[*Client]string{c: "", anon: "v1"} {
			_, err := client.Continue(ctx, "tok")
			require.NoError(t, err)
			got := append(took(), anonTook()...)
			require.Len(t, got, 1)
			assert.Equal(t, want, got[0].Header.Get("X-Goog-Visitor-Id"))
		}
	})
	t.Run("a brand account says so", func(t *testing.T) {
		assert.Equal(t, []any{"de", "2", true, false}, []any{c.Lang(), c.AuthUser(), c.ActsAsPage(), anon.ActsAsPage()})
		assert.True(t, c.SignedIn())
		assert.Equal(t, []string{"0", "absent"}, []string{LoggedIn(node(t, loggedOut)), LoggedIn(node(t, `{}`))})
		assert.False(t, anon.SignedIn())
	})
}

func TestAuthRequiredSignedOut(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"logged out reply", 200, loggedOut},
		{"no tracking params", 200, `{"responseContext":{}}`},
		{"no account named", 200, loggedIn},
		{"401", 401, `{}`},
		{"403", 403, `{}`},
		// A dead session may be answered so too, and nothing else would ask to sign in.
		{"403 denied", 403, `{"error":{"code":403,"status":"PERMISSION_DENIED"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}), Options{})
			_, err := c.Account(context.Background())
			assert.ErrorIs(t, err, ErrSignedOut)
		})
	}
}

// A request the service won't serve to a session it accepted.
func TestADeniedRequestIsNotASignOut(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`))
	}), Options{})
	_, err := c.Post(context.Background(), "browse", BrowseBody("FEmusic_liked_albums", ""), AuthRequired)
	assert.NotErrorIs(t, err, ErrSignedOut)
	var status HTTPError
	require.ErrorAs(t, err, &status)
	assert.Equal(t, http.StatusForbidden, status.Status)
}

// A refused address is answered with a page, not with the API's JSON: that
// says nothing about the session.
func TestABlockedAddressIsNotASignOut(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><body>Sorry...</body></html>"))
	}), Options{})
	_, err := c.Account(context.Background())
	assert.NotErrorIs(t, err, ErrSignedOut)
	var status HTTPError
	require.ErrorAs(t, err, &status)
	assert.Equal(t, http.StatusForbidden, status.Status)
}

func TestRateLimitRetriesOnceAfterTheWaitItWasGiven(t *testing.T) {
	for _, tc := range []struct {
		name, retryAfter string
		limited          int // requests answered 429
		waits            []time.Duration
		wantErr          error
		realSleep        bool
	}{
		{"the second try works", "7", 1, []time.Duration{7 * time.Second}, nil, false},
		{"still limited, the wait capped", "3600", 2, []time.Duration{maxRetryAfter}, ErrRateLimited, false},
		{"past the deadline it is named at once", "60", 2, nil, ErrRateLimited, true},
		{"a caller that gives up while it waits", "60", 2, nil, context.Canceled, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			var slept []time.Duration
			c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if int(hits.Add(1)) <= tc.limited {
					w.Header().Set("Retry-After", tc.retryAfter)
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				_, _ = w.Write([]byte(loggedIn))
			}), Options{})
			c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
			ctx, cancel := context.WithCancel(context.Background())
			if tc.realSleep {
				c.sleep = sleepCtx
				ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
			}
			if errors.Is(tc.wantErr, context.Canceled) {
				ctx, cancel = context.WithCancel(context.Background())
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			defer cancel()
			_, err := c.Post(ctx, "browse", nil, AuthRequired)
			assert.ErrorIs(t, err, tc.wantErr)
			assert.NotErrorIs(t, ctx.Err(), context.DeadlineExceeded, "didn't wait for the deadline")
			assert.Equal(t, tc.waits, slept)
			if !tc.realSleep {
				assert.EqualValues(t, 2, hits.Load())
			}
		})
	}
}

// Calls that are sent once say how long a refusal asks to be left alone.
func TestASingleRequestIsNeverRepeated(t *testing.T) {
	calls := map[string]func(*Client) (time.Duration, error){
		"signed once": func(c *Client) (time.Duration, error) {
			_, retry, err := c.SignedOnce(context.Background(), "like/like", map[string]any{})
			return retry, err
		},
		"accounts once": func(c *Client) (time.Duration, error) {
			_, retry, err := c.AccountsOnce(context.Background())
			return retry, err
		},
		"ping": func(c *Client) (time.Duration, error) {
			return c.Ping(context.Background(), c.opts.Base+"/api/stats/watchtime?docid=SECRET")
		},
	}
	for name, call := range calls {
		for _, tt := range []struct {
			status int
			body   string
			retry  time.Duration
			is     error // nil: an HTTPError of the status
		}{
			{429, "", 30 * time.Second, ErrRateLimited},
			{403, "", 30 * time.Second, nil},
			{500, "", 0, nil},
			{200, loggedOut, 0, ErrSignedOut},
		} {
			if name == "ping" && tt.status == 200 {
				continue // a ping's reply is not read
			}
			t.Run(name+" "+strconv.Itoa(tt.status), func(t *testing.T) {
				var hits atomic.Int32
				c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.Header().Set("Retry-After", "30")
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
				}), Options{})
				retry, err := call(c)
				if tt.is != nil {
					require.ErrorIs(t, err, tt.is)
				} else {
					var he HTTPError
					// SignedOnce and AccountsOnce tell a refused session from a failure.
					if !errors.Is(err, ErrSignedOut) {
						require.ErrorAs(t, err, &he)
						assert.Equal(t, tt.status, he.Status)
					}
				}
				assert.Equal(t, tt.retry, retry)
				assert.NotContains(t, err.Error(), "SECRET")
				assert.EqualValues(t, 1, hits.Load())
			})
		}
	}
}

func TestFailedRepliesHideTheRequest(t *testing.T) {
	for name, tt := range map[string]struct {
		status    int
		body      string
		temporary bool
	}{
		"a server error":        {500, `{"error":"SAPISID=abc"}`, true},
		"a refused call":        {400, `{}`, false},
		"a body beyond the cap": {200, `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, false},
		"not JSON":              {200, `SAPISID=abc`, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}), Options{})
			c.maxBody = 1 << 10
			_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
			require.Error(t, err)
			for _, secret := range []string{"abc", "SAPISID", "127.0.0.1", "browse"} {
				assert.NotContains(t, err.Error(), secret)
			}
			var he HTTPError
			if tt.status != 200 {
				require.ErrorAs(t, err, &he)
				assert.Equal(t, tt.status, he.Status)
				assert.Equal(t, tt.temporary, he.Temporary())
			}
		})
	}
}

// Rotated cookies are reported at most once a minute, a held-back one when the
// minute is up or by Flush.
func TestRotatedCookiesAreReported(t *testing.T) {
	const jar = "SID=s; SAPISID=abc; __Secure-1PSIDTS="
	start := time.Unix(1700000000, 0)
	rotating := func(t *testing.T) (*Client, func() []string, func(time.Duration)) {
		var n atomic.Int32
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			v := n.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "v" + strconv.Itoa(int(min(v, 3))), Domain: ".youtube.com"})
			http.SetCookie(w, &http.Cookie{Name: "other", Value: "x", Domain: ".example.com"})
			// A stray expiry drops a cookie, but never the session itself.
			if v > 3 {
				http.SetCookie(w, &http.Cookie{Name: "SID", Domain: ".youtube.com", MaxAge: -1})
				http.SetCookie(w, &http.Cookie{Name: "SAPISID", Domain: ".youtube.com", MaxAge: -1})
			}
			_, _ = w.Write([]byte(loggedIn))
		}), Options{})
		var mu sync.Mutex
		var reports []string
		c.opts.OnCookies = func(h string) { mu.Lock(); reports = append(reports, h); mu.Unlock() }
		post := func(at time.Duration) {
			c.now = func() time.Time { return start.Add(at) }
			_, err := c.Post(context.Background(), "browse", nil, AuthRequired)
			require.NoError(t, err)
		}
		return c, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(reports) }, post
	}

	t.Run("once a minute, and an unchanged jar never", func(t *testing.T) {
		c, got, post := rotating(t)
		post(0)
		assert.Equal(t, []string{jar + "v1"}, got())
		post(10 * time.Second)
		assert.Len(t, got(), 1, "too soon")
		post(70 * time.Second)
		assert.Equal(t, []string{jar + "v1", jar + "v3"}, got())
		post(3 * time.Minute)
		assert.Equal(t, "SAPISID=abc; __Secure-1PSIDTS=v3", got()[2])
		post(5 * time.Minute)
		c.Flush()
		assert.Len(t, got(), 3)
	})
	for name, tt := range map[string]struct {
		wait  time.Duration // left of the minute at the second reply
		flush bool
	}{"a held-back one when the minute is up": {20 * time.Millisecond, false}, "a held-back one at flush": {time.Hour, true}} {
		t.Run(name, func(t *testing.T) {
			c, got, post := rotating(t)
			post(0)
			post(cookieNotifyEvery - tt.wait)
			if tt.flush {
				assert.Len(t, got(), 1, "held back")
				c.Flush()
			}
			want := []string{jar + "v1", jar + "v2"}
			assert.Eventually(t, func() bool { return len(got()) == len(want) }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, want, got())
		})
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

func TestAClientKeepsTheRealRateUnlessToldOtherwise(t *testing.T) {
	real, err := New(Options{})
	require.NoError(t, err)
	assert.EqualValues(t, rateLimit, real.lim.rate)

	quick, err := New(Options{Rate: 1000})
	require.NoError(t, err)
	assert.EqualValues(t, 1000, quick.lim.rate)
}
