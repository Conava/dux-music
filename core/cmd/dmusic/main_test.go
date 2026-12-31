package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) {
	// The window a journey opens is this binary, run as the UI is: it waits
	// for the daemon to stop it.
	if len(os.Args) > 1 && os.Args[1] == "qs" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	testenv.Main(m, installWeb, func() { player.PlayToNothing(1) }, func() { uiCommand = fakeUI })
}

// openLibrary is a fresh library database, copied from one migrated once.
func openLibrary(t testing.TB) *library.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library.db")
	open := func(path string) (*library.Store, error) { return library.Open(context.Background(), path) }
	testenv.Template(t, "library", path, open)
	store, err := open(path)
	require.NoError(t, err)
	return store
}
