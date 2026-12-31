package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
)

const restoreEnv = "DMUSIC_RESTORE"

// sleepPart starts the part of restoreEnv with the sleep timer: its mode, time
// and entry.
const sleepPart = "sleep:"

// restartTimeout covers the old daemon's shutdown and the new one's socket.
const restartTimeout = 20 * time.Second

var restartCmd = &cobra.Command{
	Use:   "restart",
	Short: "Restart the player, so an update takes over; the window and playback carry on",
	Args:  cobra.NoArgs,
	RunE:  func(*cobra.Command, []string) error { return restartDaemon() },
}

func init() { rootCmd.AddCommand(restartCmd) }

func restartDaemon() error {
	if err := requireRuntimeDir(); err != nil {
		return err
	}
	old, err := ipc.FindRunningSocket()
	if err != nil {
		return showWindow()
	}
	if err := call(false, "daemon.restart", nil, nil); err != nil {
		if !strings.HasPrefix(err.Error(), "unknown method") {
			return err
		}
		// A daemon from before restart existed: quit it and open the window.
		if err := quitDaemon(); err != nil {
			return err
		}
		return showWindow()
	}
	return waitForNewDaemon(old, restartTimeout)
}

// waitForNewDaemon waits until a daemon serves another socket than old.
func waitForNewDaemon(old string, timeout time.Duration) error {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if s, err := ipc.FindRunningSocket(); err == nil && s != old {
			return nil
		}
	}
	return fmt.Errorf("dmusic did not come back within %s; see %s", timeout, filepath.Join(stateDirHint(), "daemon.log"))
}

func stateDirHint() string {
	dir, err := appPaths.StateDir()
	if err != nil {
		return "the state dir"
	}
	return dir
}

// relaunch is what the daemon started after a restart brings back.
type relaunch struct {
	window bool
	mini   bool // the window was the mini player
	play   bool
	pause  bool
	wait   bool // playback waited for the next songs
	sleep  player.Sleep
	// Dev UI tree; the new daemon opens the same window from it.
	shellDir string
}

// Reads the window and playback before stopping, since both go down with the daemon.
func restartRequest(ctx context.Context, pl *player.Player, ui *window.Launcher, next *atomic.Pointer[relaunch], stop func()) func() {
	return func() {
		r := &relaunch{window: ui.Running(), mini: ui.Mini(), shellDir: ui.Dir()}
		if st, err := pl.Status(ctx); err == nil {
			// A cast ends here, and this computer doesn't start to sound in its place.
			r.wait = st.Waiting
			r.play = st.State == player.StatePlaying && !st.Casting && !r.wait
			r.pause = st.State == player.StatePaused || st.State == player.StatePlaying && st.Casting
			r.sleep = st.Sleep
		}
		next.Store(r)
		stop()
	}
}

// Runs after runDaemon released the lock, so the new daemon can take it.
// Keeps this environment, so dev tree and backend overrides carry over.
func (r *relaunch) start() error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	env := os.Environ()
	if r.shellDir != "" {
		env = append(env, "DMUSIC_SHELL_DIR="+r.shellDir)
	}
	if restore := r.restore(); restore != "" {
		env = append(env, restoreEnv+"="+restore)
	}
	cmd := exec.Command(self, "daemon")
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	log.Infof("restarting (pid=%d)", cmd.Process.Pid)
	return cmd.Process.Release()
}

func (r *relaunch) restore() string {
	var parts []string
	if r.window {
		parts = append(parts, "window")
	}
	if r.mini {
		parts = append(parts, "mini")
	}
	if r.play {
		parts = append(parts, "play")
	}
	if r.pause {
		parts = append(parts, "pause")
	}
	if r.wait {
		parts = append(parts, "wait")
	}
	if s := r.sleep; s.Mode != "" && s.Mode != player.SleepOff {
		parts = append(parts, fmt.Sprintf("%s%s:%d:%d", sleepPart, s.Mode, s.At, s.Entry))
	}
	return strings.Join(parts, ",")
}

// Clears restoreEnv so the window and other children don't inherit it.
func takeRestore() relaunch {
	parts := strings.Split(os.Getenv(restoreEnv), ",")
	_ = os.Unsetenv(restoreEnv)
	return relaunch{
		sleep:  sleepFrom(parts),
		window: slices.Contains(parts, "window"),
		mini:   slices.Contains(parts, "mini"),
		play:   slices.Contains(parts, "play"),
		pause:  slices.Contains(parts, "pause"),
		wait:   slices.Contains(parts, "wait"),
	}
}

func sleepFrom(parts []string) player.Sleep {
	for _, part := range parts {
		var s player.Sleep
		values, ok := strings.CutPrefix(part, sleepPart)
		if !ok {
			continue
		}
		mode, values, _ := strings.Cut(values, ":")
		if _, err := fmt.Sscanf(values, "%d:%d", &s.At, &s.Entry); err != nil {
			continue
		}
		switch mode {
		case player.SleepTimer, player.SleepEndOfTrack, player.SleepAfterEntry:
			s.Mode = mode
			return s
		}
	}
	return player.Sleep{Mode: player.SleepOff}
}

func (r relaunch) apply(ctx context.Context, pl *player.Player, ui *window.Launcher) {
	if r.window {
		var env []string
		if r.mini {
			env = []string{"DMUSIC_WINDOW=mini"}
		}
		if _, err := ui.Start("", env...); err != nil {
			log.Warnf("reopen the window after the restart: %v", err)
		}
	}
	switch {
	case r.sleep.Mode == player.SleepTimer && !time.Unix(r.sleep.At, 0).After(time.Now()):
		// It ran out in between.
		r.play, r.pause, r.wait = false, r.play || r.pause, false
	case r.sleep.Mode != player.SleepOff && r.sleep.Mode != "":
		// Before anything plays, so that it holds for what is still loading.
		if err := pl.RestoreSleep(ctx, r.sleep); err != nil {
			log.Warnf("set the sleep timer after the restart: %v", err)
		}
	}
	if r.play {
		if err := pl.Resume(ctx); err != nil {
			log.Warnf("resume after the restart: %v", err)
		}
	}
	if r.wait {
		if err := pl.GoOn(ctx); err != nil {
			log.Warnf("wait for the next songs after the restart: %v", err)
		}
	}
	if r.pause {
		if err := pl.Cue(ctx); err != nil {
			log.Warnf("load the paused track after the restart: %v", err)
		}
	}
}

// Waits for the socket to go, so a window started next can't attach to
// the old daemon.
func quitDaemon() error {
	if err := call(false, "daemon.quit", nil, nil); err != nil {
		return err
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, err := ipc.FindRunningSocket(); err != nil {
			return nil
		}
	}
	return errors.New("the daemon is still shutting down")
}
