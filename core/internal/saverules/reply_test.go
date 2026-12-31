package saverules

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

type password struct{ noSecrets }

func (password) Get(string, string) (string, error) { return "x", nil }

func TestAnErrorAnswerIsNeverSavedAsAFile(t *testing.T) {
	const (
		someMusic = `{"subsonic-response":{"status":"ok","indexes":{"lastModified":1,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`
		noMusic   = `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`
		jsonGone  = `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/a.mp3: no such file or directory"}}}`
		xmlGone   = `<?xml version="1.0"?><subsonic-response status="failed"><error code="0" message="open /music/a.mp3: no such file or directory"/></subsonic-response>`
	)
	for name, c := range map[string]struct{ reply, indexes, code string }{
		"JSON, file gone":   {jsonGone, someMusic, source.ErrFileMissing.Code},
		"XML, file gone":    {xmlGone, someMusic, source.ErrFileMissing.Code},
		"JSON, no library":  {jsonGone, noMusic, source.ErrNoMusic.Code},
		"XML, no library":   {xmlGone, noMusic, source.ErrNoMusic.Code},
		"an unknown answer": {`{"oops":true}`, someMusic, codeFailed},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/stream":
					_, _ = io.WriteString(w, c.reply)
				case "/rest/getIndexes":
					_, _ = io.WriteString(w, c.indexes)
				case "/rest/getSong":
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","song":{"id":"s1","title":"Song","suffix":"mp3"}}}`)
				default:
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","version":"1.16.1"}}`)
				}
			}))
			t.Cleanup(srv.Close)
			store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := library.NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: password{}, CacheDir: t.TempDir()})
			t.Cleanup(m.Close)
			lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
			require.NoError(t, err)
			b := store.BeginCatalog(lib.ID, 1, 1<<40)
			require.NoError(t, b.PutServerTrack(ctx, source.Track{Library: lib.ID, ID: "s1", Title: "Song"}, false))
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			folder := t.TempDir()
			r, err := Open(ctx, Config{DataDir: t.TempDir(), ConfigDir: t.TempDir(), Libraries: m, Publish: func(string, any) {}})
			require.NoError(t, err)
			t.Cleanup(r.Close)
			src, err := m.Get(lib.ID)
			require.NoError(t, err)

			err = r.fetch(ctx, src, source.Track{Library: lib.ID, ID: "s1", Title: "Song"}, job{folder: folder}, "")

			require.Error(t, err)
			assert.Equal(t, c.code, errCode(err))
			if c.code != source.ErrNoMusic.Code {
				assert.ErrorIs(t, err, transfer.ErrBroken, "tried again later")
			}
			assert.NotContains(t, err.Error(), "/music")
			files, err := filepath.Glob(filepath.Join(folder, "*"))
			require.NoError(t, err)
			assert.Empty(t, files)
		})
	}
}

// A drive that isn't mounted under an intact index fails for every song. The
// hold that follows is for rules; songs picked by hand are all tried.
func TestADeadSongHoldDoesNotStopADownloadByHand(t *testing.T) {
	ctx := context.Background()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/stream":
			asked.Add(1)
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/a.mp3: no such file or directory"}}}`)
		case "/rest/getIndexes":
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","indexes":{"lastModified":1,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`)
		case "/rest/getSong":
			_, _ = fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","song":{"id":%q,"title":"Song","suffix":"mp3"}}}`, r.FormValue("id"))
		default:
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","version":"1.16.1"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := library.NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: password{}, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
	require.NoError(t, err)
	r, err := Open(ctx, Config{DataDir: t.TempDir(), ConfigDir: t.TempDir(), Libraries: m, Publish: func(string, any) {}})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	r.Resume()
	var refs []source.Ref
	for i := range 12 {
		refs = append(refs, source.Ref{Library: lib.ID, ID: fmt.Sprint("s", i)})
	}

	for _, ref := range refs[:5] {
		r.board.Tried(ref, source.ErrFileMissing)
	}
	require.True(t, r.board.MissingHeld(lib.ID))
	r.mu.Lock()
	_, ruleWaits := r.waitsLocked(job{track: source.Track{Library: lib.ID, ID: "s0"}})
	r.mu.Unlock()
	assert.True(t, ruleWaits)

	_, err = r.SaveTracks(ctx, refs, t.TempDir())
	require.NoError(t, err)

	assert.Eventually(t, func() bool { return asked.Load() >= 12 }, testenv.Wait, time.Millisecond)
}
