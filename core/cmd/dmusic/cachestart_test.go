package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// playServer is a server library that counts plays itself; stats answers for
// it.
type playServer struct {
	lib   source.Library
	url   string
	stats *serverStats
}

type serverStats struct {
	mu     sync.Mutex
	counts map[string]int
	// hold keeps the answer back until it closes.
	hold chan struct{}
}

func (s *serverStats) set(counts map[string]int, hold chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts, s.hold = counts, hold
}

func (s *playServer) Library() source.Library { return s.lib }
func (s *playServer) Close() error            { return nil }
func (s *playServer) Track(_ context.Context, id string) (source.Track, error) {
	return source.Track{Library: s.lib.ID, ID: id, Title: id}, nil
}
func (s *playServer) StreamURL(_ context.Context, id string) (string, error) {
	return s.url + "/" + id, nil
}
func (s *playServer) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{}, nil
}
func (s *playServer) PlayStats(ctx context.Context) ([]source.Track, error) {
	s.stats.mu.Lock()
	hold := s.stats.hold
	s.stats.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, errors.New("no answer")
		}
	}
	s.stats.mu.Lock()
	defer s.stats.mu.Unlock()
	var out []source.Track
	for id, n := range s.stats.counts {
		out = append(out, source.Track{Library: s.lib.ID, ID: id, Title: id, PlayCount: n, LastPlayed: 1})
	}
	return out, nil
}

// cacheDaemon is what the cache's start needs of the daemon.
type cacheDaemon struct {
	*daemon
	lib   string
	up    chan struct{}
	stats serverStats
	cache func() []string
}

// startCache starts the cache feature as the daemon does, with rules as
// cache.json. prep runs before, for what has started by then.
func startCache(t *testing.T, rules string, prep func(d *cacheDaemon)) *cacheDaemon {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A stand-in for audio: under Go's sniffed text type it would be an error.
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("music"))
	}))
	t.Cleanup(srv.Close)
	d := &cacheDaemon{up: make(chan struct{})}
	store := openLibrary(t)
	t.Cleanup(func() { store.Close() })
	libs := library.NewManager(store, source.Registry{"fake": func(lib source.Library, _ source.Env) (source.Source, error) {
		return &playServer{lib: lib, url: srv.URL, stats: &d.stats}, nil
	}}, source.Env{Secrets: noKeys{}})
	t.Cleanup(libs.Close)
	lib, err := libs.Add(ctx, "fake", "Srv", map[string]any{}, nil)
	require.NoError(t, err)
	configDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "cache.json"), []byte(rules), 0o600))
	prefs, err := settings.Open(configDir)
	require.NoError(t, err)
	d.lib = lib.ID
	d.daemon = &daemon{Deps: ipc.Deps{Bus: ipc.NewBus(), Libraries: libs, Settings: prefs, Ctx: ctx, CacheDir: t.TempDir()},
		ConfigDir: configDir, DataDir: t.TempDir(), ready: d.up}
	lists, plays := localPlaylists.Swap(nil), historyStore.Swap(nil)
	t.Cleanup(func() {
		localPlaylists.Store(lists)
		historyStore.Store(plays)
	})
	if prep != nil {
		prep(d)
	}
	f, opened := cacheFeature()
	require.NoError(t, f.start(d.daemon))
	t.Cleanup(f.stop)
	t.Cleanup(cancel)
	d.cache = func() []string {
		entries, err := opened().List(ctx, "")
		require.NoError(t, err)
		ids := []string{}
		for _, e := range entries {
			ids = append(ids, e.Track.ID)
		}
		slices.Sort(ids)
		return ids
	}
	return d
}

type noKeys struct{}

func (noKeys) Get(string, string) (string, error) { return "", nil }
func (noKeys) Set(string, string, string) error   { return nil }
func (noKeys) Delete(string) error                { return nil }

func (d *cacheDaemon) holds(t testing.TB, want ...string) {
	t.Helper()
	assert.EventuallyWithT(t, func(c *assert.CollectT) { assert.Equal(c, want, d.cache()) }, testenv.Wait, 5*time.Millisecond)
}

