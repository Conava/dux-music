package subsonic_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
)

type aPassword struct{}

func (aPassword) Get(string, string) (string, error) { return "x", nil }
func (aPassword) Set(string, string, string) error   { return nil }
func (aPassword) Delete(string) error                { return nil }

// A server that lost its music lists every playlist with no tracks, which is
// not the same as empty playlists.
func TestPlaylistsOfAServerWithoutItsMusicAreNotShownAsEmpty(t *testing.T) {
	const (
		someMusic = `{"subsonic-response":{"status":"ok","indexes":{"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`
		noMusic   = `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`
		empty     = `{"subsonic-response":{"status":"ok","playlists":{"playlist":[{"id":"p","name":"Mix","songCount":0}]},"playlist":{"id":"p","name":"Mix","songCount":0}}}`
		full      = `{"subsonic-response":{"status":"ok","playlists":{"playlist":[{"id":"p","name":"Mix","songCount":3},{"id":"q","name":"New","songCount":0}]},"playlist":{"id":"p","name":"Mix","songCount":1,"entry":[{"id":"s","title":"S"}]}}}`
	)
	for name, c := range map[string]struct {
		lists, indexes string
		want           error
	}{
		"gone":            {empty, noMusic, source.ErrNoMusic},
		"really empty":    {empty, someMusic, nil},
		"one with tracks": {full, noMusic, nil},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/rest/getIndexes" {
					_, _ = io.WriteString(w, c.indexes)
					return
				}
				_, _ = io.WriteString(w, c.lists)
			}))
			defer srv.Close()
			src, err := subsonic.Factory(source.Library{ID: "nd", Kind: subsonic.Kind, Config: map[string]any{"url": srv.URL, "username": "demo"}}, source.Env{Secrets: aPassword{}, CacheDir: t.TempDir()})
			require.NoError(t, err)
			defer src.Close()
			pls := src.(source.Playlists)

			_, listErr := pls.Playlists(context.Background())
			_, oneErr := pls.Playlist(context.Background(), "p")

			assert.ErrorIs(t, listErr, c.want)
			assert.ErrorIs(t, oneErr, c.want)
			assert.Equal(t, c.want != nil, src.(source.Emptiable).Empty())
		})
	}
}
