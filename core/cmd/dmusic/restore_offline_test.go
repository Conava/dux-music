package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// stderr is what run writes there.
func stderr(t *testing.T, run func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	require.NoError(t, err)
	defer f.Close()
	was := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = was }()
	run()
	data, err := os.ReadFile(f.Name())
	require.NoError(t, err)
	return string(data)
}

func TestTheReasonOfAFailedStartIsItsLastError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.log")
	before := "2026/01/01 10:00:00  ERROR dmusic: an earlier start\n"
	require.NoError(t, os.WriteFile(path, []byte(before+
		"2026/01/02 10:00:00   INFO dmusic: starting\n"+
		"2026/01/02 10:00:00  ERROR dmusic: library.db: read schema version: file is not a database (26)\n"), 0o600))
	assert.Equal(t, "library.db: read schema version: file is not a database (26)", startReason(path, int64(len(before))))
	assert.Empty(t, startReason(path, 1<<20))
}

func TestRestoreStagesItselfWhileThePlayerCannotStart(t *testing.T) {
	ctx := context.Background()
	theirs := backup.Dirs{Config: t.TempDir(), Data: t.TempDir(), State: t.TempDir()}
	store, err := library.Open(ctx, filepath.Join(theirs.Data, "library.db"))
	require.NoError(t, err)
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "l1", Kind: "local", Name: "Theirs", Config: map[string]any{"path": "/m"}}))
	require.NoError(t, store.Close())
	file := filepath.Join(t.TempDir(), "x.dmbackup")
	_, err = backup.Create(ctx, theirs, file, "1.0")
	require.NoError(t, err)

	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	t.Setenv("DMUSIC_SOCKET", "")
	mine := backup.Dirs{Config: filepath.Join(home, "dmusic"), Data: filepath.Join(home, "dmusic"), State: filepath.Join(home, "dmusic")}
	require.NoError(t, os.MkdirAll(mine.Data, 0o700))
	path := filepath.Join(mine.Data, "library.db")
	junk := strings.Repeat("not a database ", 100)
	require.NoError(t, os.WriteFile(path, []byte(junk), 0o600))

	died := errors.New("daemon exited during startup")
	old := spawnDaemon
	spawnDaemon = func() (string, error) { return "", died }
	t.Cleanup(func() { spawnDaemon = old })

	// A daemon that holds the lock is left to do its own restores.
	lock, err := lockFile(filepath.Join(appPaths.SocketDir(), ipc.AppName+".daemon.lock"), syscall.LOCK_EX)
	require.NoError(t, err)
	assert.ErrorIs(t, restoreCmd.RunE(restoreCmd, []string{file}), died)
	require.NoError(t, lock.Close())

	// What the next start would refuse is refused now.
	t.Cleanup(func() { restoreAdd, restoreOnly = false, nil })
	for _, c := range []struct {
		add  bool
		only []string
	}{{true, nil}, {false, []string{"settings"}}} {
		restoreAdd, restoreOnly = c.add, c.only
		err := restoreCmd.RunE(restoreCmd, []string{file})
		assert.ErrorContains(t, err, "library.db is damaged")
		assert.ErrorContains(t, err, "dmusic restore \""+file+"\"")
		res, err := backup.ApplyPending(ctx, mine, nil, "1.0")
		require.NoError(t, err)
		assert.Nil(t, res, "nothing is staged")
	}
	restoreAdd, restoreOnly = false, nil

	said := stderr(t, func() { require.NoError(t, restoreCmd.RunE(restoreCmd, []string{file})) })
	assert.Contains(t, said, died.Error(), "why it didn't start")
	kept, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, junk, string(kept), "only the next start touches it")

	res, err := backup.ApplyPending(ctx, mine, nil, "1.0")
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Empty(t, res.Error)
	store, err = library.Open(ctx, path)
	require.NoError(t, err)
	defer store.Close()
	libs, err := store.Libraries(ctx)
	require.NoError(t, err)
	require.Len(t, libs, 1)
	assert.Equal(t, "Theirs", libs[0].Name)
}
