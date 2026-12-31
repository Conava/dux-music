package saverules

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
)

func TestSkipCodesNoLongerUsedAreRewritten(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "saved.db")
	old, err := library.OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO skipped (library, track, code) VALUES
		('l', 'a', 'ageNotConfirmed'), ('l', 'b', 'needsJsRuntime'), ('l', 'c', 'trackUnavailable')`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	db, err := library.OpenDB(ctx, path, migrations)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	rows, err := db.QueryContext(ctx, "SELECT code FROM skipped ORDER BY 1")
	require.NoError(t, err)
	defer rows.Close()
	var codes []string
	for rows.Next() {
		var code string
		require.NoError(t, rows.Scan(&code))
		codes = append(codes, code)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"ageRestricted", "trackUnavailable"}, codes)
}
