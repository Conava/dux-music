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

func favoriteIDs(t testing.TB, m *Manager) []string {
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

func syncOption(t testing.TB, m *Manager, id string) *bool {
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

// Off clears the library's hearts and keeps ratings, and every client hears it
// once; on again returns the app's own hearts to send.
func TestSwitchingSyncFavoritesOffAndOn(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	m, store, server, marks := syncedFavorites(s.T)
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
	require.ElementsMatch(s, []string{"t0", "t1", "al"}, favoriteIDs(s, m))
	var mu sync.Mutex
	var queued [][]string
	m.StartCatalogs(ctx, CatalogHooks{TracksMarked: func(_ context.Context, lib string, ids []string, favorite bool) {
		mu.Lock()
		defer mu.Unlock()
		if lib == "srv" && !favorite {
			queued = append(queued, slices.Sorted(slices.Values(ids)))
		}
	}})
	before, err := m.get("srv")
	require.NoError(s, err)
	off := func() []MarkRef {
		send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
		require.NoError(s, err)
		return send
	}

	s.Step("off clears the hearts, with one event per kind however many there are")
	assert.Empty(s, off())
	assert.Empty(s, favoriteIDs(s, m))
	got := marks()
	for _, e := range got {
		if ids, ok := e["ids"].([]string); ok {
			slices.Sort(ids)
		}
	}
	assert.ElementsMatch(s, []map[string]any{
		{"library": "srv", "kind": source.ItemTrack, "ids": []string{"t0", "t1"}, "favorite": false},
		{"library": "srv", "kind": source.ItemAlbum, "ids": []string{"al"}, "favorite": false},
		{"library": "srv", "reset": true},
	}, got)
	mu.Lock()
	assert.Equal(s, [][]string{{"t0", "t1"}}, queued)
	mu.Unlock()

	s.Step("ratings, other settings and the running source stay")
	t2, err := store.Track(ctx, "srv", "t2")
	require.NoError(s, err)
	assert.Equal(s, 3, t2.Rating)
	lib, err := m.Library(ctx, "srv")
	require.NoError(s, err)
	assert.Equal(s, false, lib.Config[source.ConfigSyncFavorites])
	assert.Equal(s, "http://a", lib.Config["url"])
	assert.False(s, m.SyncFavorites("srv"))
	after, err := m.get("srv")
	require.NoError(s, err)
	assert.Same(s, before.(*catalogServer), after.(*catalogServer), "the source isn't rebuilt")

	s.Step("asking for off again publishes nothing")
	n := len(marks())
	off()
	assert.Len(s, marks(), n)

	s.Step("the option survives a restart")
	next := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) {
		return server, nil
	}}, source.Env{Secrets: noSecrets{}})
	s.Cleanup(next.Close)
	require.NoError(s, next.Load(ctx))
	assert.False(s, next.SyncFavorites("srv"), "known before the build is done")
	next.awaitAll(ctx)
	assert.Equal(s, boolPtr(false), syncOption(s, next, "srv"))

	s.Step("on again returns the app's own hearts to send, and only once")
	require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
	send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
	require.NoError(s, err)
	assert.Equal(s, []MarkRef{{Kind: source.ItemTrack, ID: "t0"}}, send)
	assert.True(s, m.SyncFavorites("srv"))
	assert.Equal(s, []string{"t0"}, favoriteIDs(s, m), "the service's likes wait for the refresh")
	send, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
	require.NoError(s, err)
	assert.Empty(s, send, "the same value does nothing")
}

// An option is shown and taken only by a library it applies to.
func TestOptionsAreRefusedWhereTheyDontApply(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(s.T)
	require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Local", Enabled: true,
		Config: map[string]any{}}))
	require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "bad", Kind: "broken", Name: "Bad", Enabled: true,
		Config: map[string]any{"url": "http://b"}}))
	m.registry["local"] = func(l source.Library, _ source.Env) (source.Source, error) { return plainSource{l}, nil }
	m.registry["broken"] = func(source.Library, source.Env) (source.Source, error) { return nil, errors.New("no keyring") }
	for _, id := range []string{"loc", "bad"} {
		lib, err := m.Library(ctx, id)
		require.NoError(s, err)
		m.build(lib)
	}
	unchanged := func(ids ...string) {
		for _, id := range ids {
			lib, err := m.Library(ctx, id)
			require.NoError(s, err)
			assert.NotContains(s, lib.Config, source.ConfigSyncFavorites, id)
			assert.NotContains(s, lib.Config, source.ConfigHideAI, id)
		}
	}

	s.Step("the list shows each option only where it applies")
	assert.Equal(s, boolPtr(true), syncOption(s, m, "srv"))
	assert.Nil(s, syncOption(s, m, "loc"))
	assert.Nil(s, hideOption(s, m, "srv"))

	s.Step("a local library, an empty change and a missing filter are refused")
	for name, c := range map[string]struct {
		lib string
		o   Options
	}{
		"local library":          {"loc", Options{SyncFavorites: boolPtr(false)}},
		"nothing given":          {"srv", Options{}},
		"no AI filter to switch": {"srv", Options{HideAI: boolPtr(false)}},
	} {
		_, err := m.SetOptions(ctx, c.lib, c.o)
		assert.Error(s, err, name)
	}
	unchanged("loc", "srv")

	s.Step("a library that failed to build is refused as unavailable")
	_, err := m.SetOptions(ctx, "bad", Options{SyncFavorites: boolPtr(false)})
	require.ErrorIs(s, err, errUnavailable)

	s.Step("the key can't be slipped in through an edit")
	_, err = m.Update(ctx, "srv", "", map[string]any{source.ConfigSyncFavorites: false}, nil)
	require.Error(s, err)
	assert.True(s, m.SyncFavorites("srv"))
	assert.NotEmpty(s, favoriteIDs(s, m))
	unchanged("srv")

	s.Step("a library without favorites hands none out")
	_, err = m.FavoritesFor("loc")
	assert.ErrorContains(s, err, "does not support favorites")
	_, err = m.FavoritesFor("gone")
	assert.Error(s, err)
}
