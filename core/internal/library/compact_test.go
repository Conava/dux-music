package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

func fill(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	_, err := db.Exec("CREATE TABLE IF NOT EXISTS junk (id INTEGER PRIMARY KEY, v TEXT)")
	require.NoError(t, err)
	for i := 0; i < n; i++ {
		_, err = db.Exec("INSERT INTO junk (v) VALUES (hex(randomblob(2000)))")
		require.NoError(t, err)
	}
}

func pragma(t *testing.T, db *sql.DB, name string) int {
	t.Helper()
	var v int
	require.NoError(t, db.QueryRow("PRAGMA "+name).Scan(&v))
	return v
}

func TestOpenSwitchesAnOldDatabaseToIncrementalVacuum(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	// An old build's database: no auto_vacuum, deleted pages still in the file.
	old, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	_, err = old.Exec("CREATE TABLE keep (a); INSERT INTO keep VALUES ('x'); PRAGMA user_version = 1")
	require.NoError(t, err)
	fill(t, old, 300)
	_, err = old.Exec("DELETE FROM junk")
	require.NoError(t, err)
	require.Equal(t, 0, pragma(t, old, "auto_vacuum"))
	require.NoError(t, old.Close())
	before, _ := os.Stat(path)

	db, err := OpenDB(ctx, path, []string{"CREATE TABLE keep (a)"})
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Compact(ctx))

	var mode int
	require.NoError(t, db.QueryRow(autoVacuumQuery).Scan(&mode))
	require.Equal(t, 2, mode)
	after, _ := os.Stat(path)
	require.Less(t, after.Size(), before.Size()/10)
	var a string
	require.NoError(t, db.QueryRow("SELECT a FROM keep").Scan(&a))
	require.Equal(t, "x", a)
}

func TestCompactReturnsDeletedSpaceToDisk(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := OpenDB(ctx, path, []string{"CREATE TABLE t (a)"})
	require.NoError(s, err)
	defer db.Close()
	require.Equal(s, 1, pragma(s.T, db.DB, "synchronous"))
	// OpenDB's own compaction would otherwise shrink the file before it is measured.
	db.bg.Wait()
	var mode int
	require.NoError(s, db.QueryRow(autoVacuumQuery).Scan(&mode))
	require.Equal(s, 2, mode)
	emptyWAL := func() {
		wal, err := os.Stat(path + "-wal")
		require.NoError(s, err)
		require.Zero(s, wal.Size())
	}

	s.Step("deleted pages leave the file and the WAL")
	fill(s.T, db.DB, 500)
	_, err = db.Exec("DELETE FROM junk")
	require.NoError(s, err)
	require.Greater(s, pragma(s.T, db.DB, "freelist_count"), 100)
	before, _ := os.Stat(path)
	require.NoError(s, db.Compact(ctx))
	after, _ := os.Stat(path)
	require.Equal(s, 0, pragma(s.T, db.DB, "freelist_count"))
	require.Less(s, after.Size(), before.Size()/10)
	emptyWAL()

	s.Step("calls at once all empty the WAL")
	for range 5 {
		fill(s.T, db.DB, 50)
		_, err = db.Exec("DELETE FROM junk")
		require.NoError(s, err)
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Go(func() { errs[i] = db.Compact(ctx) })
		}
		wg.Wait()
		for _, err := range errs {
			require.NoError(s, err)
		}
		emptyWAL()
	}
}
