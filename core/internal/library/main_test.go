package library

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// dbPath is a new library database, migrated once per run and copied.
func dbPath(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", path, func(path string) (*Store, error) { return Open(context.Background(), path) })
	return path
}
