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

	"github.com/Conava/dux-music/core/internal/source"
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
	if err := Answered(resp.StatusCode); err != nil {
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

func TestSecondAddressTakesOverAfterANetworkChange(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	got, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+home.URL, got)
	assert.Empty(t, away.requests("/data"))

	home.down.Store(true)
	got, err = get(c, home.URL, "/data")
	require.NoError(t, err, "a dead address fails over without a network signal")
	assert.Equal(t, "from "+away.URL, got)

	home.down.Store(false)
	c.NetworkChanged()
	got, err = get(c, home.URL, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+home.URL, got, "back home the first address serves again")
}

func TestAnotherServerAtAnAddressGetsNoSignIn(t *testing.T) {
	home, stranger := plain(t, "a"), plain(t, "b")
	c := connect(t, Options{Primary: home.URL, Second: stranger.URL, Headers: http.Header{"X-Key": {"s3cret"}}})
	_, err := get(c, home.URL, "/data?password=pw")
	require.NoError(t, err)
	home.down.Store(true)
	_, err = get(c, home.URL, "/data?password=pw")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrOtherServer)
	for _, r := range stranger.requests("/data") {
		t.Errorf("the sign-in reached another server: %s", r.URL)
	}
	for _, r := range stranger.requests("/id") {
		assert.Empty(t, r.Header.Get("X-Key"), "the header reached a server not yet known")
		assert.Empty(t, r.URL.RawQuery)
	}
}

func TestSecondAddressWaitsUntilTheServerIsKnown(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	home.down.Store(true)
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	_, err := get(c, home.URL, "/data")
	assert.ErrorIs(t, err, ErrUnknownServer)
	assert.Empty(t, away.requests("/data"))
}

func TestTheServerIsRememberedAcrossStarts(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	state := filepath.Join(t.TempDir(), "reach.json")
	c := connect(t, Options{Primary: home.URL, Second: away.URL, StatePath: state})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	got, err := get(connect(t, Options{Primary: home.URL, Second: away.URL, StatePath: state}), home.URL, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+away.URL, got)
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

func TestUntrustedCertificateIsAcceptedByItsFingerprintOnly(t *testing.T) {
	cert, print := selfSigned(t)
	s := secure(t, "a", cert, tls.NoClientCert)
	host := s.Listener.Addr().String()

	c := connect(t, Options{Primary: s.URL})
	_, err := get(c, s.URL, "/data")
	var ce *source.CertificateError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, source.Certificate{Address: host, Fingerprint: print}, ce.Certificate)
	got, ok := c.PendingCertificate()
	assert.True(t, ok)
	assert.Equal(t, print, got.Fingerprint)

	c = connect(t, Options{Primary: s.URL, Trust: map[string]string{host: print}})
	_, err = get(c, s.URL, "/data")
	require.NoError(t, err)
	_, ok = c.PendingCertificate()
	assert.False(t, ok)

	_, other := selfSigned(t)
	c = connect(t, Options{Primary: s.URL, Trust: map[string]string{host: other}})
	_, err = get(c, s.URL, "/data?password=pw")
	require.ErrorAs(t, err, &ce)
	assert.True(t, ce.Changed)
	assert.Equal(t, print, ce.Fingerprint)
	assert.Len(t, s.requests("/data"), 1, "nothing was sent past the refused handshake")
}

func TestAPinDoesNotTrustAnotherAddress(t *testing.T) {
	cert, print := selfSigned(t)
	s := secure(t, "a", cert, tls.NoClientCert)
	c := connect(t, Options{Primary: s.URL, Trust: map[string]string{"127.0.0.1:1": print}})
	_, err := get(c, s.URL, "/data")
	var ce *source.CertificateError
	require.ErrorAs(t, err, &ce)
}

func TestClientCertificateIsOffered(t *testing.T) {
	cert, print := selfSigned(t)
	client, _ := selfSigned(t)
	s := secure(t, "a", cert, tls.RequireAnyClientCert)
	trust := map[string]string{s.Listener.Addr().String(): print}
	_, err := get(connect(t, Options{Primary: s.URL, Trust: trust}), s.URL, "/data")
	require.Error(t, err)
	_, err = get(connect(t, Options{Primary: s.URL, Trust: trust, Cert: &client}), s.URL, "/data")
	require.NoError(t, err)
	require.Len(t, s.requests("/data"), 1)
}

func TestHeadersGoToTheServerAloneAndNeverIntoErrors(t *testing.T) {
	s, other := plain(t, "a"), plain(t, "b")
	c := connect(t, Options{Primary: s.URL, Headers: http.Header{"X-Key": {"s3cret"}, "Authorization": {"proxy"}}})
	req, err := http.NewRequest(http.MethodGet, s.URL+"/data", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "own")
	resp, err := c.Client().Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	sent := s.requests("/data")[0]
	assert.Equal(t, "s3cret", sent.Header.Get("X-Key"))
	assert.Equal(t, "own", sent.Header.Get("Authorization"), "the app's own header wins")
	assert.Empty(t, req.Header.Get("X-Key"), "the caller's request is left alone")

	_, err = get(c, other.URL, "/data")
	require.NoError(t, err)
	assert.Empty(t, other.requests("/data")[0].Header.Get("X-Key"))

	s.Close()
	_, err = get(c, s.URL, "/data")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret")
}

func TestAProxyThatAsksForTheHeadersGetsThemOnTheCheck(t *testing.T) {
	home := plain(t, "a")
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, "a")
	}))
	defer away.Close()
	c := connect(t, Options{Primary: home.URL, Second: away.URL, Headers: http.Header{"X-Key": {"s3cret"}}})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	got, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	assert.Equal(t, "a", got)
}

func TestAPostIsNotSentTwice(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	_, err = c.Client().Post(home.URL+"/save", "text/plain", nil)
	require.Error(t, err)
	assert.Empty(t, away.requests("/save"), "the first server may have taken it")
}

func TestErrorsAreNotCertificateErrors(t *testing.T) {
	c := connect(t, Options{Primary: "http://127.0.0.1:1"})
	_, err := get(c, "http://127.0.0.1:1", "/data")
	var ce *source.CertificateError
	require.Error(t, err)
	assert.False(t, errors.As(err, &ce))
}

func TestAPlainSecondAddressIsRefused(t *testing.T) {
	for _, second := range []string{"http://192.168.1.10:4533", "http://music.example.net", "http://100.101.1.2"} {
		_, err := New(Options{Primary: "https://music.example.net", Second: second})
		assert.ErrorIs(t, err, ErrPlainSecond, second)
	}
	for _, second := range []string{"https://192.168.1.10", "http://127.0.0.1:4533", "http://[::1]:4533", "http://localhost:4533"} {
		_, err := New(Options{Primary: "https://music.example.net", Second: second})
		assert.NoError(t, err, second)
	}
}
