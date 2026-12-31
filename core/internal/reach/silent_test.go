package reach

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A muted server still confirms what it is sent, unlike a dead path.
func init() { link.Unsent = testenv.Muted }

// A server library's pooled connection that went silent is replaced, and a
// change on the server is not sent a second time.
func TestASilentConnectionToAServer(t *testing.T) {
	tests := []struct {
		name   string
		change bool
		again  int32
	}{
		{"what only reads is asked again", false, 1},
		{"a change is not", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				_, _ = io.WriteString(w, "ok")
			}))
			conns := &testenv.MuteListener{Listener: srv.Listener}
			srv.Listener = conns
			srv.Start()
			defer srv.Close()
			defer srv.CloseClientConnections()
			c, err := New(Options{Primary: srv.URL})
			require.NoError(t, err)
			defer c.Close()
			get := func(change bool) error {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				if change {
					ctx = source.ForChange(ctx)
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/rest/star", nil)
				require.NoError(t, err)
				resp, err := c.Client().Do(req)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				_, err = io.ReadAll(resp.Body)
				return err
			}
			require.NoError(t, get(false))
			hits.Store(0)
			conns.Mute()
			err = get(tt.change)
			assert.Equal(t, tt.change, err != nil, "%v", err)
			// The muted server still reads nothing, so only a new connection counts.
			assert.Equal(t, tt.again, hits.Load())
		})
	}
}
