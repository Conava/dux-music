package library

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/Conava/dux-music/core/internal/reach"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/jellyfin"
	"github.com/Conava/dux-music/core/internal/source/subsonic"
)

// abroad is a plain server's URL under a name that isn't recognized as
// loopback, so it counts as an address on the network.
func abroad(s *reached) string { return strings.Replace(s.URL, "127.0.0.1", "0.0.0.0", 1) }

func onNetwork(t *testing.T, name *string) {
	old := reach.CurrentNetwork
	reach.CurrentNetwork = func() string { return *name }
	t.Cleanup(func() { reach.CurrentNetwork = old })
}

func (s *reached) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.seen)
}

func trustOf(s *reached) ConnectionChange {
	return ConnectionChange{Accept: &source.Certificate{Address: s.Listener.Addr().String(), Fingerprint: s.print}}
}

// clientCertFile writes a PKCS #12 file with the password "pw".
func clientCertFile(t *testing.T) string {
	t.Helper()
	cert := newReached(t, "navidrome", true).TLS.Certificates[0]
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	require.NoError(t, err)
	data, err := pkcs12.Modern.Encode(cert.PrivateKey, leaf, nil, "pw")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "me.p12")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestExtraHeadersNeedAnEncryptedAddress(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, secrets := subsonicManager(t, abroad(s))
	err := m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"})
	var r Reason
	require.ErrorAs(t, err, &r)
	assert.Equal(t, CodeHeaderNeedsHTTPS, r.Code)
	_, err = secrets.Get("srv", "header:X-Key")
	assert.ErrorIs(t, err, source.ErrNoSecret)
}

func TestThePlainAddressIsConfirmedWhenTheConnectionIsSaved(t *testing.T) {
	home, away := newReached(t, "navidrome", false), newReached(t, "navidrome", true)
	network := "home"
	onNetwork(t, &network)
	m, _ := subsonicManager(t, abroad(home))
	require.NoError(t, m.SetConnection(t.Context(), "srv", trustOf(away)))
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &away.URL}))

	answeredBy := func(want *reached) {
		t.Helper()
		h, a := home.count(), away.count()
		src, err := m.get("srv")
		require.NoError(t, err)
		_, err = src.(source.Pinger).Ping(t.Context())
		require.NoError(t, err)
		if want == home {
			assert.Greater(t, home.count(), h, "the plain address")
			return
		}
		assert.Equal(t, h, home.count(), "nothing went to the plain address")
		assert.Greater(t, away.count(), a)
	}
	answeredBy(home)
	network = "cafe"
	answeredBy(away)
	// Editing the sign-in away from home keeps what was confirmed there.
	_, err := m.Update(t.Context(), "srv", "", map[string]any{"url": abroad(home)}, map[string]string{"password": "pw"})
	require.NoError(t, err)
	answeredBy(away)
	network = "home"
	m.forgetAddresses("srv")
	answeredBy(home)

	// A new first address typed in is confirmed where that happens.
	_, err = m.Update(t.Context(), "srv", "", map[string]any{"url": abroad(home) + "/music"}, map[string]string{"password": "pw"})
	require.NoError(t, err)
	answeredBy(home)
}

func TestTheClientCertificateAndHeadersAreDroppedWithTheServerOrItsEncryption(t *testing.T) {
	for _, name := range []string{"another server", "https to http"} {
		t.Run(name, func(t *testing.T) {
			s := newReached(t, "navidrome", true)
			m, secrets := subsonicManager(t, s.URL)
			require.NoError(t, m.SetConnection(t.Context(), "srv", trustOf(s)))
			path, pw := clientCertFile(t), "pw"
			require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{ClientCert: &path, ClientCertPassword: &pw}))
			require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"}))
			next := strings.Replace(s.URL, "https://", "http://", 1)
			if name == "another server" {
				next = newReached(t, "navidrome", false).URL
			}
			lib, err := m.Update(t.Context(), "srv", "", map[string]any{"url": next}, map[string]string{"password": "pw"})
			require.NoError(t, err)
			assert.NotContains(t, lib.Config, source.ConfigClientCert)
			assert.NotContains(t, lib.Config, source.ConfigHeaders)
			for _, key := range []string{"header:X-Key", source.SecretClientCert} {
				_, err = secrets.Get("srv", key)
				assert.ErrorIs(t, err, source.ErrNoSecret, key)
			}
		})
	}
}

