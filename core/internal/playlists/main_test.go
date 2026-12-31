package playlists

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// testStore is an empty playlist store, migrated once per run and copied.
func testStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "playlists.db")
	testenv.Template(t, "playlists", path, func(path string) (*Store, error) { return Open(ctx, path) })
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
