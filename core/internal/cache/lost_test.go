package cache

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// An edit after cache.json got corrupted writes a file without the rules and
// the limit it held. Neither was taken back by anyone.
func TestRulesLostWithACorruptCacheJSONDeleteNoCopies(t *testing.T) {
	ctx := context.Background()
	tests := map[string]func(e *env) error{
		"then a rule is added":    func(e *env) error { return e.c.AddRule(ctx, e.lib, album("A2")) },
		"then a playlist is kept": func(e *env) error { return e.c.AddRule(ctx, "", playlist("other")) },
		"then a rule is removed":  func(e *env) error { return e.c.RemoveRule(ctx, e.lib, album("A2")) },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			lists := func(cfg *Config) {
				cfg.LocalPlaylist = func(_ context.Context, id string) ([]source.Track, error) {
					if id != "mix" {
						return nil, nil
					}
					return []source.Track{{Library: e.lib, ID: "d"}}, nil
				}
			}
			lists(&e.c.cfg)
			e.setRules(t, album("A1"))
			require.NoError(s, e.c.writeKey("localPlaylists", []string{"mix"}))
			e.sync(t)
			require.ElementsMatch(s, []string{"a", "b", "d"}, cached(t, e.c))

			s.Step("a start that can't read the file, and an edit")
			require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte(`{"rules": [`), 0o600))
			e.restart(t, lists)
			require.NoError(s, edit(e))
			e.sync(t)
			assert.Subset(s, cached(t, e.c), []string{"a", "b", "d"})

			s.Step("the next start reads a file without the old rules")
			e.restart(t, lists)
			e.sync(t)
			assert.Subset(s, cached(t, e.c), []string{"a", "b", "d"})

			s.Step("one that is set applies to them")
			require.NoError(s, e.c.SetLimit(ctx, minLimit))
			e.c.limit = 80
			require.NoError(s, e.c.evict(ctx, source.Ref{}, false))
			assert.LessOrEqual(s, len(cached(t, e.c)), 2)
			var pinned int
			require.NoError(s, e.c.db.QueryRow(`SELECT count(*) FROM covers WHERE rule IN ('album:A1', 'localPlaylist:mix')`).Scan(&pinned))
			assert.Zero(s, pinned, "nothing holds them any more")
		})
	}
}

// Removing a rule, unlike losing it, deletes its copies, also while its
// library is off.
func TestRemovingARuleDeletesItsCopies(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, album("A1"), album("A2"))
	e.sync(t)
	require.ElementsMatch(t, []string{"a", "b", "c"}, cached(t, e.c))
	require.NoError(t, e.m.SetEnabled(ctx, e.lib, false))

	require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1")))

	assert.Equal(t, []string{"c"}, cached(t, e.c))
}

// The lost limit may have been larger than the default, so the one that stands
// in holds every copy, and the status shows the one that applies.
func TestTheLimitAfterACorruptCacheJSONHoldsEveryCopy(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	e.insert(t, "big", 30e9+1, 1)
	require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte(`{"rules": [`), 0o600))

	s.Step("a start that can't read the file")
	e.restartAsStarted(t)
	st, err := e.c.Status(ctx)
	require.NoError(s, err)
	assert.EqualValues(s, 31e9, st.Limit)

	s.Step("it is enforced, and saved with the next edit")
	require.NoError(s, e.c.AddRule(ctx, e.lib, album("A2")))
	e.settle(t)
	e.restartAsStarted(t)
	st, err = e.c.Status(ctx)
	require.NoError(s, err)
	assert.EqualValues(s, 31e9, st.Limit)
}

// restartAsStarted is restart with the limit the start reads.
func (e *env) restartAsStarted(t *testing.T) {
	t.Helper()
	cfg := e.c.cfg
	require.NoError(t, e.c.Close())
	c, err := Open(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	e.m.SetOffline(c)
	c.pause = 0
	e.c = c
}
