package ipc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// accountServer is a likeServer whose account also lists likes: those sent to
// it and more of its own, set elsewhere.
type accountServer struct {
	*likeServer
	own int
}

func (s *accountServer) Favorites(context.Context) (source.SearchResult, error) {
	var out source.SearchResult
	for i := range s.own {
		out.Tracks = append(out.Tracks, source.Track{ID: fmt.Sprintf("web%d", i)})
	}
	for _, l := range s.likes() {
		var id string
		if _, err := fmt.Sscanf(l, "track:%s", &id); err == nil {
			out.Tracks = append(out.Tracks, source.Track{ID: id[:len(id)-len(":true")]})
		}
	}
	return out, nil
}

// No heart set while Sync favorites was off is lost, however many there are:
// those still waiting to be sent survive the check against the account, also
// after a restart.
func TestSyncFavoritesKeepsEveryHeartUntilItIsSent(t *testing.T) {
	const hearts = 1500
	ctx := t.Context()
	deps, likes := likeDeps(t)
	server := &accountServer{likeServer: likes, own: 800}
	path := dbPath(t)
	store, err := library.Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	require.NoError(t, store.SetCatalogSynced(ctx, "srv", "s"))
	queuePath := t.TempDir() + "/marks.json"
	// start is one run of the daemon: its queue sends a single heart and then
	// waits an hour.
	start := func() (*library.Manager, *pendingmarks.Queue, context.CancelFunc) {
		run, stop := context.WithCancel(ctx)
		libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
		require.NoError(t, libs.Load(run))
		marks := pendingmarks.Open(queuePath)
		marks.Every = time.Hour
		libs.StartCatalogs(run, library.CatalogHooks{Pending: marks.Has})
		return libs, marks, func() { stop(); libs.Close() }
	}

	libs, marks, stop := start()
	deps.Libraries, deps.Marks, deps.Ctx = libs, marks, ctx
	_, err = libs.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(false)})
	require.NoError(t, err)
	f, err := libs.FavoritesFor("srv")
	require.NoError(t, err)
	for i := range hearts {
		require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, fmt.Sprintf("t%d", i), true))
	}
	ask(t, func(w *ConnWriter, req Request) { handleLibraries(ctx, w, req, deps) },
		"libraries.setOptions", map[string]any{"library": "srv", "syncFavorites": true})
	// A check spares what changed in its own second.
	age := func() {
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
		require.NoError(t, err)
		defer db.Close()
		_, err = db.ExecContext(ctx, "UPDATE marks SET changed_at = changed_at - 60 WHERE changed_at > 0")
		require.NoError(t, err)
	}
	age()
	kept := func(libs *library.Manager) int {
		require.NoError(t, libs.RefreshFavorites(ctx, "srv"))
		ids := make([]string, hearts)
		for i := range ids {
			ids[i] = fmt.Sprintf("t%d", i)
		}
		marked, err := libs.Store().FavoriteMarks(ctx, "srv", source.ItemTrack, ids)
		require.NoError(t, err)
		return len(marked)
	}
	assert.Equal(t, hearts, kept(libs))
	stop()

	libs, marks, stop = start()
	defer stop()
	assert.GreaterOrEqual(t, marks.Len(), hearts-2)
	assert.Equal(t, hearts, kept(libs))
}

func TestSyncFavoritesStaysOffWhenTheHeartsCannotBeKept(t *testing.T) {
	ctx := t.Context()
	deps, _ := likeDeps(t)
	off, on := false, true
	_, err := deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: &off})
	require.NoError(t, err)
	_, err = deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: &on,
		Owe: func([]library.MarkRef) error {
			libs, err := deps.Libraries.Store().Libraries(ctx)
			require.NoError(t, err)
			assert.Equal(t, false, libs[0].Config[source.ConfigSyncFavorites], "queued before the switch is stored")
			return errors.New("no space")
		}})
	require.Error(t, err)
	assert.False(t, deps.Libraries.SyncFavorites("srv"))
}

// Sync favorites switched off again while the hearts are still going out: they
// stay in the app.
func TestSwitchingSyncOffKeepsTheHeartsNotSentYet(t *testing.T) {
	ctx := t.Context()
	deps, _ := likeDeps(t)
	_, err := deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(false)})
	require.NoError(t, err)
	f, err := deps.Libraries.FavoritesFor("srv")
	require.NoError(t, err)
	for i := range 3 {
		require.NoError(t, f.SetFavorite(ctx, source.ItemTrack, fmt.Sprintf("t%d", i), true))
	}
	_, err = deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(true)})
	require.NoError(t, err)

	_, err = deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(false)})
	require.NoError(t, err)

	refs, err := deps.Libraries.Store().LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.Len(t, refs, 3)
}

// Nothing waiting goes to a new address before its server was compared.
func TestNothingIsSentToAServerNotComparedYet(t *testing.T) {
	ctx := t.Context()
	deps, server := likeDeps(t)
	store := deps.Libraries.Store()
	stored, err := store.Libraries(ctx)
	require.NoError(t, err)
	stored[0].Config = map[string]any{source.ConfigUncompared: true}
	require.NoError(t, store.UpdateLibrary(ctx, stored[0]))
	require.NoError(t, deps.Libraries.Load(ctx))
	on := true
	require.NoError(t, deps.Marks.Add(pendingmarks.Change{Library: "srv", Kind: source.ItemTrack, ID: "t1", Favorite: &on}))

	FlushMarks(ctx, deps)

	assert.Empty(t, server.likes())
	assert.Equal(t, 1, deps.Marks.Len())

	// A click waits with the rest.
	_, err = setMark(ctx, deps, "marks.setFavorite", map[string]any{"library": "srv", "kind": source.ItemAlbum, "id": "al", "favorite": true})
	require.NoError(t, err)
	assert.Empty(t, server.likes())
	assert.Equal(t, 2, deps.Marks.Len())
}
