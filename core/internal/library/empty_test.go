package library

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/jellyfin"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestAServerWithoutItsMusicIsSaidSoUntilTheMusicIsBack(t *testing.T) {
	old := emptyEvery
	emptyEvery = 20 * time.Millisecond
	t.Cleanup(func() { emptyEvery = old })
	var gone atomic.Bool
	gone.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/getIndexes" && gone.Load():
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`)
		case r.URL.Path == "/rest/getIndexes":
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","indexes":{"lastModified":2,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`)
		default:
			_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: anyPassword{}, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	m.SetPublish(func(string, any) {})
	m.StartCatalogs(ctx, CatalogHooks{})
	said := func() bool {
		list, err := m.List(ctx)
		require.NoError(t, err)
		return slices.ContainsFunc(list[0].NoticeCodes, func(n source.Notice) bool { return n.Code == source.NoticeLibraryEmpty })
	}

	lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
	require.NoError(t, err)
	src, err := m.Get(lib.ID)
	require.NoError(t, err)
	m.catalogCheck(lib.ID, src, true)
	assert.False(t, said(), "a library the app has no songs of is only empty")
	storeSong(t, store, lib.ID)
	assert.Eventually(t, func() bool { m.catalogCheck(lib.ID, src, true); return said() }, testenv.Wait, 5*time.Millisecond, "said")

	gone.Store(false)
	assert.Eventually(t, func() bool { return !said() }, testenv.Wait, 5*time.Millisecond, "noticed that it is back, long before the next tick")
}

func storeSong(t *testing.T, store *Store, lib string) {
	t.Helper()
	b := store.BeginCatalog(lib, 1, 1<<40)
	require.NoError(t, b.PutServerTrack(context.Background(), source.Track{Library: lib, ID: "s1", Title: "Song"}, false))
	_, err := b.Finish(context.Background())
	require.NoError(t, err)
}

// The lists of a server without its drive can stay complete, so only its index
// says whether it has music: the notice must not come and go with them.
func TestOnlyTheServersIndexSaysThatItsMusicIsGone(t *testing.T) {
	old := emptyEvery
	emptyEvery = time.Hour
	t.Cleanup(func() { emptyEvery = old })
	const (
		noMusic  = `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`
		bare     = `{"subsonic-response":{"status":"ok","indexes":{"lastModified":9999999999999}}}`
		intact   = `{"subsonic-response":{"status":"ok","indexes":{"lastModified":2,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`
		fileGone = `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/a.mp3: no such file or directory"}}}`
	)
	for name, c := range map[string]struct {
		index string
		gone  bool
		why   error
	}{
		"an index without entries":      {bare, true, source.ErrNoMusic},
		"an index that is not found":    {noMusic, true, source.ErrNoMusic},
		"an intact index without files": {intact, false, source.ErrFileMissing},
	} {
		t.Run(name, func(t *testing.T) {
			var index atomic.Value
			index.Store(intact)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/getIndexes":
					_, _ = io.WriteString(w, index.Load().(string))
				case "/rest/search3":
					if r.FormValue("songOffset") == "0" {
						_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"song":[{"id":"s1","title":"Song"}]}}}`)
						return
					}
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{}}}`)
				case "/rest/stream":
					_, _ = io.WriteString(w, fileGone)
				default:
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
				}
			}))
			t.Cleanup(srv.Close)
			ctx := context.Background()
			store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: anyPassword{}, CacheDir: t.TempDir()})
			t.Cleanup(m.Close)
			m.SetPublish(func(string, any) {})
			m.StartCatalogs(ctx, CatalogHooks{})
			lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
			require.NoError(t, err)
			src, err := m.Get(lib.ID)
			require.NoError(t, err)
			said := func() bool {
				list, err := m.List(ctx)
				require.NoError(t, err)
				return slices.ContainsFunc(list[0].NoticeCodes, func(n source.Notice) bool { return n.Code == source.NoticeLibraryEmpty })
			}
			// Adding a library starts a check of its own; let it finish first.
			require.Eventually(t, func() bool {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return !m.checked[lib.ID].IsZero() && !m.checks[lib.ID]
			}, testenv.Wait, time.Millisecond)
			storeSong(t, store, lib.ID)

			index.Store(c.index)
			var rounds []bool
			for range 3 {
				m.catalogCheck(lib.ID, src, true)
				rounds = append(rounds, said())
				for i := range 6 {
					assert.ErrorIs(t, m.WhyNoStream(ctx, source.Ref{Library: lib.ID, ID: fmt.Sprint("s", i)}), c.why)
				}
				rounds = append(rounds, said())
				_, _ = m.Sync(ctx, lib.ID, nil)
				rounds = append(rounds, said())
			}

			assert.Equal(t, slices.Repeat([]bool{c.gone}, 9), rounds)
		})
	}
}

