package stream

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestProxy(t *testing.T, f *fakeYT) (*Proxy, string) {
	t.Helper()
	r := New(Options{Base: f.URL})
	p := NewProxy(r)
	t.Cleanup(func() { p.Close() })
	u, err := p.URL(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	return p, u
}

func fetch(t *testing.T, method, url, rng string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	require.NoError(t, err)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, body
}

func TestProxyServesTheFileByRangeWhileUpstreamRefusesRangeHeaders(t *testing.T) {
	st := testenv.NewSteps(t)
	const size = 9_000_001
	f := newFakeYT(t, size)
	_, u := newTestProxy(t, f)

	st.Step("every range is byte exact")
	tests := []struct {
		name   string
		rng    string
		status int
		lo, hi int
	}{
		{"within one chunk", "bytes=10-99", 206, 10, 99},
		{"across chunks", "bytes=4194000-4195000", 206, 4194000, 4195000},
		{"spanning three chunks", "bytes=100-8500000", 206, 100, 8500000},
		{"open ended", "bytes=8999000-", 206, 8999000, size - 1},
		{"suffix", "bytes=-500", 206, size - 500, size - 1},
		{"end past the file", "bytes=8999000-99999999", 206, 8999000, size - 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := fetch(t, http.MethodGet, u, tt.rng)
			assert.Equal(st, tt.status, resp.StatusCode)
			assert.Equal(st, "bytes", resp.Header.Get("Accept-Ranges"))
			assert.Equal(st, "audio/webm", resp.Header.Get("Content-Type"))
			assert.Equal(st, "bytes "+itoa(tt.lo)+"-"+itoa(tt.hi)+"/"+itoa(size), resp.Header.Get("Content-Range"))
			assert.True(st, bytes.Equal(f.data[tt.lo:tt.hi+1], body), "bytes differ")
		})
	}
	assert.Zero(st, f.get(func(f *fakeYT) int { return f.rangeHeader }), "a Range header reached upstream")

	st.Step("a plain GET streams the whole file, also through a redirect to an allowed host")
	f.set(func(f *fakeYT) { f.hop = true })
	resp, body := fetch(t, http.MethodGet, u, "")
	f.set(func(f *fakeYT) { f.hop = false })
	assert.Equal(st, 200, resp.StatusCode)
	assert.Equal(st, itoa(size), resp.Header.Get("Content-Length"))
	assert.True(st, bytes.Equal(f.data, body))

	st.Step("HEAD answers the length without fetching")
	before := f.get(func(f *fakeYT) int { return f.rangeParam })
	resp, body = fetch(t, http.MethodHead, u, "")
	assert.Equal(st, 200, resp.StatusCode)
	assert.Equal(st, itoa(size), resp.Header.Get("Content-Length"))
	assert.Empty(st, body)
	assert.Equal(st, before, f.get(func(f *fakeYT) int { return f.rangeParam }))

	st.Step("a range beyond the file is refused")
	resp, _ = fetch(t, http.MethodGet, u, "bytes="+itoa(size)+"-")
	assert.Equal(st, http.StatusRequestedRangeNotSatisfiable, resp.StatusCode)
	assert.Equal(st, "bytes */"+itoa(size), resp.Header.Get("Content-Range"))
}

func TestProxyResolvesAgainAfterAnExpiredURLButOnlyOnce(t *testing.T) {
	st := testenv.NewSteps(t)
	f := newFakeYT(t, 3_000_000)
	p, u := newTestProxy(t, f)

	st.Step("an expired URL is resolved again behind the request")
	hits := f.get(func(f *fakeYT) int { return f.playerHits })
	f.set(func(f *fakeYT) { f.fail403 = 1 })
	resp, body := fetch(t, http.MethodGet, u, "bytes=1000-2000")
	assert.Equal(st, 206, resp.StatusCode)
	assert.True(st, bytes.Equal(f.data[1000:2001], body))
	assert.Equal(st, hits+1, f.get(func(f *fakeYT) int { return f.playerHits }))

	st.Step("a second refusal gives up")
	f.set(func(f *fakeYT) { f.fail403 = 100 })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	require.NoError(st, err)
	req.Header.Set("Range", "bytes=0-9")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(st, err)
	defer resp.Body.Close()
	assert.Equal(st, http.StatusBadGateway, resp.StatusCode)
	assert.ErrorContains(st, p.Failure(testVideoID), "403")

	st.Step("a video that stops resolving says why")
	r := p.r
	r.forget(testVideoID, PreferOpus, r.cache[cacheKey{testVideoID, PreferOpus}].f.URL)
	f.set(func(f *fakeYT) {
		f.fail403 = 0
		f.playerBody = `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`
	})
	resp, _ = fetch(t, http.MethodGet, u, "")
	assert.Equal(st, http.StatusBadGateway, resp.StatusCode)
	assert.ErrorIs(st, p.Failure(testVideoID), ErrUnavailable)
	f.set(func(f *fakeYT) { f.playerBody = "" })

	st.Step("a request that works forgets the failure")
	resp, _ = fetch(t, http.MethodGet, u, "bytes=0-9")
	assert.Equal(st, 206, resp.StatusCode)
	assert.NoError(st, p.Failure(testVideoID))
}

