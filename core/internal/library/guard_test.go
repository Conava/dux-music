package library

import (
	"crypto/x509"
	"encoding/json"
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

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/jellyfin"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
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

// Extra headers are secrets: in the keyring, only over encryption and only to
// the server they were entered for.
func TestExtraHeaders(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"values stay in the keyring", func(t *testing.T) {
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
		}},
		{"need an encrypted address", func(t *testing.T) {
			s := newReached(t, "navidrome", false)
			m, secrets := subsonicManager(t, abroad(s))
			err := m.SetConnection(t.Context(), "srv", ConnectionChange{Header: "X-Key", HeaderValue: "s3cret"})
			var r Reason
			require.ErrorAs(t, err, &r)
			assert.Equal(t, CodeHeaderNeedsHTTPS, r.Code)
			_, err = secrets.Get("srv", "header:X-Key")
			assert.ErrorIs(t, err, source.ErrNoSecret)
		}},
		{"don't follow to another server", func(t *testing.T) {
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
		}},
		{"dropped with the server or its encryption", func(t *testing.T) {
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
		}},
		{"an edit to another server takes its own", func(t *testing.T) {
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
		}},
		{"a server behind a proxy", func(t *testing.T) {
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
		}},
		{"jellyfin refuses its own", func(t *testing.T) {
			s := newReached(t, "jellyfin", true)
			secrets := &memSecrets{}
			require.NoError(t, secrets.Set("srv", "password", "pw"))
			m, _ := realSourceManager(t, "jellyfin", jellyfin.Factory, map[string]any{"url": s.URL, "username": "u"}, secrets)
			for _, name := range []string{"Authorization", "x-emby-authorization"} {
				err := m.SetConnection(t.Context(), "srv", ConnectionChange{Header: name, HeaderValue: "Basic abc"})
				assert.Equal(t, CodeBadHeader, code(t, err), name)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
