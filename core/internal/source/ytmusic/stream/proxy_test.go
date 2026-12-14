package stream

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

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

func TestProxyServesRangesByteExactWhileUpstreamRefusesRangeHeaders(t *testing.T) {
	const size = 9_000_001
	f := newFakeYT(t, size)
	_, u := newTestProxy(t, f)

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
			assert.Equal(t, tt.status, resp.StatusCode)
			assert.Equal(t, "bytes", resp.Header.Get("Accept-Ranges"))
			assert.Equal(t, "audio/webm", resp.Header.Get("Content-Type"))
			assert.Equal(t, "bytes "+itoa(tt.lo)+"-"+itoa(tt.hi)+"/"+itoa(size), resp.Header.Get("Content-Range"))
			assert.True(t, bytes.Equal(f.data[tt.lo:tt.hi+1], body), "bytes differ")
		})
	}
	assert.Zero(t, f.get(func(f *fakeYT) int { return f.rangeHeader }), "a Range header reached upstream")
}

func TestProxyPlainGetStreamsTheWholeFile(t *testing.T) {
	f := newFakeYT(t, 5_000_000)
	_, u := newTestProxy(t, f)
	resp, body := fetch(t, http.MethodGet, u, "")
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "5000000", resp.Header.Get("Content-Length"))
	assert.True(t, bytes.Equal(f.data, body))
}

func TestProxyHeadAnswersTheLengthWithoutFetching(t *testing.T) {
	f := newFakeYT(t, 3_000_000)
	_, u := newTestProxy(t, f)
	before := f.get(func(f *fakeYT) int { return f.rangeParam })
	resp, body := fetch(t, http.MethodHead, u, "")
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "3000000", resp.Header.Get("Content-Length"))
	assert.Empty(t, body)
	assert.Equal(t, before, f.get(func(f *fakeYT) int { return f.rangeParam }))
}

func TestProxyRangeBeyondTheFileIsRefused(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	_, u := newTestProxy(t, f)
	resp, _ := fetch(t, http.MethodGet, u, "bytes=2000000-")
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, resp.StatusCode)
	assert.Equal(t, "bytes */2000000", resp.Header.Get("Content-Range"))
}

func TestProxyResolvesAgainAfterAnExpiredURL(t *testing.T) {
	f := newFakeYT(t, 3_000_000)
	_, u := newTestProxy(t, f)
	hits := f.get(func(f *fakeYT) int { return f.playerHits })
	f.set(func(f *fakeYT) { f.fail403 = 1 })
	resp, body := fetch(t, http.MethodGet, u, "bytes=1000-2000")
	assert.Equal(t, 206, resp.StatusCode)
	assert.True(t, bytes.Equal(f.data[1000:2001], body))
	assert.Equal(t, hits+1, f.get(func(f *fakeYT) int { return f.playerHits }))
}

func TestProxyGivesUpAfterASecond403(t *testing.T) {
	f := newFakeYT(t, 3_000_000)
	_, u := newTestProxy(t, f)
	f.set(func(f *fakeYT) { f.fail403 = 100 })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	require.NoError(t, err)
	req.Header.Set("Range", "bytes=0-9")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
}

func TestProxyRefusesRequestsWithoutTheToken(t *testing.T) {
	f := newFakeYT(t, 1_500_000)
	_, u := newTestProxy(t, f)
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
			assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		})
	}
	t.Run("foreign host header", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
		require.NoError(t, err)
		req.Host = "evil.example"
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("bad method", func(t *testing.T) {
		resp, _ := fetch(t, http.MethodPost, u, "")
		assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
	})
}

func TestProxyStopsServingAfterClose(t *testing.T) {
	f := newFakeYT(t, 1_500_000)
	p, u := newTestProxy(t, f)
	require.NoError(t, p.Close())
	_, err := http.Get(u) //nolint:noctx // the listener is gone; nothing to cancel
	assert.Error(t, err)
	_, err = p.URL(t.Context(), testVideoID, PreferOpus)
	assert.Error(t, err)
}

func TestProxyURLSurfacesResolveErrors(t *testing.T) {
	f := newFakeYT(t, 1_500_000)
	p := NewProxy(New(Options{Base: f.URL}))
	t.Cleanup(func() { p.Close() })
	_, err := p.URL(t.Context(), "bad id", PreferOpus)
	assert.Error(t, err)
}

func TestUpstreamAllowList(t *testing.T) {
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
}

func TestProxyFollowsRedirectsToAllowedHosts(t *testing.T) {
	f := newFakeYT(t, 1_500_000)
	f.set(func(f *fakeYT) { f.hop = true })
	_, u := newTestProxy(t, f)
	resp, body := fetch(t, http.MethodGet, u, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, f.data[:len(body)], body)
	assert.NotEmpty(t, body)
}

func TestRedirectPolicy(t *testing.T) {
	prod := New(Options{})
	test := New(Options{Base: "http://127.0.0.1:4000"})
	hop := func(r *Resolver, to string, n int) error {
		req, err := http.NewRequest(http.MethodGet, to, nil)
		require.NoError(t, err)
		return r.http.CheckRedirect(req, make([]*http.Request, n))
	}
	assert.NoError(t, hop(prod, "https://rr2---sn-x.googlevideo.com/videoplayback", 1))
	assert.NoError(t, hop(prod, "https://www.youtube.com/sw.js_data", 1))
	assert.Error(t, hop(prod, "https://evil.example/x", 1))
	assert.Error(t, hop(prod, "http://rr2.googlevideo.com/x", 1))
	assert.Error(t, hop(prod, "https://rr2.googlevideo.com/x", 5))
	assert.NoError(t, hop(test, "http://127.0.0.1:4000/y", 1))
	assert.Error(t, hop(test, "http://127.0.0.1:4001/y", 1))
	supplied := New(Options{HTTP: &http.Client{}})
	assert.Error(t, hop(supplied, "https://evil.example/x", 1))
}