func TestRemovingALibraryForgetsItsServer(t *testing.T) {
	s, away := newReached(t, "navidrome", false), newReached(t, "navidrome", false)
	m, _ := subsonicManager(t, s.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &away.URL}))
	off := false
	_, err := m.SetOptions(t.Context(), "srv", Options{SyncQueue: &off})
	require.NoError(t, err)
	state := reach.StateFile(m.env.CacheDir, "srv")
	require.FileExists(t, state)
	require.NoError(t, m.Remove(t.Context(), "srv"))
	assert.NoFileExists(t, state)
	assert.Empty(t, m.queueOff)
}

func TestASecondAddressThatFailsIsToldWhenSaved(t *testing.T) {
	home, other, away := newReached(t, "navidrome", false), newReached(t, "gonic", false), newReached(t, "navidrome", false)
	gone := newReached(t, "navidrome", false)
	gone.Close()
	m, _ := subsonicManager(t, home.URL)
	for _, tc := range []struct{ address, code string }{
		{other.URL, CodeOtherServer}, {gone.URL, CodeServerUnreachable}, {away.URL, ""},
	} {
		require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &tc.address}))
		if tc.code == "" {
			assert.NoError(t, m.SecondAddressProblem("srv"))
		} else {
			assert.Equal(t, tc.code, code(t, m.SecondAddressProblem("srv")), tc.address)
		}
	}
}

