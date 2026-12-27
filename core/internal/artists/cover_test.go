package artists

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoverURL(t *testing.T) {
	var hits, down atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if down.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/ws/2/release-group/":
			reply(map[string]any{"release-groups": []any{
				map[string]any{"id": "rg-hit", "title": "Hit", "score": 100, "artist-credit": []any{map[string]any{"name": "Band"}}},
				map[string]any{"id": "rg-near", "title": "Near Miss", "score": 100, "artist-credit": []any{map[string]any{"name": "Band"}}},
			}})
		case "/release-group/rg-hit":
			reply(map[string]any{"images": []any{map[string]any{"front": true, "thumbnails": map[string]string{"250": "http://coverartarchive.org/release/x/1-250.jpg"}}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	s := New(Config{Secrets: noSecrets{}, CacheDir: t.TempDir()})
	s.online.mbGap, s.online.mbBackoff = 0, 0
	s.online.ep = Endpoints{MusicBrainz: srv.URL, CoverArt: srv.URL}

	const found = "https://coverartarchive.org/release/x/1-250.jpg"
	for _, c := range []struct{ name, artist, album, want string }{
		{"archive match", "Band", "Hit", found},
		{"another artist", "Other", "Hit", ""},
		{"no same-named release group", "Band", "Near", ""},
		{"no album", "Band", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := s.CoverURL(context.Background(), c.artist, c.album)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}

	t.Run("answers are cached, failures are not", func(t *testing.T) {
		before := hits.Load()
		for album, want := range map[string]string{"Hit": found, "Near": ""} {
			got, err := s.CoverURL(context.Background(), "Band", album)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
		assert.Equal(t, before, hits.Load())

		down.Store(1)
		_, err := s.CoverURL(context.Background(), "Band", "Fresh")
		require.Error(t, err)
		down.Store(0)
		before = hits.Load()
		got, err := s.CoverURL(context.Background(), "Band", "Fresh")
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.Greater(t, hits.Load(), before)
	})
}

// The window shows a found cover from a local copy, which the daemon fetches
// over the app's proxy.
func TestPictureIsALocalCopy(t *testing.T) {
	var hits atomic.Int32
	const png = "\x89PNG\r\n\x1a\nrest"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/page" {
			_, _ = w.Write([]byte("<html>"))
			return
		}
		_, _ = w.Write([]byte(png))
	}))
	t.Cleanup(srv.Close)
	s := New(Config{Secrets: noSecrets{}, CacheDir: t.TempDir()})

	for range 2 {
		path, err := s.Picture(context.Background(), srv.URL+"/front.png")
		require.NoError(t, err)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, png, string(data))
	}
	assert.EqualValues(t, 1, hits.Load(), "kept")

	_, err := s.Picture(context.Background(), srv.URL+"/page")
	assert.Error(t, err, "not a picture")
}
