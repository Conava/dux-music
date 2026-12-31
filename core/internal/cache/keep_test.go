package cache

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func keep(e *env, on bool, id string) error {
	return e.c.Keep(context.Background(), []source.Ref{{Library: e.lib, ID: id}}, on)
}

// Tracks kept by hand need no rule and no room, survive syncs, and go when
// let go or when the downloads are cleared.
func TestKeepingTracksByHand(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	refs := func(ids ...string) (out []source.Ref) {
		for _, id := range ids {
			out = append(out, e.ref(id))
		}
		return out
	}
	state := func(ids ...string) KeepState {
		st, err := e.c.KeepState(ctx, refs(ids...))
		require.NoError(s, err)
		return st
	}
	unfinished := func(id string) {
		_, err := e.c.db.ExecContext(ctx, "INSERT INTO covers (library_id, id, rule, static) VALUES (?, ?, ?, 1)", e.lib, id, keptKey)
		require.NoError(s, err)
	}

	s.Step("a library that can't keep, or a track gone from the server, keeps nothing of the request")
	assert.ErrorContains(s, e.c.Keep(ctx, []source.Ref{{Library: "nope", ID: "a"}}, true), "can't keep tracks")
	e.cat.gone = map[string]bool{"b": true}
	require.ErrorIs(s, e.c.Keep(ctx, refs("a", "b"), true), source.ErrNotFound)
	e.drain(s.T)
	assert.Empty(s, cached(s.T, e.c))
	assert.Equal(s, KeepState{}, state("a", "b"))

	s.Step("a full cache still takes them")
	e.cat.gone, e.c.full = nil, true
	require.NoError(s, e.c.Keep(ctx, refs("a"), true))
	e.drain(s.T)
	assert.Equal(s, []string{"a"}, cached(s.T, e.c))

	s.Step("letting one go makes room: what didn't fit is fetched")
	unfinished("b")
	e.c.full = true
	require.NoError(s, keep(e, false, "a"))
	require.Eventually(s, func() bool { e.drain(s.T); return len(cached(s.T, e.c)) == 1 }, testenv.Wait, 20*time.Millisecond)
	assert.Equal(s, []string{"b"}, cached(s.T, e.c))

	s.Step("a kept track without a copy is fetched by the next sync, past one that is gone")
	unfinished("a")
	unfinished("z")
	e.cat.gone = map[string]bool{"z": true}
	e.setRules(s.T, album("A2"))
	e.sync(s.T)
	assert.ElementsMatch(s, []string{"a", "b", "c"}, cached(s.T, e.c))
	assert.Equal(s, KeepState{Kept: 1, Held: 1}, state("a", "c", "d"))

	s.Step("clearing the downloads ends it")
	e.setRules(s.T)
	require.NoError(s, e.c.Clear(ctx, e.lib))
	e.sync(s.T)
	assert.Empty(s, cached(s.T, e.c))
}