// Asking again every minute must not sign in again after a refused sign-in,
// nor reach for a library that is switched off or gone.
func TestTheRecheckStopsWhereOnlyTheUserCanHelp(t *testing.T) {
	old := emptyEvery
	emptyEvery = 20 * time.Millisecond
	t.Cleanup(func() { emptyEvery = old })
	for name, end := range map[string]func(ctx context.Context, m *Manager, id string, refuse func()) error{
		"a refused sign-in": func(_ context.Context, _ *Manager, _ string, refuse func()) error { refuse(); return nil },
		"switched off": func(ctx context.Context, m *Manager, id string, _ func()) error {
			return m.SetEnabled(ctx, id, false)
		},
		"removed": func(ctx context.Context, m *Manager, id string, _ func()) error { return m.Remove(ctx, id) },
	} {
		t.Run(name, func(t *testing.T) {
			var refused atomic.Bool
			var asked atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				switch {
				case refused.Load():
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed","error":{"code":40,"message":"Wrong username or password"}}}`)
				case r.URL.Path == "/rest/getIndexes":
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`)
				default:
					_, _ = io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
				}
			}))
			t.Cleanup(srv.Close)
			ctx := context.Background()
			store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: anyPassword{}, CacheDir: t.TempDir()})
			t.Cleanup(m.Close)
			m.SetPublish(func(string, any) {})
			m.StartCatalogs(ctx, CatalogHooks{})
			lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
			require.NoError(t, err)
			src, err := m.Get(lib.ID)
			require.NoError(t, err)
			storeSong(t, store, lib.ID)
			require.Eventually(t, func() bool {
				m.catalogCheck(lib.ID, src, true)
				m.PublishChanges(ctx)
				return src.(source.Emptiable).Empty()
			}, testenv.Wait, 5*time.Millisecond)

			require.NoError(t, end(ctx, m, lib.ID, func() { refused.Store(true) }))

			last := int32(-1)
			assert.Eventually(t, func() bool {
				now := asked.Load()
				quiet := now == last
				last = now
				return quiet
			}, 3*time.Second, 200*time.Millisecond, "still asking")
		})
	}
}

// A server emptied on purpose is cleared through Sync now like any other that
// lists nothing, and then there is nothing left to miss.
func TestAnAskedSyncOfAnEmptiedServerAsksWhatToRemove(t *testing.T) {
	old := emptyEvery
	emptyEvery = time.Hour
	t.Cleanup(func() { emptyEvery = old })
	for name, c := range map[string]struct {
		kind, stamp string
		factory     source.Factory
		reply       func(path string) string
	}{
		"subsonic": {subsonic.Kind, "1", subsonic.Factory, func(path string) string {
			if path == "/rest/getIndexes" {
				return `{"subsonic-response":{"status":"ok","indexes":{"lastModified":9999999999999}}}`
			}
			return `{"subsonic-response":{"status":"ok"}}`
		}},
		"jellyfin": {jellyfin.Kind, "2026-01-01T00:00:00Z|1", jellyfin.Factory, func(path string) string {
			switch path {
			case "/Users/AuthenticateByName":
				return `{"AccessToken":"t","User":{"Id":"u"}}`
			case "/System/Info/Public":
				return `{"Id":"s","ProductName":"Jellyfin Server","Version":"10.10.0"}`
			}
			return `{"Items":[],"TotalRecordCount":0}`
		}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, c.reply(r.URL.Path))
			}))
			t.Cleanup(srv.Close)
			ctx := context.Background()
			store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := NewManager(store, source.Registry{c.kind: c.factory}, source.Env{Secrets: anyPassword{}, CacheDir: t.TempDir()})
			t.Cleanup(m.Close)
			lib, err := m.Add(ctx, c.kind, "Server", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
			require.NoError(t, err)
			storeSong(t, store, lib.ID)
			require.NoError(t, store.SetCatalogSynced(ctx, lib.ID, c.stamp))
			src, err := m.Get(lib.ID)
			require.NoError(t, err)
			emptied := src.(source.Emptiable)

			_, err = m.Sync(ctx, lib.ID, nil)
			assert.ErrorIs(t, err, source.ErrNoMusic, "nobody there to be asked")
			assert.True(t, emptied.Empty())

			_, err = m.Scan(ctx, lib.ID, nil)
			var pending *ClearPending
			require.ErrorAs(t, err, &pending)
			assert.Equal(t, 1, pending.Tracks)

			_, err = m.ScanConfirmed(ctx, lib.ID, *pending, nil)
			require.NoError(t, err)
			n, err := store.TrackCount(ctx, lib.ID)
			require.NoError(t, err)
			assert.Zero(t, n)
			m.StartCatalogs(ctx, CatalogHooks{})
			m.catalogCheck(lib.ID, src, true)
			assert.False(t, emptied.Empty(), "nothing is stored that could be missing")
		})
	}
}
