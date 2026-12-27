package subsonic

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Over plain http "auto" never sends the typed password, neither as itself nor
// as an API key, whatever the server answers or an earlier run cached.
func TestAutoSignInNeverSendsThePasswordOverHTTP(t *testing.T) {
	const password = "hunter2-password"
	for name, cached := range map[string]string{
		"first sign-in": "", "API key cached": `{"auth":"apiKey"}`, "password cached": `{"auth":"password"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var sent []string
			// refuses the token and offers API keys, as whoever answers in
			// the server's place can
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				sent = append(sent, r.URL.RawQuery)
				mu.Unlock()
				if strings.HasSuffix(r.URL.Path, "getOpenSubsonicExtensions") {
					_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","version":"1.16.1","openSubsonicExtensions":[{"name":"apiKeyAuthentication"}]}}`))
					return
				}
				_, _ = w.Write([]byte(`{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":41,"message":"no tokens"}}}`))
			}))
			t.Cleanup(srv.Close)
			state := filepath.Join(t.TempDir(), "state.json")
			if cached != "" {
				require.NoError(t, os.WriteFile(state, []byte(cached), 0o600))
			}
			c, err := NewClient(srv.URL, "demo", password, AuthAuto, state, srv.Client())
			require.NoError(t, err)
			s := &Source{client: c}

			_, err = c.Probe(context.Background())
			assert.ErrorIs(t, err, errPasswordOverHTTP, "the user is told what would be needed")
			stream, err := s.StreamURL(context.Background(), "t1")
			if err == nil {
				sent = append(sent, stream)
			}

			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, sent)
			for _, q := range sent {
				assert.NotContains(t, q, password)
				assert.NotContains(t, q, hex.EncodeToString([]byte(password)))
			}
		})
	}
}
