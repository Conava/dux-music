package library

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
)

type anyPassword struct{}

func (anyPassword) Get(string, string) (string, error) { return "x", nil }
func (anyPassword) Set(string, string, string) error   { return nil }
func (anyPassword) Delete(string) error                { return nil }

func TestAStreamedSongSaysWhyItsServerSentNoStream(t *testing.T) {
	const (
		ok        = `{"subsonic-response":{"status":"ok","version":"1.16.1"}}`
		someMusic = `{"subsonic-response":{"status":"ok","indexes":{"lastModified":1,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`
		noMusic   = `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`
		gone      = `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/a.mp3: no such file or directory"}}}`
	)
	for name, c := range map[string]struct {
		stream, indexes string
		want            error
		held            bool
	}{
		"the file is gone": {gone, someMusic, source.ErrFileMissing, false},
		"the library is":   {gone, noMusic, source.ErrNoMusic, true},
		"audio":            {"fLaC\x00\x00\x00\x22", someMusic, nil, false},
		"a proxy's page":   {"<!DOCTYPE html>", someMusic, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/stream":
					_, _ = io.WriteString(w, c.stream)
				case "/rest/getIndexes":
					_, _ = io.WriteString(w, c.indexes)
				default:
					_, _ = io.WriteString(w, ok)
				}
			}))
			t.Cleanup(srv.Close)
			store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: anyPassword{}, CacheDir: t.TempDir()})
			t.Cleanup(m.Close)
			lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
			require.NoError(t, err)
			ref := source.Ref{Library: lib.ID, ID: "s1"}
			storeSong(t, store, lib.ID)

			require.True(t, m.Asks(ref))
			err = m.WhyNoStream(ctx, ref)

			if c.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, c.want)
			assert.NotContains(t, err.Error(), srv.URL)
			assert.Equal(t, c.held, m.StreamFailed(ref, err))
		})
	}
}
