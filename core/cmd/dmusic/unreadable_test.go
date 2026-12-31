package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// The daemon runs once per process, so each start is a child running this
// test again.
func TestTheDaemonStartsWithoutUnreadablePlaylists(t *testing.T) {
	const start, homeVar = "DMUSIC_TEST_START", "DMUSIC_TEST_HOME"
	if phase := os.Getenv(start); phase != "" {
		startOnUnreadablePlaylists(t, phase, os.Getenv(homeVar))
		return
	}
	junk := strings.Repeat("not a database ", 100)
	for name, c := range map[string]struct {
		damage func(t *testing.T, path string)
		says   string
	}{
		"damaged": {func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte(junk), 0o600))
		}, "damaged"},
		// A link into a drive that isn't mounted.
		"out of reach": {func(t *testing.T, path string) {
			require.NoError(t, os.Symlink("/nonexistent/drive/playlists.db", path))
		}, "can't be reached"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			data := filepath.Join(home, "dmusic")
			require.NoError(t, os.MkdirAll(data, 0o700))
			path := filepath.Join(data, "playlists.db")
			c.damage(t, path)
			theirs := backup.Dirs{Config: t.TempDir(), Data: t.TempDir(), State: t.TempDir()}
			store, err := playlists.Open(context.Background(), filepath.Join(theirs.Data, "playlists.db"))
			require.NoError(t, err)
			_, err = store.Create(context.Background(), "Theirs", nil)
			require.NoError(t, err)
			require.NoError(t, store.Close())
			_, err = backup.Create(context.Background(), theirs, filepath.Join(home, "x.dmbackup"), "1.0")
			require.NoError(t, err)

			run := func(phase string) {
				ctx, cancel := context.WithTimeout(t.Context(), 3*testenv.Wait)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTheDaemonStartsWithoutUnreadablePlaylists$", "-test.count=1")
				cmd.Env = append(os.Environ(), start+"="+phase, homeVar+"="+home)
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", out)
			}
			run(c.says)
			if name != "damaged" {
				st, err := os.Lstat(path)
				require.NoError(t, err)
				assert.NotZero(t, st.Mode()&os.ModeSymlink, "the link is left alone")
				return
			}
			kept, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, junk, string(kept), "nothing writes over it")
			run("restored")
			kept, err = os.ReadFile(path + ".unreadable")
			require.NoError(t, err)
			assert.Equal(t, junk, string(kept))
		})
	}
}

// startOnUnreadablePlaylists runs the daemon once: it either says why there
// are no playlists and takes a restore, or has the restored ones.
func startOnUnreadablePlaylists(t *testing.T, phase, home string) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	done := make(chan error, 1)
	go func() {
		_, err := runDaemon()
		done <- err
	}()
	var socket string
	require.Eventually(t, func() bool {
		select {
		case err := <-done:
			require.FailNow(t, "the daemon didn't start", "%v", err)
		default:
		}
		var err error
		socket, err = ipc.FindRunningSocket()
		return err == nil
	}, testenv.Wait, 20*time.Millisecond)
	ask := func(method string, params map[string]any) *duxipc.Response[any] {
		c, err := ipc.Dial(socket)
		require.NoError(t, err)
		defer c.Close()
		res, err := c.Call(ipc.Request{ID: 1, Method: method, Params: params})
		require.NoError(t, err)
		return res
	}
	list := ask("localPlaylists.list", nil)
	if phase == "restored" {
		require.Empty(t, list.Error)
		got, err := json.Marshal(list.Result)
		require.NoError(t, err)
		assert.Contains(t, string(got), "Theirs")
		ask("daemon.restart", nil)
	} else {
		assert.Contains(t, list.Error, phase)
		if phase != "damaged" {
			ask("daemon.restart", nil)
		} else {
			res := ask("backup.restore", map[string]any{"path": filepath.Join(home, "x.dmbackup"), "modes": map[string]any{"playlists": "replace"}})
			require.Empty(t, res.Error)
		}
	}
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(testenv.Wait):
		require.FailNow(t, "the daemon never stopped")
	}
}
