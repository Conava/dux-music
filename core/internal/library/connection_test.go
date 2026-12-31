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
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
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

// A library's second address: the same server, over HTTPS, checked when saved.
func TestASecondAddress(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"keeps the library, refuses another server", func(t *testing.T) {
			home, away, wrong := newReached(t, "navidrome", false), newReached(t, "navidrome", false), newReached(t, "gonic", false)
			m, _ := subsonicManager(t, home.URL)
			require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &wrong.URL}))
			home.Close()
			m.NetworkChanged()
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
		}},
		{"a plain one is refused", func(t *testing.T) {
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
		}},
		{"no scheme means HTTPS", func(t *testing.T) {
			s := newReached(t, "navidrome", false)
			m, _ := subsonicManager(t, s.URL)
			bare := "music.invalid:4533"
			require.NoError(t, m.SetConnection(t.Context(), "srv", ConnectionChange{SecondAddress: &bare}))
			lib, err := m.Library(t.Context(), "srv")
			require.NoError(t, err)
			assert.Equal(t, "https://music.invalid:4533", lib.Config[source.ConfigSecondURL])
		}},
		{"a failing one is told when saved", func(t *testing.T) {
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
		}},
		{"saved away from home", func(t *testing.T) {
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
		}},
		{"the plain address is confirmed when saved", func(t *testing.T) {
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
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// Certificates and what happens to the connection settings around them.
func TestConnectionSettings(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"a changed certificate asks again", func(t *testing.T) {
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
		}},
		{"accepting one keeps the others", func(t *testing.T) {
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
		}},
		{"a wanted client certificate says so", func(t *testing.T) {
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
		}},
		// The window reloads the libraries on this event only.
		{"a change is published", func(t *testing.T) {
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
		}},
		{"removal forgets the server", func(t *testing.T) {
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
		}},
		{"only a syncing library offers a queue store", func(t *testing.T) {
			s := newReached(t, "navidrome", false)
			m, _ := subsonicManager(t, s.URL)
			info := only(t, m)
			require.NotNil(t, info.SyncQueue)
			assert.True(t, *info.SyncQueue, "on unless turned off")
			stores := m.QueueStores()
			require.Len(t, stores, 1)
			assert.Equal(t, "srv", stores[0].ID)
			assert.Equal(t, "Server", stores[0].Name)

			off := false
			_, err := m.SetOptions(t.Context(), "srv", Options{SyncQueue: &off})
			require.NoError(t, err)
			assert.False(t, *only(t, m).SyncQueue)
			assert.Empty(t, m.QueueStores())

			require.NoError(t, m.SetEnabled(t.Context(), "srv", false))
			on := true
			_, err = m.SetOptions(t.Context(), "srv", Options{SyncQueue: &on})
			require.Error(t, err, "a disabled library has no source")
			assert.Empty(t, m.QueueStores())
		}},
		// A client certificate is named by a full path; one below the home folder
		// is written out, and an empty one is dropped.
		{"a client certificate's path", func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			s := newReached(t, "navidrome", true)
			m, _ := subsonicManager(t, s.URL)
			lib, err := m.Library(t.Context(), "srv")
			require.NoError(t, err)
			path := func(given string) (any, error) {
				config, _, _, err := connectionConfig(lib.Config, ConnectionChange{ClientCert: &given})
				return config[source.ConfigClientCert], err
			}
			got, err := path(" ~/me.pem ")
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(home, "me.pem"), got)
			_, err = path("me.pem")
			assert.Equal(t, CodeClientCertificate, refusal(err).Code)
			got, err = path("")
			require.NoError(t, err)
			assert.Nil(t, got)

			// Nothing but a SHA-256 is trusted, an empty one takes the trust back,
			// and the first address is no second one.
			trust := func(print string) (any, error) {
				config, _, _, err := connectionConfig(map[string]any{source.ConfigTrust: map[string]any{"h": strings.Repeat("ab", 32)}},
					ConnectionChange{Accept: &source.Certificate{Address: "h", Fingerprint: print}})
				return config[source.ConfigTrust], err
			}
			_, err = trust("zz")
			assert.ErrorContains(t, err, "64 hex digits")
			got, err = trust("")
			require.NoError(t, err)
			assert.Nil(t, got)
			first := s.URL + "/"
			_, _, _, err = connectionConfig(lib.Config, ConnectionChange{SecondAddress: &first})
			assert.Equal(t, CodeBadAddress, refusal(err).Code)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
