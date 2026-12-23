package library

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// syncedFavorites is a synced server library whose service likes t1 and the
// album, with a rating on t2. The func returns the marks events published.
func syncedFavorites(t *testing.T) (*Manager, *Store, *catalogServer, func() []map[string]any) {
	t.Helper()
	server := newCatalogServer(3)
	server.tracks[1].Favorite = true
	m, store := catalogManager(t, server)
	_, err := m.Scan(t.Context(), "srv", nil)
	require.NoError(t, err)
	_, err = store.ApplyFavorites(t.Context(), "srv", source.SearchResult{Tracks: []source.Track{{ID: "t1"}},
		Albums: []source.Album{{ID: "al"}}}, time.Now().Unix(), func(string, string) bool { return false }, false)
	require.NoError(t, err)
	three := 3
	require.NoError(t, store.SetMark(t.Context(), "srv", source.ItemTrack, "t2", nil, &three))
	var mu sync.Mutex
	var marks []map[string]any
	m.SetPublish(func(topic string, data any) {
		if topic == TopicMarks {
			mu.Lock()
			defer mu.Unlock()
			marks = append(marks, data.(map[string]any))
		}
	})
	return m, store, server, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), marks...)
	}
}

func boolPtr(v bool) *bool { return &v }

func favoriteIDs(t *testing.T, m *Manager) []string {
	t.Helper()
	res, err := m.Favorites(t.Context())
	require.NoError(t, err)
	var ids []string
	for _, tr := range res.Tracks {
		ids = append(ids, tr.ID)
	}
	for _, al := range res.Albums {
		ids = append(ids, al.ID)
	}
	return ids
}

func syncOption(t *testing.T, m *Manager, id string) *bool {
	t.Helper()
	infos, err := m.List(t.Context())
	require.NoError(t, err)
	for _, info := range infos {
		if info.ID == id {
			return info.SyncFavorites
		}
	}
	t.Fatalf("no library %s", id)
	return nil
}

func TestSwitchingSyncOffClearsTheLibrarysFavoritesAndKeepsRatings(t *testing.T) {
	ctx := t.Context()
	m, store, server, marks := syncedFavorites(t)
	require.ElementsMatch(t, []string{"t1", "al"}, favoriteIDs(t, m))
	before, err := m.get("srv")
	require.NoError(t, err)

	send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	assert.Empty(t, send)

	assert.Empty(t, favoriteIDs(t, m))
	t2, err := store.Track(ctx, "srv", "t2")
	require.NoError(t, err)
	assert.Equal(t, 3, t2.Rating)
	lib, err := m.Library(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, false, lib.Config[source.ConfigSyncFavorites])
	assert.Equal(t, "http://a", lib.Config["url"], "other keys stay")
	assert.False(t, m.SyncFavorites("srv"))
	after, err := m.get("srv")
	require.NoError(t, err)
	assert.Same(t, before.(*catalogServer), after.(*catalogServer), "the source isn't rebuilt")
	assert.Same(t, server, after.(*catalogServer))
	assert.Contains(t, marks(), map[string]any{"library": "srv", "reset": true})

	// The option survives a restart.
	next := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return server, nil
	}}, source.Env{Secrets: noSecrets{}})
	t.Cleanup(next.Close)
	require.NoError(t, next.Load(ctx))
	assert.False(t, next.SyncFavorites("srv"), "known before the build is done")
	next.awaitAll(ctx)
	assert.Equal(t, boolPtr(false), syncOption(t, next, "srv"))
}

func TestSwitchingSyncBackOnReturnsTheAppOnlyHeartsToSend(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))

	send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
	require.NoError(t, err)
	assert.Equal(t, []MarkRef{{Kind: source.ItemTrack, ID: "t0"}}, send)
	assert.True(t, m.SyncFavorites("srv"))
	assert.Equal(t, []string{"t0"}, favoriteIDs(t, m), "the service's likes wait for the refresh")

	send, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
	require.NoError(t, err)
	assert.Empty(t, send, "the same value does nothing")
}

func TestOptionsAreRefusedWhereTheyDontApply(t *testing.T) {
	for _, tt := range []struct {
		name string
		lib  string
		o    Options
	}{
		{"local library", "loc", Options{SyncFavorites: boolPtr(false)}},
		{"nothing given", "srv", Options{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			m, store, _, _ := syncedFavorites(t)
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Local", Enabled: true,
				Config: map[string]any{}}))
			m.registry["local"] = func(l source.Library, _ source.Env) (source.Source, error) { return plainSource{l}, nil }
			lib, err := m.Library(ctx, "loc")
			require.NoError(t, err)
			m.build(lib)

			_, err = m.SetOptions(ctx, tt.lib, tt.o)
			require.Error(t, err)
			for _, id := range []string{"loc", "srv"} {
				lib, err := m.Library(ctx, id)
				require.NoError(t, err)
				assert.NotContains(t, lib.Config, source.ConfigSyncFavorites)
			}
		})
	}
}

