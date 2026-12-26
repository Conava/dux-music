package library

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/subsonic"
)

// reached is a fake Subsonic server that records what arrives.
type reached struct {
	*httptest.Server
	mu    sync.Mutex
	seen  []*http.Request
	print string
	// down closes connections without an answer.
	down atomic.Bool
	// other makes it answer as another kind of server.
	other atomic.Bool
	// strangerSignIns counts the sign-ins it got while answering as another.
	strangerSignIns atomic.Int32
}

func (s *reached) signIns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.seen {
		if r.URL.Query().Get("t") != "" || r.URL.Query().Get("p") != "" {
			n++
		}
	}
	return n
}

func (s *reached) last() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[len(s.seen)-1]
}

func newReached(t *testing.T, kind string, secure bool) *reached {
	t.Helper()
	s := &reached{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Clone(r.Context()))
		s.mu.Unlock()
		if s.down.Load() {
			panic(http.ErrAbortHandler)
		}
		if strings.HasSuffix(r.URL.Path, "/stream") {
			_, _ = io.WriteString(w, "audio")
			return
		}
		answered := kind
		if s.other.Load() {
			answered = "stranger" // neither the right kind nor the wrong https one
			if r.URL.Query().Get("t") != "" || r.URL.Query().Get("p") != "" {
				s.strangerSignIns.Add(1)
			}
		}
		fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","version":"1.16.1","type":%q}}`, answered)
	}))
	if !secure {
		s.Start()
	} else {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
		require.NoError(t, err)
		tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "home"}, NotBefore: time.Now().Add(-time.Hour),
			NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
		require.NoError(t, err)
		sum := sha256.Sum256(der)
		s.print = hex.EncodeToString(sum[:])
		s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
		s.StartTLS()
	}
	t.Cleanup(s.Close)
	return s
}

func subsonicManager(t *testing.T, url string) (*Manager, *memSecrets) {
	t.Helper()
	secrets := &memSecrets{}
	require.NoError(t, secrets.Set("srv", "password", "pw"))
	m, _ := realSourceManager(t, "subsonic", subsonic.Factory, map[string]any{"url": url, "username": "u"}, secrets)
	m.Recheck(t.Context())
	return m, secrets
}

func only(t *testing.T, m *Manager) Info {
	t.Helper()
	list, err := m.List(t.Context())
	require.NoError(t, err)
	require.Len(t, list, 1)
	return list[0]
}

func TestAChangedCertificateAsksAgain(t *testing.T) {
	s := newReached(t, "navidrome", true)
	host := s.Listener.Addr().String()
	_, err := NewManager(nil, source.Registry{"subsonic": subsonic.Factory}, source.Env{}).Test(t.Context(), "subsonic",
		map[string]any{"url": s.URL, "username": "u"}, map[string]string{"password": "pw"})
	var d Detailed
	require.ErrorAs(t, err, &d)
	assert.Equal(t, CodeCertificateUntrusted, d.Code)
	assert.Equal(t, host+" "+s.print, d.Detail)

	m, _ := subsonicManager(t, s.URL)
	info := only(t, m)
	assert.Equal(t, CodeCertificateUntrusted, info.ErrorCode)
	require.NotNil(t, info.Certificate)
	assert.Equal(t, s.print, info.Certificate.Fingerprint)

	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Accept: &source.Certificate{Address: host, Fingerprint: s.print}}))
	info = only(t, m)
	assert.Empty(t, info.ErrorCode)
	assert.Nil(t, info.Certificate)

	other := strings.Repeat("ab", 32)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Accept: &source.Certificate{Address: host, Fingerprint: other}}))
	info = only(t, m)
	assert.Equal(t, CodeCertificateChanged, info.ErrorCode)
	assert.Equal(t, &source.Certificate{Address: host, Fingerprint: s.print, Changed: true}, info.Certificate)
}

func TestSecondAddressKeepsTheLibraryAndRefusesAnotherServer(t *testing.T) {
	home, away, wrong := newReached(t, "navidrome", false), newReached(t, "navidrome", false), newReached(t, "gonic", false)
	m, _ := subsonicManager(t, home.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &wrong.URL}))
	home.Close()
	m.RecheckNetwork(t.Context())
	assert.Equal(t, CodeOtherServer, only(t, m).ErrorCode)
	assert.Zero(t, wrong.signIns(), "no sign-in reached the other server")

	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &away.URL}))
	assert.Empty(t, only(t, m).ErrorCode)
	stream, err := m.Stream(t.Context(), source.Ref{Library: "srv", ID: "1"})
	require.NoError(t, err)
	resp, err := http.Get(stream.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "audio", string(body))
}

