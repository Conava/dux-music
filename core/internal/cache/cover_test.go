package cache

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Coverage is set again on every track played, mostly to what it was.
func TestSettingCoverageWritesOnlyWhatChanged(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	for _, q := range []string{
		"CREATE TABLE writes (id TEXT)",
		"CREATE TRIGGER added AFTER INSERT ON covers BEGIN INSERT INTO writes VALUES (new.id); END",
		"CREATE TRIGGER gone AFTER DELETE ON covers BEGIN INSERT INTO writes VALUES (old.id); END",
	} {
		_, err := e.c.db.Exec(q)
		require.NoError(s, err)
	}
	set := func(static bool, ids ...string) (lost, written []string) {
		lost, err := e.c.setCover(ctx, e.lib, "album:A1", ids, static)
		require.NoError(s, err)
		written, err = column(ctx, e.c.db, "SELECT id FROM writes")
		require.NoError(s, err)
		_, err = e.c.db.Exec("DELETE FROM writes")
		require.NoError(s, err)
		return lost, written
	}
	set(true, "a", "b")

	s.Step("the same tracks write nothing")
	lost, written := set(true, "b", "a", "a")
	assert.Empty(s, lost)
	assert.Empty(s, written)

	s.Step("one track for another writes those two")
	lost, written = set(true, "a", "c")
	assert.Equal(s, []string{"b"}, lost)
	assert.ElementsMatch(s, []string{"b", "c"}, written)

	s.Step("a track the rule holds differently is written again")
	_, written = set(false, "a", "c")
	assert.Contains(s, written, "a")
	var static int
	require.NoError(s, e.c.db.QueryRow("SELECT sum(static) FROM covers").Scan(&static))
	assert.Zero(s, static)
}
