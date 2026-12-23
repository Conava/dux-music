package history

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// openStore is a new, empty history, closed after the test.
func openStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	testenv.Template(t, "history", path, func(path string) (*library.DB, error) { return library.OpenDB(ctx, path, migrations) })
	s, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}
