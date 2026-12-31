package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/cache"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

func TestTheCopiesOfARestoredAwayLibraryAreCleared(t *testing.T) {
	ctx := context.Background()
	d := &daemon{Deps: ipc.Deps{Bus: ipc.NewBus(), Ctx: ctx, CacheDir: t.TempDir()}, ConfigDir: t.TempDir(), DataDir: t.TempDir(), StateDir: t.TempDir()}
	c, err := cache.Open(ctx, cache.Config{Dir: filepath.Join(d.CacheDir, "tracks"), ConfigDir: d.ConfigDir,
		Libraries: startCache(t, `{}`, nil).Libraries, Publish: d.Bus.Publish, HasSubscriber: d.Bus.HasSubscriber})
	require.NoError(t, err)
	defer c.Close()
	for _, p := range []string{"covers/moved/a", "covers/stays/a"} {
		require.NoError(t, os.MkdirAll(filepath.Join(d.CacheDir, filepath.Dir(p)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(d.CacheDir, p), []byte("x"), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(d.StateDir, "restore-stale.json"), []byte(`["moved","..",".","a/b"]`), 0o600))
	clearRestored(d, c)
	assert.NoDirExists(t, filepath.Join(d.CacheDir, "covers/moved"))
	assert.FileExists(t, filepath.Join(d.CacheDir, "covers/stays/a"))
	assert.Empty(t, backup.StaleLibraries(d.backupDirs()))
}
