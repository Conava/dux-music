package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// openLibrary is a fresh library database, copied from one migrated once.
func openLibrary(t *testing.T) *library.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library.db")
	open := func(path string) (*library.Store, error) { return library.Open(context.Background(), path) }
	testenv.Template(t, "library", path, open)
	store, err := open(path)
	require.NoError(t, err)
	return store
}
