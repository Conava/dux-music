package reach

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// server is a fake music server: /id names it and needs no sign-in, /data and
// /file record what reaches them.
type server struct {
	*httptest.Server
	id   string
	mu   sync.Mutex
	seen []*http.Request
	// down closes connections without an answer.
	down atomic.Bool
}

func (s *server) requests(path string) []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*http.Request
	for _, r := range s.seen {
		if r.URL.Path == path {
			out = append(out, r)
		}
	}
	return out
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r.Clone(context.Background()))
	s.mu.Unlock()
	if s.down.Load() {
		panic(http.ErrAbortHandler)
	}
	switch r.URL.Path {
	case "/id":
		_, _ = io.WriteString(w, s.id)
	default:
		_, _ = io.WriteString(w, "from "+s.URL)
	}
}

func plain(t *testing.T, id string) *server {
	s := &server{id: id}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return s
}

func selfSigned(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "home"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	require.NoError(t, err)
	sum := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, hex.EncodeToString(sum[:])
}

func secure(t *testing.T, id string, cert tls.Certificate, want tls.ClientAuthType) *server {
	s := &server{id: id}
	s.Server = httptest.NewUnstartedServer(s)
	s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: want}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func identify(ctx context.Context, hc *http.Client, base *url.URL) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/id", nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := Answered(resp); err != nil {
		return "", err
	}
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func connect(t *testing.T, o Options) *Conn {
	t.Helper()
	o.Identify, o.Key = identify, "lib"
	if o.StatePath == "" {
		o.StatePath = filepath.Join(t.TempDir(), "reach.json")
	}
	c, err := New(o)
	require.NoError(t, err)
	c.Start()
	t.Cleanup(c.Close)
	return c
}

// get asks for path at the first address, as a source does.
func get(c *Conn, primary, path string) (string, error) {
	resp, err := c.Client().Get(primary + path)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestDeadAddressesAreNotAskedAgainAtOnce(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	home.down.Store(true)
	away.down.Store(true)
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	for range 5 {
		_, err := get(c, home.URL, "/data")
		require.Error(t, err)
	}
	assert.LessOrEqual(t, len(home.requests("/id")), 2) // net/http retries a dropped GET once
	asked := len(home.requests("/id"))
	c.NetworkChanged()
	_, _ = get(c, home.URL, "/data")
	assert.Greater(t, len(home.requests("/id")), asked, "a network change asks again")
}

func TestAddressesThatCannotBeUsedAreRefused(t *testing.T) {
	for _, second := range []string{"http://192.168.1.10:4533", "http://music.example.net", "http://100.101.1.2"} {
		_, err := New(Options{Primary: "https://music.example.net", Second: second})
		assert.ErrorIs(t, err, ErrPlainSecond, second)
	}
	for _, second := range []string{"https://192.168.1.10", "http://127.0.0.1:4533", "http://[::1]:4533", "http://localhost:4533"} {
		_, err := New(Options{Primary: "https://music.example.net", Second: second})
		assert.NoError(t, err, second)
	}
	for _, primary := range []string{"", "ftp://music.example.net", "https://"} {
		_, err := New(Options{Primary: primary})
		assert.ErrorIs(t, err, source.ErrBadAddress, "%q", primary)
	}
}

func TestSecondAddressTakesOverAndHandsBack(t *testing.T) {
	s := testenv.NewSteps(t)
	home, away := plain(t, "a"), plain(t, "a")
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	from := func(want *server) {
		s.Helper()
		got, err := get(c, home.URL, "/data")
		require.NoError(s, err)
		assert.Equal(s, "from "+want.URL, got)
	}

	s.Step("the first address serves while it answers")
	from(home)
	assert.Empty(s, away.requests("/data"))
	assert.NoError(s, c.SecondError())

	s.Step("a change is not sent twice: the first server may have taken it")
	home.down.Store(true)
	_, err := c.Client().Post(home.URL+"/save", "text/plain", nil)
	require.Error(s, err)
	assert.Empty(s, away.requests("/save"))
	c.NetworkChanged()
	home.down.Store(false)
	from(home)
	home.down.Store(true)
	req, err := http.NewRequestWithContext(source.ForChange(s.Context()), http.MethodGet, home.URL+"/star", nil)
	require.NoError(s, err)
	_, err = c.Client().Do(req)
	require.Error(s, err)
	assert.Empty(s, away.requests("/star"))

	s.Step("a dead address fails over without a network signal")
	from(away)

	s.Step("back home the first address serves again")
	home.down.Store(false)
	c.NetworkChanged()
	from(home)

	s.Step("a second address that doesn't answer says why when asked again")
	away.down.Store(true)
	c.NetworkChanged()
	c.CheckAddresses(s.Context())
	assert.Error(s, c.SecondError())
	c.Relearn(s.Context())
	from(home)
}

func TestTheSignInReachesOnlyTheServerItIsFor(t *testing.T) {
	s := testenv.NewSteps(t)

	s.Step("a second address waits until the server is known")
	home, away := plain(t, "a"), plain(t, "a")
	home.down.Store(true)
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	_, err := get(c, home.URL, "/data")
	assert.ErrorIs(s, err, ErrUnknownServer)
	assert.Empty(s, away.requests("/data"))

	s.Step("who the server is is remembered across starts")
	home.down.Store(false)
	state := filepath.Join(t.TempDir(), "reach.json")
	_, err = get(connect(t, Options{Primary: home.URL, Second: away.URL, StatePath: state}), home.URL, "/data")
	require.NoError(s, err)
	home.down.Store(true)
	got, err := get(connect(t, Options{Primary: home.URL, Second: away.URL, StatePath: state}), home.URL, "/data")
	require.NoError(s, err)
	assert.Equal(s, "from "+away.URL, got)

	s.Step("another server at the second address gets nothing")
	home, stranger := plain(t, "a"), plain(t, "b")
	c = connect(t, Options{Primary: home.URL, Second: stranger.URL})
	_, err = get(c, home.URL, "/data?password=pw")
	require.NoError(s, err)
	home.down.Store(true)
	_, err = get(c, home.URL, "/data?password=pw")
	assert.ErrorIs(s, err, ErrOtherServer)
	assert.Empty(s, stranger.requests("/data"))
	for _, r := range stranger.requests("/id") {
		assert.Empty(s, r.URL.RawQuery)
	}
}

func TestUntrustedCertificateIsAcceptedByItsFingerprintOnly(t *testing.T) {
	cert, print := selfSigned(t)
	_, other := selfSigned(t)
	s := secure(t, "a", cert, tls.NoClientCert)
	host := s.Listener.Addr().String()
	for _, tc := range []struct {
		name    string
		trust   map[string]string
		ok      bool
		changed bool
	}{
		{"nothing pinned", nil, false, false},
		{"a pin of another address", map[string]string{"127.0.0.1:1": print}, false, false},
		{"its own fingerprint", map[string]string{host: print}, true, false},
		{"the certificate changed", map[string]string{host: other}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := len(s.requests("/data"))
			c := connect(t, Options{Primary: s.URL, Trust: tc.trust})
			_, err := get(c, s.URL, "/data?password=pw")
			pending, wants := c.PendingCertificate()
			assert.Equal(t, !tc.ok, wants)
			if tc.ok {
				require.NoError(t, err)
				return
			}
			var ce *source.CertificateError
			require.ErrorAs(t, err, &ce)
			assert.Equal(t, source.Certificate{Address: host, Fingerprint: print, Changed: tc.changed}, ce.Certificate)
			assert.Equal(t, print, pending.Fingerprint)
			assert.Len(t, s.requests("/data"), sent, "nothing was sent past the refused handshake")
		})
	}
	t.Run("a dead address is no certificate question", func(t *testing.T) {
		_, err := get(connect(t, Options{Primary: "http://127.0.0.1:1"}), "http://127.0.0.1:1", "/data")
		var ce *source.CertificateError
		require.Error(t, err)
		assert.False(t, errors.As(err, &ce))
	})
}

