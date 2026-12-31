package jellyfin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestProbe(t *testing.T) {
	const info = `{"ServerName":"x","Version":"10.9.0","ProductName":"Jellyfin Server","Id":"abc"}`
	cases := []struct {
		name    string
		info    int
		body    string
		qc      int
		qcBody  string
		want    *bool
		wantErr error
	}{
		{"quick connect on", 200, info, 200, `true`, ptr(true), nil},
		{"quick connect off", 200, info, 200, `false`, ptr(false), nil},
		{"quick connect unreadable", 200, info, 500, ``, nil, nil},
		{"web page", 200, `<html></html>`, 200, `true`, nil, source.ErrNotRecognized},
		{"other json", 200, `{"subsonic-response":{}}`, 200, `true`, nil, source.ErrNotRecognized},
		{"not found", 404, `nope`, 200, `true`, nil, source.ErrNotRecognized},
		{"behind a login", 401, ``, 200, `true`, nil, reach.ErrRefused},
		{"forbidden", 403, ``, 200, `true`, nil, reach.ErrRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				code, body := c.info, c.body
				if r.URL.Path == "/QuickConnect/Enabled" {
					code, body = c.qc, c.qcBody
				}
				w.WriteHeader(code)
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			cl, err := NewClient(srv.URL, "", "", "d", "t", nil)
			require.NoError(t, err)
			res, err := (&Source{client: cl}).Probe(context.Background())
			if c.wantErr != nil {
				assert.ErrorIs(t, err, c.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, res.QuickConnect)
			assert.Equal(t, "Jellyfin Server", res.Type)
		})
	}

	t.Run("nothing there is not another kind of server", func(t *testing.T) {
		// Port 1 is outside the ephemeral range: unlike a closed test server's
		// port, no other server on the machine can be given it.
		cl, err := NewClient("http://127.0.0.1:1", "", "", "d", "t", nil)
		require.NoError(t, err)
		_, err = (&Source{client: cl}).Probe(context.Background())
		require.Error(t, err)
		assert.NotErrorIs(t, err, source.ErrNotRecognized)
	})
}

func ptr(b bool) *bool { return &b }
