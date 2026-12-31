package cache

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The seeded rule holds with no library yet, covers the one added later, and
// once removed stays removed.
func TestTheSeededRuleIsAnOrdinaryRule(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	require.NoError(t, e.m.Remove(ctx, e.lib))
	dir, cfg := filepath.Join(t.TempDir(), "tracks"), t.TempDir()
	open := func() *Cache {
		c, err := Open(ctx, Config{Dir: dir, ConfigDir: cfg, Libraries: e.m})
		require.NoError(t, err)
		c.pause = 0
		t.Cleanup(func() { c.Close() })
		return c
	}
	assert.False(t, OnlySeeded(cfg), "no file yet")
	require.NoError(t, SeedRules(cfg))
	assert.True(t, OnlySeeded(cfg))
	e.c = open()
	assert.Equal(t, []Rule{{Kind: KindPlayed, Limit: &Limit{Bytes: 10e9}}}, e.c.ruleList)
	e.lib = e.addServer(t, "Later")
	e.c.LibrariesChanged(ctx)
	e.play(t, "a")
	assert.Equal(t, []string{"a"}, cached(t, e.c))
	st, err := e.c.Status(ctx)
	require.NoError(t, err)
	require.Len(t, st.Rules, 1)
	assert.Equal(t, 1, st.Rules[0].Cached)
	assert.Equal(t, int64(DefaultLimit), st.Limit, "the rule fits the default size limit")

	// A song whose audio comes from another library's copy needs no download.
	disk, err := e.m.Add(ctx, "plain", "Disk", map[string]any{}, nil)
	require.NoError(t, err)
	song := source.Track{ID: "s", Title: "Tideline", Artist: "Velvet Harbour", Duration: 214}
	require.NoError(t, e.store.AddServerTrack(ctx, disk.ID, song))
	song.Library = e.lib
	e.c.Played(ctx, song)
	e.drain(t)
	assert.Equal(t, []string{"a"}, cached(t, e.c), "played from a copy")

	require.NoError(t, e.c.UpdateRule(ctx, "", KindPlayed, "", &Limit{Songs: 5}, nil))
	e.c.work.Wait()
	require.NoError(t, e.c.RemoveRule(ctx, "", Rule{Kind: KindPlayed}))
	assert.False(t, OnlySeeded(cfg))
	e.c.Close()
	require.NoError(t, SeedRules(cfg), "an existing cache.json is left alone")
	e.c = open()
	assert.Empty(t, e.c.ruleList)
}