func TestLibrariesListShowsTheOptionOnlyWhereItApplies(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Local", Enabled: true,
		Config: map[string]any{}}))
	m.registry["local"] = func(l source.Library, _ source.Env) (source.Source, error) { return plainSource{l}, nil }
	lib, err := m.Library(ctx, "loc")
	require.NoError(t, err)
	m.build(lib)

	assert.Equal(t, boolPtr(true), syncOption(t, m, "srv"))
	assert.Nil(t, syncOption(t, m, "loc"))
}

// A walk running when sync goes off is stopped before the favorites are
// cleared, so none of its pages write a like afterwards, and a new sync
// starts.
func TestSwitchingSyncOffStopsARunningWalk(t *testing.T) {
	ctx := t.Context()
	m, _, server, _ := syncedFavorites(t)
	var syncs atomic.Int32
	m.StartCatalogs(ctx, CatalogHooks{Sync: func(string) { syncs.Add(1) }})
	server.set(func() { server.stamp = "s2" })
	entered := server.holdPage()
	walked := make(chan error, 1)
	go func() { _, err := m.Scan(context.Background(), "srv", nil); walked <- err }()
	<-entered

	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	require.ErrorIs(t, <-walked, context.Canceled)
	assert.Empty(t, favoriteIDs(t, m))
	require.Eventually(t, func() bool { return syncs.Load() == 1 }, testenv.Wait, time.Millisecond)
}

