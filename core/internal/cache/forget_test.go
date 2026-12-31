package cache

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A rule that is removed downloads nothing more and leaves no copy or failed
// listing behind, and a removed library takes its copies with it.
func TestARemovedRuleStopsAndForgets(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	two := e.addServer(t, "Two")

	s.Step("removed while its tracks are being listed, it keeps nothing")
	e.setRules(t, album("A1"))
	listing, removed := make(chan struct{}), make(chan struct{})
	e.cat.set(func(c *catalog) { c.atList = func() { close(listing); <-removed } })
	done := inBackground(func() { e.c.Sync(ctx, e.lib, all) })
	<-listing
	require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
	close(removed)
	wait(s.T, done)
	e.drain(s.T)
	assert.Empty(s, cached(s.T, e.c))

	s.Step("its queue is emptied")
	e.cat.set(func(c *catalog) { c.atList = nil })
	e.setRules(s.T, album("A1"))
	e.c.Sync(ctx, e.lib, all)
	require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
	e.c.mu.Lock()
	assert.Empty(s, e.c.queue)
	e.c.mu.Unlock()

	s.Step("its copies go, also when the client that asked is gone")
	e.setRules(s.T, album("A1"))
	e.sync(s.T)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	_ = e.c.RemoveRule(gone, e.lib, album("A1"))
	assert.Empty(s, cached(s.T, e.c))

	s.Step("what failed for it is forgotten, also for all servers")
	e.cat.set(func(c *catalog) { c.fail = true })
	for _, scope := range []string{e.lib, ""} {
		rule := Rule{Kind: KindFavorites, Library: scope}
		require.NoError(s, e.c.editRules(func([]Rule) ([]Rule, error) { return []Rule{rule}, nil }))
		e.c.Sync(ctx, e.lib, all)
		e.c.Sync(ctx, two, all)
		assert.NotEmpty(s, e.c.lists)
		require.NoError(s, e.c.RemoveRule(ctx, scope, rule))
		assert.Empty(s, e.c.lists)
	}

	s.Step("an item's read that moved to another library is no reason to look")
	e.setRules(s.T, Rule{Kind: KindFavorites})
	e.c.Sync(ctx, e.lib, all)
	e.setRules(s.T, Rule{Kind: KindFavorites, Library: two})
	e.recheckIn(s.T, soon)
	assert.Empty(s, e.c.lists)

	s.Step("its failed downloads are counted from the start again")
	ref, up := e.ref("a"), func() bool { return true }
	e.c.mu.Lock()
	e.c.queue = []job{{track: e.song("a"), sync: true}}
	e.c.mu.Unlock()
	e.c.tally.Failed(e.lib, ref, up)
	e.c.drop(e.lib, false)
	assert.Equal(s, 1, e.c.tally.Failed(e.lib, ref, up).Count)

	s.Step("the rule for all servers, while a sync releases stale coverage")
	e.cat.set(func(c *catalog) { c.fail = false })
	other := two
	everything := Rule{Kind: KindEverything}
	require.NoError(s, e.c.editRules(func([]Rule) ([]Rule, error) { return []Rule{everything}, nil }))
	e.sync(s.T)
	e.c.Sync(ctx, other, all)
	e.drain(s.T)
	require.Len(s, cached(s.T, e.c), 6)
	var once atomic.Bool
	released := make(chan error, 2)
	e.c.cfg.Prefetched = func(source.Ref) {
		if once.CompareAndSwap(false, true) {
			for _, lib := range []string{e.lib, other} {
				released <- e.c.dropStale(ctx, lib)
			}
		}
	}
	e.c.mu.Lock()
	held := e.c.pre.held
	e.c.pre.held = map[source.Ref]bool{e.ref("a"): true, {Library: other, ID: "a"}: true}
	e.c.mu.Unlock()

	require.NoError(s, e.c.RemoveRule(ctx, "", everything))
	e.c.pre.held = held

	require.True(s, once.Load())
	require.NoError(s, <-released)
	require.NoError(s, <-released)
	assert.Empty(s, cached(s.T, e.c))

	s.Step("a removed library takes its copies")
	require.NoError(s, e.c.fetch(ctx, job{track: e.song("a")}))
	st, ok := e.c.Cached(ctx, ref)
	require.True(s, ok)
	require.NoError(s, e.m.Remove(ctx, e.lib))
	assert.Empty(s, cached(s.T, e.c))
	assert.NoFileExists(s, st.URL)
}

