package cache

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	m := map[string]any{}
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

func TestMigrateConfig(t *testing.T) {
	tests := []struct {
		name string
		old  map[string]any
		want []Rule
		keep bool
	}{
		{name: "played", old: map[string]any{"mode": "played"}, want: []Rule{played(Limit{Bytes: 5 << 30})}},
		{name: "favorites with playlists", old: map[string]any{"mode": "favorites", "playlists": []any{"P", "Q"}},
			want: []Rule{{Kind: KindFavorites}, playlist("P"), playlist("Q")}},
		{name: "everything", old: map[string]any{"mode": "all", "playlists": []any{}}, want: []Rule{{Kind: KindEverything}}},
		{name: "chosen playlists only", old: map[string]any{"mode": "playlists", "playlists": []any{"P"}}, want: []Rule{playlist("P")}},
		{name: "off", old: map[string]any{"mode": "off"}, want: []Rule{}},
		{name: "already rules", old: map[string]any{"rules": []any{}, "mode": "all"}, keep: true},
		{name: "nothing set", old: nil, keep: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := migrateConfig(tt.old, 5<<30)
			require.Equal(t, !tt.keep, ok)
			if tt.keep {
				return
			}
			assert.NotContains(t, got, "mode")
			assert.NotContains(t, got, "playlists")
			assert.Equal(t, tt.want, got["rules"])
		})
	}
}