func TestHeadersGoToTheServerAloneAndNeverIntoErrors(t *testing.T) {
	s := testenv.NewSteps(t)
	srv, other := plain(t, "a"), plain(t, "b")
	c := connect(t, Options{Primary: srv.URL, Headers: http.Header{"X-Key": {"s3cret"}, "Authorization": {"proxy"}}})

	s.Step("the server gets them, beside the app's own")
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/data", nil)
	require.NoError(s, err)
	req.Header.Set("Authorization", "own")
	resp, err := c.Client().Do(req)
	require.NoError(s, err)
	resp.Body.Close()
	sent := srv.requests("/data")[0]
	assert.Equal(s, "s3cret", sent.Header.Get("X-Key"))
	assert.Equal(s, "own", sent.Header.Get("Authorization"), "the app's own header wins")
	assert.Empty(s, req.Header.Get("X-Key"), "the caller's request is left alone")

	s.Step("another host gets none, and no error holds them")
	_, err = get(c, other.URL, "/data")
	require.NoError(s, err)
	assert.Empty(s, other.requests("/data")[0].Header.Get("X-Key"))
	srv.Close()
	_, err = get(c, srv.URL, "/data")
	require.Error(s, err)
	assert.NotContains(s, err.Error(), "s3cret")

	s.Step("a proxy that asks for them gets them on the check too")
	home := plain(t, "a")
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, "a")
	}))
	defer away.Close()
	c = connect(t, Options{Primary: home.URL, Second: away.URL, Headers: http.Header{"X-Key": {"s3cret"}}})
	_, err = get(c, home.URL, "/data")
	require.NoError(s, err)
	home.down.Store(true)
	got, err := get(c, home.URL, "/data")
	require.NoError(s, err)
	assert.Equal(s, "a", got)
}

// A server behind a path at one address redirects within itself.
func TestARedirectWithinTheSecondAddressIsFollowedThere(t *testing.T) {
	home := plain(t, "a")
	var away *httptest.Server
	away = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/music/id":
			_, _ = io.WriteString(w, "a")
		case "/music/old":
			http.Redirect(w, r, away.URL+"/music/new", http.StatusFound)
		default:
			_, _ = io.WriteString(w, r.URL.Path)
		}
	}))
	defer away.Close()
	c := connect(t, Options{Primary: home.URL, Second: away.URL + "/music"})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	got, err := get(c, home.URL, "/old")
	require.NoError(t, err)
	assert.Equal(t, "/music/new", got)
}