// A turned-off library's rules keep their names (albums and artists from the
// index, a server playlist from its last sync), their coverage and copies, and
// can still be removed.
func TestALibraryTurnedOffKeepsWhatItsRulesHold(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	batch := e.m.Store().BeginCatalog(e.lib, 1, 0)
	require.NoError(t, batch.PutServerAlbum(ctx, source.Album{ID: "A1", Name: "First Light"}, false))
	require.NoError(t, batch.PutServerArtist(ctx, source.Artist{ID: "R", Name: "Artist R"}, false))
	require.NoError(t, batch.Commit())
	for _, r := range []Rule{album("A1"), {Kind: KindArtist, ID: "R"}, playlist("P")} {
		require.NoError(t, e.c.AddRule(ctx, e.lib, r))
	}
	e.settle(t)
	held := func() []string {
		ids, err := column(ctx, e.c.db, "SELECT DISTINCT id FROM covers")
		require.NoError(s, err)
		return ids
	}
	require.ElementsMatch(t, []string{"a", "b", "c", "d"}, held())

	s.Step("turned off")
	require.NoError(s, e.m.SetEnabled(ctx, e.lib, false))
	e.c.LibrariesChanged(ctx)
	e.settle(s.T)
	require.NoError(s, e.c.dropStale(ctx, e.lib))
	assert.ElementsMatch(s, []string{"a", "b", "c", "d"}, held())
	st, err := e.c.Status(ctx)
	require.NoError(s, err)
	names := map[string]string{}
	for _, r := range st.Rules {
		names[r.Kind] = r.Name
	}
	assert.Equal(s, map[string]string{KindAlbum: "First Light", KindArtist: "Artist R", KindPlaylist: "List P"}, names)

	s.Step("removing a rule, unlike losing it, deletes its copies")
	require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
	assert.ElementsMatch(s, []string{"b", "c", "d"}, cached(s.T, e.c))

	s.Step("back on, coverage without a rule is released and no copy deleted for it")
	require.NoError(s, e.m.SetEnabled(ctx, e.lib, true))
	e.setRules(s.T)
	require.NoError(s, e.c.dropStale(ctx, e.lib))
	assert.Empty(s, held())
	assert.ElementsMatch(s, []string{"b", "c", "d"}, cached(s.T, e.c))
}

// With Sync favorites off the service's likes are no favorites: a favorites
// rule lets their copies go at once, however many, keeps the app's hearts only
// and believes their removal.
func TestFavoritesRuleWithSyncOffKeepsTheAppsHearts(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	batch := e.m.Store().BeginCatalog(e.lib, 1, 0)
	require.NoError(t, batch.PutServerTrack(ctx, source.Track{ID: "c", Title: "c"}, true))
	require.NoError(t, batch.Commit())
	// More than a list can lose without being doubted.
	liked := []string{"m01", "m02", "m03", "m04", "m05", "m06", "m07", "m08", "m09", "m10", "m11", "m12"}
	e.cat.set(func(c *catalog) { c.favs = liked })
	e.setRules(t, Rule{Kind: KindFavorites})
	e.sync(t)
	require.ElementsMatch(t, liked, cached(t, e.c))
	off := false
	_, err := e.m.SetOptions(ctx, e.lib, library.Options{SyncFavorites: &off})
	require.NoError(t, err)
	hearts, err := e.m.FavoritesFor(e.lib)
	require.NoError(t, err)
	require.NoError(t, hearts.SetFavorite(ctx, source.ItemTrack, "c", true))

	e.sync(t)
	require.Equal(t, []string{"c"}, cached(t, e.c), "the service's like e stays out")

	require.NoError(t, hearts.SetFavorite(ctx, source.ItemTrack, "c", false))
	e.sync(t)
	assert.Empty(t, cached(t, e.c))
}
