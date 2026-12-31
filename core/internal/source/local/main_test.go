package local

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// newStore is an empty library store, migrated once per run and copied.
func newStore(t *testing.T) *library.Store {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", path, func(path string) (*library.Store, error) { return library.Open(ctx, path) })
	store, err := library.Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	return store
}
