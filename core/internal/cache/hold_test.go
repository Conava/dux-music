package cache

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// told records what the player is asked to resolve again.
type told struct {
	mu   sync.Mutex
	refs []string
}

func (r *told) add(ref source.Ref) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refs = append(r.refs, ref.ID)
}

func (r *told) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.refs
	r.refs = nil
	return out
}

// limitTo sets the size limit while the prefetch worker runs.
func (e *env) limitTo(bytes int64) {
	e.c.mu.Lock()
	defer e.c.mu.Unlock()
	e.c.limit = bytes
}

// kept waits until the cache has taken the copies of ids.
func (e *env) kept(t *testing.T, ids ...string) {
	t.Helper()
	require.Eventually(t, func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		return !slices.ContainsFunc(ids, func(id string) bool {
			b := e.c.pre.buf[source.Ref{Library: e.lib, ID: id}]
			return b == nil || !b.kept
		})
	}, testenv.Wait, 5*time.Millisecond)
}

// lined is what the player would hold for id: the file or address it plays.
func (e *env) lined(t *testing.T, id string) string {
	t.Helper()
	st, err := e.m.Stream(context.Background(), e.ref(id))
	require.NoError(t, err)
	return st.URL
}

// The playing and the next tracks' files stay when the cache makes room,
// and the size limit holds again once they are past.
func TestEvictionSparesTheWindow(t *testing.T) {
	for _, tt := range []struct {
		name  string
		rule  Limit
		bytes int64
		// old are cached before anything plays, least recently played first.
		old  []string
		want int
	}{
		{"rule of a few songs", Limit{Songs: 2}, 1000, nil, 2},
		{"rule of a few bytes", Limit{Bytes: 90}, 1000, nil, 2},
		{"size limit for three", Limit{Songs: 100}, 130, nil, 3},
		{"full cache with an old next track", Limit{Songs: 100}, 200, []string{"c", "o1", "o2", "o3", "b"}, 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx := pf(t)
			e.limitTo(tt.bytes)
			e.setRules(t, Rule{Kind: KindPlayed, Limit: &tt.rule})
			for i, id := range tt.old {
				e.play(t, id)
				_, err := e.c.db.ExecContext(ctx, "UPDATE entries SET played = ?, used = ? WHERE id = ?", i+1, i+1, id)
				require.NoError(t, err)
			}
			e.c.SetPrefetch(ctx, false)
			q := queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d", "f")
			e.at(ctx, player.StatePlaying, 0, q)
			if tt.old == nil {
				e.kept(t, "b", "c", "d")
			} else {
				e.kept(t, "d")
			}
			e.c.Played(ctx, q.Items[1].Track)
			playing, next := e.lined(t, "b"), e.lined(t, "c")
			require.NotContains(t, next, prefetchDir, "the next track plays the cache's copy")

			e.at(ctx, player.StatePlaying, 1, q)
			e.kept(t, "f")
			time.Sleep(100 * time.Millisecond)
			assert.FileExists(t, playing)
			assert.FileExists(t, next)

			e.at(ctx, player.StateStopped, 1, q)
			assert.Eventually(t, func() bool { return len(cached(t, e.c)) <= tt.want }, 5*time.Second, 5*time.Millisecond,
				"cached %v", cached(t, e.c))
		})
	}
}

// A lined-up copy deleted by hand, with its rule or by a sync is told to the
// player, which gets something that is there.
func TestDeletingALinedUpCopy(t *testing.T) {
	for _, tt := range []struct {
		name string
		// favorite has the next track kept as a favorite, not as played.
		favorite bool
		delete   func(e *env, ctx context.Context) error
	}{
		{name: "heart removed", favorite: true, delete: func(e *env, ctx context.Context) error {
			e.cat.set(func(c *catalog) { c.favs = []string{"x"} })
			e.c.Favorited(ctx, e.lib)
			return nil
		}},
		{name: "rule removed", delete: func(e *env, ctx context.Context) error { return e.c.RemoveRule(ctx, e.lib, Rule{Kind: KindPlayed}) }},
		{name: "all removed", delete: func(e *env, ctx context.Context) error { return e.c.Clear(ctx, "") }},
		{name: "track deleted", delete: func(e *env, ctx context.Context) error { return e.c.Delete(ctx, e.ref("c"), false) }},
		{name: "track excluded", delete: func(e *env, ctx context.Context) error { return e.c.Delete(ctx, e.ref("c"), true) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx := pf(t)
			var r told
			e.c.cfg.Prefetched = r.add
			rule := Rule{Kind: KindPlayed, Limit: &Limit{Songs: 100}}
			if tt.favorite {
				rule = Rule{Kind: KindFavorites}
				e.cat.set(func(c *catalog) { c.favs = []string{"c", "x"} })
			}
			e.setRules(t, rule)
			if tt.favorite {
				e.sync(t)
			}
			e.c.SetPrefetch(ctx, false)
			q := queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d")
			e.at(ctx, player.StatePlaying, 0, q)
			if tt.favorite {
				e.buffer(t, "b", "d")
			} else {
				e.kept(t, "b", "c", "d")
			}
			e.at(ctx, player.StatePlaying, 1, q)
			old := e.lined(t, "c")
			r.take()

			require.NoError(t, tt.delete(e, ctx))

			assert.Contains(t, r.take(), "c")
			now := e.lined(t, "c")
			assert.NotEqual(t, old, now)
			if _, err := os.Stat(now); err != nil {
				assert.Contains(t, now, "http", "neither a file nor the stream")
			}
		})
	}
}

// Copies further off don't keep the next track out of a full buffer.
func TestPrefetchMakesRoomForTheNextTrack(t *testing.T) {
	e, ctx := pf(t)
	e.limitTo(120)
	e.c.SetPrefetch(ctx, false)
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b", "c", "d"))
	e.buffer(t, "b", "c", "d")
	e.at(ctx, player.StatePlaying, 1, queueOf(e.lib, player.RepeatOff, "a", "b", "x", "c", "d"))
	e.buffer(t, "b", "x", "c")
	assert.Equal(t, 1, e.hits("d"), "the furthest copy went and isn't fetched again")
}