// A clear that fails leaves sync off; asking for off again finishes it.
func TestSwitchingSyncOffAgainFinishesAFailedClear(t *testing.T) {
	ctx := t.Context()
	m, store, _, marks := syncedFavorites(t)
	_, err := store.db.ExecContext(ctx, `CREATE TRIGGER no_clear BEFORE UPDATE OF favorite ON marks
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	require.NoError(t, err)

	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.Error(t, err)
	require.NotEmpty(t, favoriteIDs(t, m))
	assert.NotContains(t, marks(), map[string]any{"library": "srv", "reset": true})

	_, err = store.db.ExecContext(ctx, "DROP TRIGGER no_clear")
	require.NoError(t, err)
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	assert.Empty(t, favoriteIDs(t, m))
	assert.Contains(t, marks(), map[string]any{"library": "srv", "reset": true})
	assert.False(t, m.SyncFavorites("srv"))
}

// Asking again for off with nothing left to clear publishes nothing.
func TestSwitchingSyncOffTwiceResetsOnce(t *testing.T) {
	ctx := t.Context()
	m, _, _, marks := syncedFavorites(t)
	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	n := len(marks())
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	assert.Len(t, marks(), n)
	assert.Equal(t, 1, countOf(marks(), map[string]any{"library": "srv", "reset": true}))
}

func countOf(events []map[string]any, want map[string]any) int {
	n := 0
	for _, e := range events {
		if assert.ObjectsAreEqual(want, e) {
			n++
		}
	}
	return n
}

// Hearts shown outside the lists (the queue, now playing, live results)
// learn of the cleared favorites with one event per kind, so a large library
// doesn't send one per item.
func TestSwitchingSyncOffUnmarksTheClearedFavoritesInOneEventPerKind(t *testing.T) {
	ctx := t.Context()
	m, store, _, marks := syncedFavorites(t)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
	var mu sync.Mutex
	var queued [][]string
	m.StartCatalogs(ctx, CatalogHooks{TracksMarked: func(_ context.Context, lib string, ids []string, favorite bool) {
		mu.Lock()
		defer mu.Unlock()
		if lib == "srv" && !favorite {
			queued = append(queued, slices.Sorted(slices.Values(ids)))
		}
	}})

	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	got := marks()
	for _, e := range got {
		if ids, ok := e["ids"].([]string); ok {
			slices.Sort(ids)
		}
	}
	assert.ElementsMatch(t, []map[string]any{
		{"library": "srv", "kind": source.ItemTrack, "ids": []string{"t0", "t1"}, "favorite": false},
		{"library": "srv", "kind": source.ItemAlbum, "ids": []string{"al"}, "favorite": false},
		{"library": "srv", "reset": true},
	}, got)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, [][]string{{"t0", "t1"}}, queued)
}

func TestABrokenLibrarysOptionsAreRefusedAsUnavailable(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "bad", Kind: "broken", Name: "Bad", Enabled: true,
		Config: map[string]any{"url": "http://b"}}))
	m.registry["broken"] = func(source.Library, source.Env) (source.Source, error) {
		return nil, errors.New("no keyring")
	}
	lib, err := m.Library(ctx, "bad")
	require.NoError(t, err)
	m.build(lib)

	_, err = m.SetOptions(ctx, "bad", Options{SyncFavorites: boolPtr(false)})
	require.ErrorIs(t, err, errUnavailable)
}

func TestUpdateRefusesTheSyncFavoritesKey(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := syncedFavorites(t)

	_, err := m.Update(ctx, "srv", "", map[string]any{source.ConfigSyncFavorites: false}, nil)
	require.Error(t, err)
	assert.True(t, m.SyncFavorites("srv"))
	assert.NotEmpty(t, favoriteIDs(t, m))
	lib, err := m.Library(ctx, "srv")
	require.NoError(t, err)
	assert.NotContains(t, lib.Config, source.ConfigSyncFavorites)
}

func TestRefreshFavoritesAppliesTheServicesLikesOnlyToASyncedLibrary(t *testing.T) {
	ctx := t.Context()
	t.Run("synced", func(t *testing.T) {
		m, _, server, _ := syncedFavorites(t)
		m.StartCatalogs(ctx, CatalogHooks{})
		server.set(func() {
			server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t0"}, {ID: "t1"}}, Albums: []source.Album{{ID: "al"}}}
		})

		require.NoError(t, m.RefreshFavorites(ctx, "srv"))
		assert.ElementsMatch(t, []string{"t0", "t1", "al"}, favoriteIDs(t, m))
	})
	t.Run("not synced", func(t *testing.T) {
		server := newCatalogServer(3)
		server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t2"}}}
		m, store := catalogManager(t, server)
		m.StartCatalogs(ctx, CatalogHooks{})

		require.NoError(t, m.RefreshFavorites(ctx, "srv"))
		server.set(func() { assert.Zero(t, server.favCalls, "the service isn't asked") })
		var n int
		require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM marks WHERE favorite = 1").Scan(&n))
		assert.Zero(t, n)
	})
}

// With sync off, a heart on an item the service doesn't hold is the app's
// only record of it: a walk keeps the item, and the album stays off the album
// list, which holds what the service saved.
func TestSyncOffHeartsOnCatalogOnlyItemsSurviveAWalk(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(2)
	server.albumByID = map[string]source.Album{"x": {ID: "x", Name: "Fresh", Tracks: []source.Track{{ID: "x1", Title: "One"}, {ID: "x2", Title: "Two"}}},
		"empty": {ID: "empty", Name: "No tracks"}}
	m, store := catalogManager(t, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)

	on := true
	m.MarkChanged(ctx, "srv", source.ItemTrack, "new", &on, nil)
	m.MarkChanged(ctx, "srv", source.ItemAlbum, "x", &on, nil)
	m.MarkChanged(ctx, "srv", source.ItemAlbum, "empty", &on, nil)
	require.Eventually(t, func() bool { return len(favoriteIDs(t, m)) == 3 }, testenv.Wait, time.Millisecond)
	listed, err := store.Albums(ctx, "srv", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"al"}, ids(listed))

	server.set(func() { server.stamp = "s2" })
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"new", "x", "empty"}, favoriteIDs(t, m))
	album, err := store.Album(ctx, "srv", "x")
	require.NoError(t, err)
	assert.Len(t, album.Tracks, 2)
	listed, err = store.Albums(ctx, "srv", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"al"}, ids(listed))
}

// slowFavorites answers Favorites only once released.
type slowFavorites struct {
	*catalogServer
	entered, release chan struct{}
}

func (s *slowFavorites) Favorites(ctx context.Context) (source.SearchResult, error) {
	close(s.entered)
	<-s.release
	return s.catalogServer.Favorites(ctx)
}

// The service's likes read before Sync favorites went off aren't written
// after it.
func TestARefreshAnsweredAfterSyncWentOffWritesNoLikes(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(2)
	server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t0"}}}
	slow := &slowFavorites{catalogServer: server, entered: make(chan struct{}), release: make(chan struct{})}
	m, _ := catalogManagerOf(t, server, slow)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	m.StartCatalogs(ctx, CatalogHooks{})

	refreshed := make(chan error, 1)
	go func() { refreshed <- m.RefreshFavorites(ctx, "srv") }()
	<-slow.entered
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	close(slow.release)

	require.NoError(t, <-refreshed)
	assert.Empty(t, favoriteIDs(t, m))
}

// A heart that was waiting to be sent when the likes were read can be missing
// from them; once it has gone out it is no longer pending, and the refresh
// must not take it off.
func TestARefreshKeepsAHeartSentWhileTheLikesWereRead(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(3)
	server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}}}
	slow := &slowFavorites{catalogServer: server, entered: make(chan struct{}), release: make(chan struct{})}
	m, store := catalogManagerOf(t, server, slow)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t2", boolPtr(true), nil))
	_, err = store.db.ExecContext(ctx, "UPDATE marks SET changed_at = changed_at - 60")
	require.NoError(t, err)
	var sending atomic.Bool
	sending.Store(true)
	m.StartCatalogs(ctx, CatalogHooks{Pending: func(_, _, id string) bool { return id == "t2" && sending.Load() }})

	refreshed := make(chan error, 1)
	go func() { refreshed <- m.RefreshFavorites(ctx, "srv") }()
	<-slow.entered
	sending.Store(false)
	close(slow.release)

	require.NoError(t, <-refreshed)
	assert.ElementsMatch(t, []string{"t1", "t2"}, favoriteIDs(t, m))
}