// oldCopy writes a copy of 3 bytes into dir and its row into db.
func oldCopy(t *testing.T, db *library.DB, dir, lib, id string) string {
	t.Helper()
	f := filepath.Join(dir, "x", id)
	require.NoError(t, os.MkdirAll(filepath.Dir(f), 0o700))
	require.NoError(t, os.WriteFile(f, []byte("old"), 0o600))
	_, err := db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, ?, ?, 3, 1, 50, '{}')`, lib, id, f)
	require.NoError(t, err)
	return f
}

// Moving a cache from before rules deletes none of its copies, also those no
// rule covers.
func TestMigrationKeepsCopies(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "tracks")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	var files []string
	old := func(e *env) {
		db, err := library.OpenDB(ctx, filepath.Join(dir, "index.db"), migrations[:1])
		require.NoError(t, err)
		defer db.Close()
		files = []string{oldCopy(t, db, dir, e.lib, "b"), oldCopy(t, db, dir, e.lib, "z")}
	}
	e := setup(t, dir, map[string]any{configKey: map[string]any{"mode": "favorites", "playlists": []any{"P"}, "extra": true}}, old)
	lib, err := e.m.Library(ctx, e.lib)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"extra": true}, lib.Config[configKey], "unknown keys survive")
	assert.Len(t, e.c.ruleList, 2)

	var playedAt int64
	require.NoError(t, e.c.db.QueryRow("SELECT played FROM entries WHERE id = 'z'").Scan(&playedAt))
	assert.Equal(t, int64(50), playedAt, "an old copy counts as played when last used")

	e.sync(t)
	assert.ElementsMatch(t, []string{"b", "d", "e", "z"}, cached(t, e.c))
	for _, f := range files {
		assert.FileExists(t, f)
	}
}

// The rules move from the library configs to cache.json with their scope.
// The configs keep what this version doesn't know, as do the moved entries,
// and a copy covered before stays covered.
func TestRulesMoveFromTheLibraryConfigsToCacheJSON(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "tracks")
	var second, file string
	prep := func(e *env) {
		second = e.addServer(t, "Old")
		require.NoError(t, e.m.SetConfig(ctx, second, configKey, map[string]any{"mode": "favorites", "other": "x"}))
		// An earlier move stopped after writing cache.json: album A1 is in both.
		saved := `{"future": 1, "limitBytes": 200000000, "rules": [{"kind": "future"},
			{"kind": "album", "id": "A1", "library": "` + e.lib + `"},
			{"kind": "favorites", "library": "` + e.lib + `", "color": "red"}]}`
		require.NoError(t, os.WriteFile(limitPath(e.cfgDir), []byte(saved), 0o600))
		require.NoError(t, os.MkdirAll(dir, 0o700))
		db, err := library.OpenDB(ctx, filepath.Join(dir, "index.db"), migrations)
		require.NoError(t, err)
		defer db.Close()
		file = oldCopy(t, db, dir, e.lib, "a")
		_, err = db.Exec(`INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'a', 'album:A1', 1)`, e.lib)
		require.NoError(t, err)
	}
	old := map[string]any{"rules": []any{album("A1"), map[string]any{"kind": "later", "x": 1}}, "extra": true}

	s.Step("each rule is there once, with what this version can't read")
	e := setup(t, dir, map[string]any{configKey: old}, prep)
	require.NoError(s, e.c.AddRule(ctx, e.lib, album("A2")))
	e.settle(s.T)
	saved := readJSON(s.T, limitPath(e.cfgDir))
	assert.Equal(s, float64(1), saved["future"])
	assert.ElementsMatch(s, []any{
		map[string]any{"kind": "future"},
		map[string]any{"kind": "later", "x": float64(1), "library": e.lib},
		map[string]any{"kind": "album", "id": "A1", "library": e.lib},
		map[string]any{"kind": "album", "id": "A2", "library": e.lib},
		map[string]any{"kind": "favorites", "library": e.lib, "color": "red"},
		map[string]any{"kind": "favorites", "library": second},
	}, saved["rules"])
	for id, want := range map[string]any{e.lib: map[string]any{"extra": true}, second: map[string]any{"other": "x"}} {
		lib, err := e.m.Library(ctx, id)
		require.NoError(s, err)
		assert.Equal(s, want, lib.Config[configKey])
	}

	s.Step("the covered copy stays under its key and isn't fetched again")
	e.sync(s.T)
	assert.Contains(s, copies(s.T, e.c), e.lib+"/a")
	assert.FileExists(s, file)
	assert.Zero(s, e.hits("a"))
	keys, err := column(ctx, e.c.db, "SELECT rule FROM covers WHERE library_id = ? AND id = 'a'", e.lib)
	require.NoError(s, err)
	assert.Equal(s, []string{"album:A1"}, keys)

	s.Step("a second open changes nothing")
	before, err := os.ReadFile(limitPath(e.cfgDir))
	require.NoError(s, err)
	again, err := Open(ctx, Config{Dir: dir, ConfigDir: e.cfgDir, Libraries: e.m})
	require.NoError(s, err)
	defer again.Close()
	after, err := os.ReadFile(limitPath(e.cfgDir))
	require.NoError(s, err)
	assert.Equal(s, string(before), string(after))
	assert.ElementsMatch(s, e.c.ruleList, again.ruleList)
}

// An older index keeps what it noted about tracks through each upgrade.
func TestOlderIndexesAreUpgraded(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	open := func(n int) *library.DB {
		db, err := library.OpenDB(ctx, path, migrations[:n])
		require.NoError(s, err)
		return db
	}
	exec := func(db *library.DB, q string) {
		_, err := db.ExecContext(ctx, q)
		require.NoError(s, err)
		require.NoError(s, db.Close())
	}
	// The version that added skipped tracks, and the one that dropped two codes.
	skipped, codes := len(migrations)-3, len(migrations)-1

	s.Step("a track given up before reasons were noted")
	exec(open(skipped), "INSERT INTO given_up (library_id, id) VALUES ('l', 'old')")

	s.Step("codes no longer used")
	exec(open(codes), `INSERT INTO skipped (library_id, id, code) VALUES
		('l', 'a', 'ageNotConfirmed'), ('l', 'b', 'needsJsRuntime'), ('l', 'c', 'trackUnavailable')`)

	s.Step("the newest version")
	db := open(len(migrations))
	t.Cleanup(func() { db.Close() })
	got, err := column(ctx, db, "SELECT id || ':' || code FROM skipped WHERE library_id = 'l'")
	require.NoError(s, err)
	assert.ElementsMatch(s, []string{"old:" + codeFailed, "a:ageRestricted", "c:trackUnavailable"}, got)
	var since int64
	require.NoError(s, db.QueryRow("SELECT since FROM given_up WHERE id = 'old'").Scan(&since))
	assert.NotZero(s, since, "it is tried again in a month, not at once")
}
