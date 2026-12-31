package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	dpaths "github.com/duxlabs-dev/dux-go/paths"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/legacy"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
)

const daemonStartTimeout = 10 * time.Second

var appPaths = dpaths.New(ipc.AppName)

// socketPath finds the running daemon. With start set it launches one in the
// background first when none answers, so keybinds work with no window open.
func socketPath(start bool) (string, error) {
	if s := os.Getenv("DMUSIC_SOCKET"); s != "" {
		return s, nil
	}
	if err := requireRuntimeDir(); err != nil {
		return "", err
	}
	if s, err := ipc.FindRunningSocket(); err == nil {
		return s, nil
	}
	if !start {
		return "", errors.New("dmusic daemon is not running")
	}
	return spawnDaemon()
}

// migrateLegacyDirs moves the directories of the app's old name, dplayer (legacy), to the current
// ones. Only the commands that start a daemon run it, so the rest keep working while it can't.
func migrateLegacyDirs() error {
	return legacy.MigrateDirs("dplayer", ipc.AppName, appPaths.SocketDir()) // legacy name
}

// spawnDaemon is a variable so tests can prove which commands start the daemon.
var spawnDaemon = startDaemon

// requireRuntimeDir refuses to run without XDG_RUNTIME_DIR: dux-go would
// fall back to /tmp, where another user can plant the socket or the UI.
func requireRuntimeDir() error {
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		return errors.New("XDG_RUNTIME_DIR is not set; dmusic keeps its socket there and won't use /tmp")
	}
	return nil
}

// lockFile takes an flock on path (created 0600, never through a symlink);
// closing the file releases it.
func lockFile(path string, how int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// startDaemon holds a lock while it spawns, so two keybind presses at once
// start one daemon.
func startDaemon() (string, error) {
	lock, err := lockFile(filepath.Join(appPaths.SocketDir(), ipc.AppName+".lock"), syscall.LOCK_EX)
	if err != nil {
		return "", err
	}
	defer lock.Close()

	if s, err := ipc.FindRunningSocket(); err == nil {
		return s, nil
	}
	if err := migrateLegacyDirs(); err != nil {
		return "", err
	}

	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	logFile, err := daemonLog()
	if err != nil {
		return "", err
	}
	defer logFile.Close()
	// Where this start's lines begin.
	var from int64
	if st, err := logFile.Stat(); err == nil {
		from = st.Size()
	}
	cmd := exec.Command(self, "daemon")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start daemon: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.Now().Add(daemonStartTimeout)
	for time.Now().Before(deadline) {
		if s, err := ipc.FindRunningSocket(); err == nil {
			return s, nil
		}
		select {
		case err := <-exited:
			reason := startReason(logFile.Name(), from)
			if reason == "" {
				reason = fmt.Sprint(err)
			}
			return "", fmt.Errorf("daemon exited during startup: %s; see %s. With a damaged library.db, `dmusic restore <backup file>` still works", reason, logFile.Name())
		case <-time.After(100 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("daemon did not come up within %s; see %s", daemonStartTimeout, logFile.Name())
}

// startReason is the last error a daemon wrote to its log after from.
func startReason(path string, from int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// The error that ends a start is at the end.
	if st, err := f.Stat(); err == nil {
		from = max(from, st.Size()-64<<10)
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if _, reason, ok := strings.Cut(lines[i], "ERROR dmusic: "); ok {
			return reason
		}
	}
	return ""
}

func daemonLog() (*os.File, error) {
	dir, err := appPaths.StateDir()
	if err != nil {
		return nil, err
	}
	return window.OpenLog(filepath.Join(dir, "daemon.log"))
}

// call sends one request and decodes the result into out (if not nil).
func call(start bool, method string, params map[string]any, out any) error {
	sock, err := socketPath(start)
	if err != nil {
		return err
	}
	client, err := ipc.Dial(sock)
	if err != nil {
		return err
	}
	defer client.Close()
	resp, err := client.Call(ipc.Request{ID: 1, Method: method, Params: params})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if out == nil || resp.Result == nil {
		return nil
	}
	data, err := json.Marshal(*resp.Result)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
