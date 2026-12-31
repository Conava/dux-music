package jellyfin

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// server is a Jellyfin with an id of its own that notes what carried a sign-in.
type server struct {
	*httptest.Server
	mu      sync.Mutex
	secrets int
	calls   int
}

func newServer(t *testing.T, id string, secure bool) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls++
		if strings.Contains(r.Header.Get("Authorization"), "Token=") || strings.Contains(string(body), "pw") {
			s.secrets++
		}
		s.mu.Unlock()
		switch r.URL.Path {
		case "/System/Info/Public":
			fmt.Fprintf(w, `{"Id":%q,"ProductName":"Jellyfin Server","Version":"10.11.0"}`, id)
		case "/Users/AuthenticateByName":
			fmt.Fprintf(w, `{"AccessToken":"tok","User":{"Id":%q}}`, userID)
		default:
			_, _ = io.WriteString(w, `{"Items":[],"TotalRecordCount":0}`)
		}
	}))
	if secure {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s
}

func (s *server) seen() (calls, secrets int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.secrets
}

func (s *server) print() string {
	sum := sha256.Sum256(s.Certificate().Raw)
	return hex.EncodeToString(sum[:])
}

func connected(t *testing.T, config map[string]any) *Source {
	t.Helper()
	config["username"] = "u"
	src, err := Factory(source.Library{ID: "jf", Kind: Kind, Name: "Home", Config: config},
		source.Env{Secrets: memSecrets{"jf/password": "pw"}, CacheDir: t.TempDir()})
	require.NoError(t, err)
	s := src.(*Source)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestASecondAddressOfAnotherJellyfinGetsNoSignIn(t *testing.T) {
	away, other := newServer(t, "one", false), newServer(t, "two", false)
	for _, tc := range []struct {
		name   string
		second *server
		err    error
	}{{"another server", other, reach.ErrOtherServer}, {"the same server", away, nil}} {
		t.Run(tc.name, func(t *testing.T) {
			first := newServer(t, "one", false)
			s := connected(t, map[string]any{"url": first.URL, source.ConfigSecondURL: tc.second.URL})
			_, err := s.Ping(t.Context())
			require.NoError(t, err)
			first.Close()
			s.NetworkChanged()
			_, err = s.Ping(t.Context())
			calls, secrets := tc.second.seen()
			assert.NotZero(t, calls)
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
				assert.Zero(t, secrets)
				return
			}
			assert.NoError(t, err)
			assert.NotZero(t, secrets)
		})
	}
}

func TestAJellyfinCertificateHasToBeAccepted(t *testing.T) {
	srv := newServer(t, "one", true)
	host := srv.Listener.Addr().String()
	for _, tc := range []struct {
		name, pin string
		changed   bool
	}{{name: "not accepted"}, {name: "another accepted", pin: strings.Repeat("ab", 32), changed: true}} {
		t.Run(tc.name, func(t *testing.T) {
			config := map[string]any{"url": srv.URL}
			if tc.pin != "" {
				config[source.ConfigTrust] = map[string]any{host: tc.pin}
			}
			_, err := connected(t, config).Ping(t.Context())
			var cert *source.CertificateError
			require.ErrorAs(t, err, &cert)
			assert.Equal(t, source.Certificate{Address: host, Fingerprint: srv.print(), Changed: tc.changed}, cert.Certificate)
			calls, _ := srv.seen()
			assert.Zero(t, calls, "nothing was sent")
		})
	}
	s := connected(t, map[string]any{"url": srv.URL, source.ConfigTrust: map[string]any{host: srv.print()}})
	_, err := s.Ping(t.Context())
	require.NoError(t, err)
	stream, err := s.StreamURL(t.Context(), "1")
	require.NoError(t, err)
	assert.NotContains(t, stream, host, "the player reaches a pinned server through the app")
}