func TestProxyServesOnlyItsOwnURLsUntilClosed(t *testing.T) {
	st := testenv.NewSteps(t)
	f := newFakeYT(t, 1_500_000)
	p, u := newTestProxy(t, f)

	st.Step("requests without the token, the host or a read method are refused")
	parts := strings.SplitN(strings.TrimPrefix(u, "http://"), "/", 3)
	host, token, rest := parts[0], parts[1], parts[2]
	tests := map[string]string{
		"no token":    "http://" + host + "/" + rest,
		"wrong token": "http://" + host + "/" + strings.Repeat("0", len(token)) + "/" + rest,
		"root":        "http://" + host + "/",
	}
	for name, target := range tests {
		t.Run(name, func(t *testing.T) {
			resp, _ := fetch(t, http.MethodGet, target, "")
			assert.Equal(st, http.StatusNotFound, resp.StatusCode)
		})
	}
	t.Run("foreign host header", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
		require.NoError(st, err)
		req.Host = "evil.example"
		resp, err := http.DefaultClient.Do(req)
		require.NoError(st, err)
		defer resp.Body.Close()
		assert.Equal(st, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("bad method", func(t *testing.T) {
		resp, _ := fetch(t, http.MethodPost, u, "")
		assert.Equal(st, http.StatusMethodNotAllowed, resp.StatusCode)
	})

	st.Step("a resolve error reaches the caller")
	_, err := p.URL(t.Context(), "bad id", PreferOpus)
	assert.Error(st, err)

	st.Step("nothing is served after Close")
	require.NoError(st, p.Close())
	_, err = http.Get(u) //nolint:noctx // the listener is gone; nothing to cancel
	assert.Error(st, err)
	_, err = p.URL(t.Context(), testVideoID, PreferOpus)
	assert.Error(st, err)
	// a URL call that resolved before Close must not open a listener after it
	unused := NewProxy(New(Options{Base: f.URL}))
	require.NoError(st, unused.Close())
	_, _, err = unused.listen()
	assert.Error(st, err)
}

func TestOnlyTheServicesHostsAreFetched(t *testing.T) {
	prod := New(Options{})
	test := New(Options{Base: "http://127.0.0.1:4000"})
	tests := []struct {
		name string
		r    *Resolver
		url  string
		ok   bool
	}{
		{"googlevideo", prod, "https://rr1---sn-abc.googlevideo.com/videoplayback?x=1", true},
		{"googlevideo bare", prod, "https://googlevideo.com/videoplayback", true},
		{"plain http", prod, "http://rr1---sn-abc.googlevideo.com/videoplayback", false},
		{"look-alike suffix", prod, "https://evilgooglevideo.com/videoplayback", false},
		{"look-alike prefix", prod, "https://googlevideo.com.evil.example/videoplayback", false},
		{"user info", prod, "https://a@rr1.googlevideo.com/videoplayback", false},
		{"odd port", prod, "https://rr1.googlevideo.com:8443/videoplayback", false},
		{"loopback in production", prod, "http://127.0.0.1:4000/videoplayback", false},
		{"metadata address", prod, "http://169.254.169.254/latest", false},
		{"base host", test, "http://127.0.0.1:4000/videoplayback", true},
		{"other host with base set", test, "https://rr1.googlevideo.com/videoplayback", false},
		{"not a url", prod, "::", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.ok, tt.r.allowedUpstream(tt.url))
		})
	}
	// Redirects are held to the same hosts.
	for _, hop := range []struct {
		r  *Resolver
		to string
		n  int
		ok bool
	}{
		{prod, "https://rr2---sn-x.googlevideo.com/videoplayback", 1, true},
		{prod, "https://www.youtube.com/sw.js_data", 1, true},
		{prod, "https://evil.example/x", 1, false},
		{prod, "http://rr2.googlevideo.com/x", 1, false},
		{prod, "https://rr2.googlevideo.com/x", 5, false},
		{test, "http://127.0.0.1:4000/y", 1, true},
		{test, "http://127.0.0.1:4001/y", 1, false},
	} {
		req, err := http.NewRequest(http.MethodGet, hop.to, nil)
		require.NoError(t, err)
		assert.Equal(t, hop.ok, hop.r.http.CheckRedirect(req, make([]*http.Request, hop.n)) == nil, "redirect %d to %s", hop.n, hop.to)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func TestProxyUsesAnotherMediaNodeWhenOneCantBeReached(t *testing.T) {
	f := newFakeYT(t, 1_000_000)
	body := fixturePlayer(t, func(fs []map[string]any) {
		for _, m := range fs {
			m["url"] = "https://rr1---sn-gone.googlevideo.com/videoplayback?mn=sn-gone%2Csn-there&ip="
			m["contentLength"] = "1000000"
		}
	})
	f.set(func(f *fakeYT) { f.playerBody = string(body) })
	fake, err := url.Parse(f.URL)
	require.NoError(t, err)
	r := New(Options{})
	r.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "rr1---sn-gone.googlevideo.com" {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		}
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host, req.Host = fake.Scheme, fake.Host, ""
		return http.DefaultTransport.RoundTrip(req)
	})
	p := NewProxy(r)
	t.Cleanup(func() { p.Close() })
	u, err := p.URL(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	resp, got := fetch(t, http.MethodGet, u, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, bytes.Equal(f.data, got))
	cached, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Contains(t, cached.URL, "sn-there", "later requests go straight there")
}
