package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
)

func TestOnlyADamagedFileIsCalledDamaged(t *testing.T) {
	ctx := context.Background()
	statements := func(t *testing.T, path string, keep bool, queries ...string) {
		db, err := sql.Open("sqlite", "file:"+path)
		require.NoError(t, err)
		db.SetMaxOpenConns(1)
		for _, q := range queries {
			_, err := db.ExecContext(ctx, q)
			require.NoError(t, err)
		}
		if keep {
			t.Cleanup(func() { db.Close() })
		} else {
			require.NoError(t, db.Close())
		}
	}
	for name, c := range map[string]struct {
		make func(t *testing.T, path string)
		says string
	}{
		"junk": {func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte("not a database, long enough to have a header of its own"), 0o600))
		}, "is damaged"},
		"newer": {func(t *testing.T, path string) { statements(t, path, false, "PRAGMA user_version = 99") }, "newer version"},
		"locked": {func(t *testing.T, path string) {
			statements(t, path, true, "PRAGMA locking_mode = EXCLUSIVE", "CREATE TABLE x (y)")
		}, "locked by another program"},
		"no permission": {func(t *testing.T, path string) {
			statements(t, path, false, "CREATE TABLE x (y)")
			folder := filepath.Dir(path)
			require.NoError(t, os.Chmod(folder, 0))
			t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		}, "no permission to read"},
		"a folder": {func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o700)) }, "can't be opened"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "playlists.db")
			c.make(t, path)
			store, err := playlists.Open(ctx, path)
			if err == nil {
				store.Close()
			}
			require.Error(t, err)
			assert.Contains(t, openProblem("playlists", path, err), c.says)
		})
	}
}
