package library

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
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