// keptPlaylist is a local playlist holding the server's track d, kept on this
// device; the service starts when the returned func is called.
func keptPlaylist(t *testing.T) (rules func() string, prep func(d *cacheDaemon), start func()) {
	t.Helper()
	store, err := playlists.Open(context.Background(), filepath.Join(t.TempDir(), "playlists.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	p, err := store.Create(context.Background(), "Mix", nil)
	require.NoError(t, err)
	var svc *playlists.Service
	rules = func() string { return `{"localPlaylists": ["` + p.ID + `"]}` }
	prep = func(d *cacheDaemon) {
		require.NoError(t, store.Add(context.Background(), p.ID, []source.Track{{Library: d.lib, ID: "d"}}, 0))
		svc = &playlists.Service{Store: store, Libraries: d.Libraries, Publish: d.Bus.Publish}
	}
	return rules, prep, func() { localPlaylists.Store(svc) }
}

// The playlists start after the cache, and libraries report while they do.
func TestTheFirstSyncWaitsForEveryFeature(t *testing.T) {
	rules, prep, start := keptPlaylist(t)
	d := startCache(t, rules(), prep)

	d.Bus.Publish(library.TopicLibraries, map[string]any{"type": "changed"})
	// Long enough for a sync that doesn't wait to have asked for the playlist.
	time.Sleep(200 * time.Millisecond)
	start()
	close(d.up)

	d.holds(t, "d")
}

func TestAStartThatHangsDoesNotKeepTheCacheFromSyncing(t *testing.T) {
	wait := cacheStartWait
	cacheStartWait = 10 * time.Millisecond
	t.Cleanup(func() { cacheStartWait = wait })
	s := testenv.NewSteps(t)

	s.Step("the sync runs though the start never ends")
	rules, prep, start := keptPlaylist(t)
	d := startCache(t, rules(), func(d *cacheDaemon) { prep(d); start() })
	d.holds(s, "d")

	s.Step("a list that came after it is read once the start ends")
	rules, prep, start = keptPlaylist(t)
	d = startCache(t, rules(), prep)
	time.Sleep(200 * time.Millisecond)
	start()
	close(d.up)
	d.holds(s, "d")
}

// The server's counts arrive after the first answer, which ranks this device's
// plays alone.
func TestAMostPlayedRuleKeepsItsCopiesUntilTheServerIsCounted(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	var plays *history.Store
	d := startCache(t, `{}`, func(d *cacheDaemon) {
		require.NoError(s, os.WriteFile(filepath.Join(d.ConfigDir, "cache.json"),
			[]byte(`{"rules": [{"kind": "mostPlayed", "library": "`+d.lib+`", "limit": {"songs": 2}}]}`), 0o600))
		var err error
		plays, err = history.Open(ctx, filepath.Join(d.DataDir, "history.db"))
		require.NoError(s, err)
		t.Cleanup(func() { plays.Close() })
		plays.Server, plays.Sources = d.Libraries.Server, d.Libraries.Working
		plays.Announce(d.Bus.Publish)
		historyStore.Store(plays)
		d.stats.set(map[string]int{"a": 5, "b": 4}, nil)
	})
	close(d.up)

	s.Step("the counted server's most played are kept")
	d.holds(s, "a", "b")

	s.Step("without the server's counts nothing is let go")
	require.NoError(s, plays.ForgetServer(ctx, d.lib))
	answer := make(chan struct{})
	d.stats.set(map[string]int{"a": 9, "c": 3}, answer)
	track := source.Track{Library: d.lib, ID: "c", Title: "c"}
	_, recordErr := plays.Record(ctx, player.Listen{Seq: 1, Track: track, Start: time.Now().Unix(), Counted: true, End: player.EndPlayed})
	require.NoError(s, recordErr)
	d.Bus.Publish(history.Topic, map[string]any{"type": "played", "track": track})
	d.holds(s, "a", "b", "c")

	s.Step("once it is counted the rule holds its two")
	close(answer)
	d.holds(s, "a", "c")
}