func TestHeaderValuesStayInTheKeyring(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, secrets := subsonicManager(t, s.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"}))
	assert.Equal(t, "s3cret", s.last().Header.Get("X-Key"))
	v, err := secrets.Get("srv", "header:X-Key")
	require.NoError(t, err)
	assert.Equal(t, "s3cret", v)
	listed, err := json.Marshal(only(t, m))
	require.NoError(t, err)
	assert.Contains(t, string(listed), "X-Key")
	assert.NotContains(t, string(listed), "s3cret")

	err = m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "Host", HeaderValue: "x"})
	var r Reason
	require.ErrorAs(t, err, &r)
	assert.Equal(t, CodeBadHeader, r.Code)

	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "x-key"}))
	_, err = secrets.Get("srv", "header:X-Key")
	assert.ErrorIs(t, err, source.ErrNoSecret)
	assert.Empty(t, s.last().Header.Get("X-Key"))
}

func TestHeadersDoNotFollowALibraryToAnotherServer(t *testing.T) {
	s, next, away := newReached(t, "navidrome", false), newReached(t, "navidrome", false), newReached(t, "navidrome", false)
	m, secrets := subsonicManager(t, s.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"}))
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &away.URL}))
	lib, err := m.Update(t.Context(), "srv", "", map[string]any{"url": next.URL}, map[string]string{"password": "pw"})
	require.NoError(t, err)
	assert.NotContains(t, lib.Config, source.ConfigSecondURL)
	assert.NotContains(t, lib.Config, source.ConfigHeaders)
	_, err = secrets.Get("srv", "header:X-Key")
	assert.ErrorIs(t, err, source.ErrNoSecret)
	next.mu.Lock()
	defer next.mu.Unlock()
	for _, r := range next.seen {
		assert.Empty(t, r.Header.Get("X-Key"))
	}
}

func TestAPlainSecondAddressIsRefusedAndChangesNothing(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, _ := subsonicManager(t, s.URL)
	plain := "http://192.168.1.10:4533"
	err := m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &plain})
	var r Reason
	require.ErrorAs(t, err, &r)
	assert.Equal(t, CodeSecondNeedsHTTPS, r.Code)
	lib, err := m.Library(t.Context(), "srv")
	require.NoError(t, err)
	assert.NotContains(t, lib.Config, source.ConfigSecondURL)
}

func TestAnAddressTypedWithoutASchemeIsHTTPS(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, _ := subsonicManager(t, s.URL)
	bare := "music.invalid:4533"
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &bare}))
	lib, err := m.Library(t.Context(), "srv")
	require.NoError(t, err)
	assert.Equal(t, "https://music.invalid:4533", lib.Config[source.ConfigSecondURL])
}

func TestACertificateAcceptedWithAnEditKeepsTheOthers(t *testing.T) {
	old, next := newReached(t, "navidrome", true), newReached(t, "navidrome", true)
	other := strings.Repeat("cd", 32)
	m, _ := subsonicManager(t, old.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Accept: &source.Certificate{Address: old.Listener.Addr().String(), Fingerprint: old.print}}))
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Accept: &source.Certificate{Address: "other:443", Fingerprint: other}}))
	host := old.Listener.Addr().String()
	lib, err := m.Update(t.Context(), "srv", "", map[string]any{"url": old.URL, source.ConfigTrust: map[string]any{"new:443": other}}, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{host: old.print, "other:443": other, "new:443": other}, lib.Config[source.ConfigTrust])

	// A move to another server keeps only what was accepted with the move.
	moved := next.Listener.Addr().String()
	lib, err = m.Update(t.Context(), "srv", "", map[string]any{"url": "https://127.0.0.2:1", source.ConfigTrust: map[string]any{moved: next.print}},
		map[string]string{"password": "pw"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{moved: next.print}, lib.Config[source.ConfigTrust])
}

// The window reloads the libraries on this event only.
func TestAConnectionChangeIsPublished(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, _ := subsonicManager(t, s.URL)
	m.PublishChanges(t.Context())
	var changed atomic.Int64
	m.SetPublish(func(topic string, data any) {
		if ev, ok := data.(map[string]any); ok && topic == TopicLibraries && ev["type"] == "changed" {
			changed.Add(1)
		}
	})
	for _, change := range []ConnectionChange{{Header: "X-Key", HeaderValue: "v"}, {Accept: &source.Certificate{Address: "home:443", Fingerprint: strings.Repeat("ab", 32)}}} {
		before := changed.Load()
		require.NoError(t, m.SetConnection(t.Context(), "srv", change))
		assert.Greater(t, changed.Load(), before)
	}
}