// proxy asks for the header before it lets anything through to a server of the
// kind, as an access proxy does.
func proxy(t *testing.T, kind string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("X-Key") != "s3cret":
			w.WriteHeader(http.StatusForbidden)
		case kind == "subsonic":
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","version":"1.16.1","type":"navidrome"}}`)
		default:
			fmt.Fprint(w, `{"Id":"one","ProductName":"Jellyfin Server","Version":"10.11.0"}`)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func code(t *testing.T, err error) string {
	t.Helper()
	var r Reason
	require.ErrorAs(t, err, &r)
	return r.Code
}

func TestAServerBehindAProxyIsAddedWithItsHeaders(t *testing.T) {
	headers := Connection{Headers: map[string]string{"X-Key": "s3cret"}}
	for kind, factory := range map[string]source.Factory{"subsonic": subsonic.Factory, "jellyfin": jellyfin.Factory} {
		t.Run(kind, func(t *testing.T) {
			s := proxy(t, kind)
			m := NewManager(nil, source.Registry{kind: factory}, source.Env{CacheDir: t.TempDir()})
			_, err := m.ProbeAddress(t.Context(), kind, s.URL, Connection{})
			assert.Equal(t, CodeAddressRefused, code(t, err))
			_, err = m.ProbeAddress(t.Context(), kind, s.URL, headers)
			require.NoError(t, err)
		})
	}

	s := proxy(t, "subsonic")
	m, secrets := subsonicManager(t, s.URL)
	config, keys := map[string]any{"url": s.URL, "username": "u"}, map[string]string{"password": "pw"}
	require.NoError(t, headers.Apply(config, keys))
	_, err := m.Test(t.Context(), "subsonic", config, keys)
	require.NoError(t, err)
	assert.Equal(t, []any{"X-Key"}, config[source.ConfigHeaders])

	// Editing tests with what the library has stored, for its own host only.
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"}))
	stored, err := secrets.Get("srv", "header:X-Key")
	require.NoError(t, err)
	require.Equal(t, "s3cret", stored)
	_, err = m.TestLibrary(t.Context(), "srv", "subsonic", map[string]any{"url": s.URL, "username": "u"}, map[string]string{"password": "new"})
	require.NoError(t, err)
	other := proxy(t, "subsonic")
	_, err = m.TestLibrary(t.Context(), "srv", "subsonic", map[string]any{"url": other.URL, "username": "u"}, map[string]string{"password": "new"})
	require.Error(t, err)
}

func TestAServerThatWantsAClientCertificateSaysSo(t *testing.T) {
	s := newReached(t, "navidrome", true)
	cfg := s.TLS.Clone()
	s.Close()
	strict := httptest.NewUnstartedServer(s.Config.Handler)
	cfg.ClientAuth = tls.RequireAnyClientCert
	strict.TLS = cfg
	strict.StartTLS()
	t.Cleanup(strict.Close)
	trust := Connection{Trust: map[string]any{strict.Listener.Addr().String(): s.print}}
	m := NewManager(nil, source.Registry{"subsonic": subsonic.Factory}, source.Env{CacheDir: t.TempDir()})
	_, err := m.ProbeAddress(t.Context(), "subsonic", strict.URL, trust)
	assert.Equal(t, CodeClientCertificateNeeded, code(t, err))
	trust.ClientCert, trust.ClientCertPassword = clientCertFile(t), "pw"
	_, err = m.ProbeAddress(t.Context(), "subsonic", strict.URL, trust)
	require.NoError(t, err)
}

func TestJellyfinRefusesTheHeadersItSendsItself(t *testing.T) {
	s := newReached(t, "jellyfin", true)
	secrets := &memSecrets{}
	require.NoError(t, secrets.Set("srv", "password", "pw"))
	m, _ := realSourceManager(t, "jellyfin", jellyfin.Factory, map[string]any{"url": s.URL, "username": "u"}, secrets)
	for _, name := range []string{"Authorization", "x-emby-authorization"} {
		err := m.SetConnection(t.Context(), "srv", ConnectionChange{Header: name, HeaderValue: "Basic abc"})
		assert.Equal(t, CodeBadHeader, code(t, err), name)
	}
}

func TestASecondAddressSavedAwayFromHomeWorksThereAndAtHome(t *testing.T) {
	home, away := newReached(t, "navidrome", false), newReached(t, "navidrome", true)
	network := "cafe"
	onNetwork(t, &network)
	m, _ := subsonicManager(t, abroad(home))
	home.down.Store(true)
	require.NoError(t, m.SetConnection(t.Context(), "srv", trustOf(away)))
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &away.URL}))

	at := func(where string, want *reached) {
		t.Helper()
		network = where
		home.down.Store(where != "home")
		m.forgetAddresses("srv")
		h, a := home.count(), away.count()
		src, err := m.get("srv")
		require.NoError(t, err)
		_, err = src.(source.Pinger).Ping(t.Context())
		require.NoError(t, err, where)
		if want == home {
			assert.Greater(t, home.count(), h)
			return
		}
		assert.Greater(t, away.count(), a)
		assert.Equal(t, h, home.count(), "nothing went to the plain address")
	}
	held := func() bool { return only(t, m).OtherNetwork }

	at("cafe", away)
	at("home", away)
	assert.True(t, held(), "home was never confirmed, which the library says")
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{UseHere: true}))
	assert.False(t, held())
	at("home", home)
	at("cafe", away)

	// What was known of the server is gone.
	require.NoError(t, os.Remove(reach.StateFile(m.env.CacheDir, "srv")))
	at("cafe", away)
	at("home", away)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{UseHere: true}))
	at("home", home)

	// Confirming needs the server to answer there.
	network = "elsewhere"
	home.down.Store(true)
	m.forgetAddresses("srv")
	assert.Error(t, m.SetConnection(t.Context(), "srv", ConnectionChange{UseHere: true}))
	assert.True(t, held())
}

func TestAnEditToAnotherServerTakesItsHeaders(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, secrets := subsonicManager(t, s.URL)
	require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "old"}))
	next := proxy(t, "subsonic")
	config, keys := map[string]any{"url": next.URL}, map[string]string{"password": "pw"}
	require.NoError(t, Connection{Headers: map[string]string{"X-Key": "s3cret"}}.Apply(config, keys))
	lib, err := m.Update(t.Context(), "srv", "", config, keys)
	require.NoError(t, err)
	assert.Equal(t, []any{"X-Key"}, lib.Config[source.ConfigHeaders])
	v, err := secrets.Get("srv", "header:X-Key")
	require.NoError(t, err, "the new server's secret stays though the old one had its name")
	assert.Equal(t, "s3cret", v)
	assert.Empty(t, only(t, m).ErrorCode)

	// For the same server they are changed with the connection settings.
	config, keys = map[string]any{"url": next.URL}, map[string]string{}
	require.NoError(t, Connection{Headers: map[string]string{"X-Other": "v"}}.Apply(config, keys))
	_, err = m.Update(t.Context(), "srv", "", config, keys)
	require.Error(t, err)
}
