package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

const (
	backupTopic = "backup"
	// An automatic backup is looked at this often, first a while after the
	// start so it doesn't slow it down.
	autoEvery = time.Hour
	autoFirst = time.Minute
	// restoreTimeout covers the restart, which applies the restore first.
	restoreTimeout = 2 * time.Minute
	// stopWait is how long a quitting daemon waits for an automatic backup,
	// which a hanging network folder can hold forever.
	stopWait = 5 * time.Second
)

func (d *daemon) backupDirs() backup.Dirs {
	return backup.Dirs{Config: d.ConfigDir, Data: d.DataDir, State: d.StateDir}
}

// backupStatus is what backup.status returns and the backup event carries.
type backupStatus struct {
	CanUndo bool `json:"canUndo"`
	// UndoFrom is when the data Undo brings back was copied.
	UndoFrom int64 `json:"undoFrom,omitempty"`
	// DropsFrom is the date of the undo copy the next restore deletes.
	DropsFrom int64            `json:"dropsFrom,omitempty"`
	Result    *backup.Result   `json:"result,omitempty"`
	Auto      backup.AutoState `json:"auto"`
}

func statusOfBackup(d backup.Dirs) backupStatus {
	return backupStatus{CanUndo: backup.CanUndo(d), UndoFrom: backup.UndoFrom(d), DropsFrom: backup.DropsFrom(d), Result: backup.LastResult(d), Auto: backup.LastAuto(d)}
}

func init() {
	addFeatureFunc(func() feature {
		var stop, stopDropping func()
		var staging stager
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				r.Topics(backupTopic)
				handle := func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
					res, after, err := handleBackup(ctx, d, &staging, req)
					if err != nil {
						w.RespondError(req.ID, err.Error())
						return
					}
					w.Respond(req.ID, res)
					if after != nil {
						after()
					}
				}
				r.Group("backup", handle,
					ipc.MethodSpec{Name: "backup.create", Desc: "Write one backup of everything, without logins", Params: []ipc.ParamSpec{ipc.Req("path", "absolute")}},
					ipc.MethodSpec{Name: "backup.inspect", Desc: "Check a backup and count what it and this device hold", Params: []ipc.ParamSpec{ipc.Req("path", "absolute")}, Read: true},
					ipc.MethodSpec{Name: "backup.restore", Desc: "Restore parts of a backup; the player restarts to do it", Params: []ipc.ParamSpec{ipc.Req("path", "absolute"), ipc.Req("modes", `{"part": "replace"|"add"} (JSON from the CLI)`)}},
					ipc.MethodSpec{Name: "backup.undo", Desc: "Put back what the last restore replaced; the player restarts"},
					ipc.MethodSpec{Name: "backup.status", Desc: "The last restore, whether it can be undone and the automatic backups", Read: true},
					ipc.MethodSpec{Name: "backup.seen", Desc: "Mark the last restore as reported"},
				)
			},
			start: func(d *daemon) error {
				staging.Lock()
				staging.restarting = false
				staging.Unlock()
				// Kept, not On: the copies go even when the app quits right after.
				stopDropping = d.Bus.Keep(func(_ string, data any) { dropUndoWithHistory(d, &staging, data) }, history.Topic)
				stop = runAutoBackups(d)
				return nil
			},
			stop: func() {
				if stopDropping != nil {
					stopDropping()
				}
				if stop != nil {
					stop()
				}
			},
		}
	})
	restoreCmd.Flags().StringSliceVar(&restoreOnly, "only", nil, "parts to restore: "+strings.Join(backup.Parts, ", "))
	restoreCmd.Flags().BoolVar(&restoreAdd, "add", false, "add to what is there instead of replacing it")
	restoreCmd.Flags().BoolVar(&restoreUndo, "undo", false, "put back what the last restore replaced")
	rootCmd.AddCommand(backupCmd, restoreCmd)
}

// stager is held while a restore is staged; two would share the folder.
type stager struct {
	sync.Mutex
	// restarting says one is staged and the restart asked for.
	restarting bool
}

// dropUndoWithHistory deletes the copies for Undo, which hold the history,
// once the history is deleted.
func dropUndoWithHistory(d *daemon, staging *stager, data any) {
	if ev, _ := data.(map[string]any); ev["type"] != "cleared" {
		return
	}
	staging.Lock()
	defer staging.Unlock()
	if err := backup.DropUndo(d.backupDirs()); err != nil {
		log.Warnf("delete the copies for undo: %v", err)
	}
	d.Bus.Publish(backupTopic, statusOfBackup(d.backupDirs()))
}

// handleBackup answers one request; after runs once the reply is out.
func handleBackup(ctx context.Context, d *daemon, staging *stager, req ipc.Request) (res any, after func(), err error) {
	dirs := d.backupDirs()
	path := ipc.Str(req.Params, "path")
	switch req.Method {
	case "backup.create", "backup.inspect", "backup.restore":
		if !filepath.IsAbs(path) {
			return nil, nil, errors.New("path must be absolute")
		}
	}
	switch req.Method {
	case "backup.create":
		m, err := backup.Create(ctx, dirs, path, d.Version)
		return map[string]any{"path": path, "parts": m.Parts, "leftOut": m.LeftOut}, nil, err
	case "backup.inspect":
		info, err := backup.Inspect(ctx, dirs, path)
		return info, nil, err
	case "backup.restore", "backup.undo":
		staging.Lock()
		defer staging.Unlock()
		// Staging again would drop the one the next start is about to apply.
		if staging.restarting {
			return nil, nil, errors.New("the player is already restarting for a restore")
		}
		if req.Method == "backup.undo" {
			err = backup.StageUndo(ctx, dirs)
		} else {
			var modes map[string]string
			if modes, err = modesParam(req.Params["modes"]); err == nil {
				err = backup.Stage(ctx, dirs, path, modes)
			}
		}
		staging.restarting = err == nil
		return map[string]bool{"ok": true}, d.Restart, err
	case "backup.seen":
		return map[string]bool{"ok": true}, nil, backup.MarkSeen(dirs)
	}
	return statusOfBackup(dirs), nil, nil
}

// modesParam takes an object, or its JSON text from the CLI.
func modesParam(v any) (map[string]string, error) {
	data, ok := v.(string)
	if !ok {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		data = string(b)
	}
	var modes map[string]string
	if err := json.Unmarshal([]byte(data), &modes); err != nil {
		return nil, errors.New(`modes must be an object like {"playlists": "replace"}`)
	}
	return modes, nil
}

// runAutoBackups writes the automatic backups until the returned stop.
func runAutoBackups(d *daemon) func() {
	ctx, cancel := context.WithCancel(d.Ctx)
	changed := make(chan struct{}, 1)
	d.Bus.On(ctx, func(string, any) { poke(changed) }, ipc.TopicSettings)
	stop := backUpOn(ctx, changed, func(ctx context.Context) { autoBackup(ctx, d) })
	return func() {
		cancel()
		stop()
	}
}

// backUpOn runs run, one at a time, on every change and every autoEvery. The
// returned stop gives up on one that hangs.
func backUpOn(ctx context.Context, changed <-chan struct{}, run func(context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(autoFirst)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
			case <-timer.C:
				timer.Reset(autoEvery)
			}
			run(ctx)
		}
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(stopWait):
			log.Warnf("automatic backup: the folder doesn't answer")
		}
	}
}

func autoBackup(ctx context.Context, d *daemon) {
	s := d.Settings.Get()
	wrote, err := backup.Auto(ctx, d.backupDirs(), s.BackupFolder, s.BackupInterval, d.Version, time.Now())
	if err != nil {
		log.Warnf("automatic backup: %v", err)
	}
	if wrote || err != nil {
		d.Bus.Publish(backupTopic, statusOfBackup(d.backupDirs()))
	}
}

var (
	restoreOnly             []string
	restoreAdd, restoreUndo bool
)

var backupCmd = &cobra.Command{
	Use:   "backup <file>",
	Short: "Write settings, sources, playlists, favorites and history into one file, without logins",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		path, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		var made struct{ LeftOut []string }
		if err := call(true, "backup.create", map[string]any{"path": path}, &made); err != nil {
			return err
		}
		if len(made.LeftOut) > 0 {
			fmt.Fprintln(os.Stderr, "Couldn't read and left out:", strings.Join(made.LeftOut, ", "))
		}
		return nil
	},
}

var restoreCmd = &cobra.Command{
	Use:   "restore <file> | --undo",
	Short: "Restore a backup; the player restarts to do it",
	Args: func(cmd *cobra.Command, args []string) error {
		if restoreUndo {
			return cobra.NoArgs(cmd, args)
		}
		return cobra.ExactArgs(1)(cmd, args)
	},
	RunE: func(_ *cobra.Command, args []string) error {
		if restoreUndo {
			return restartingCall("backup.undo", nil)
		}
		path, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		var info backup.Info
		if err := call(true, "backup.inspect", map[string]any{"path": path}, &info); err != nil {
			return stageWithoutDaemon(path, err)
		}
		modes, err := restoreModes(info, restoreOnly, restoreAdd)
		if err != nil {
			return err
		}
		return restartingCall("backup.restore", map[string]any{"path": path, "modes": modes})
	},
}

// stageWithoutDaemon stages the restore itself when the daemon can't be asked
// and none runs, as with a damaged library.db; the next start applies it. cause
// stands when a daemon does run.
func stageWithoutDaemon(path string, cause error) error {
	if requireRuntimeDir() != nil {
		return cause
	}
	lock, err := lockDaemon(filepath.Join(appPaths.SocketDir(), ipc.AppName+".daemon.lock"))
	if err != nil {
		return cause
	}
	defer lock.Close()
	fmt.Fprintf(os.Stderr, "The player didn't start: %v\n", cause)
	config, errConfig := appPaths.ConfigDir()
	data, errData := appPaths.DataDir()
	state, errState := appPaths.StateDir()
	if err := errors.Join(errConfig, errData, errState); err != nil {
		return err
	}
	ctx := context.Background()
	dirs := backup.Dirs{Config: config, Data: data, State: state}
	info, err := backup.Inspect(ctx, dirs, path)
	if err != nil {
		return err
	}
	modes, err := restoreModes(info, restoreOnly, restoreAdd)
	if err != nil {
		return err
	}
	// The next start would refuse to replace part of a damaged library.db.
	both := func(m map[string]string) bool {
		return m["libraries"] == backup.Replace && m["favorites"] == backup.Replace
	}
	if backup.LibraryDamage(ctx, dirs) != nil && !both(modes) {
		if full, err := restoreModes(info, nil, false); err != nil || !both(full) {
			return errors.New("library.db is damaged; restore a full backup")
		}
		return fmt.Errorf("library.db is damaged; this restores it: dmusic restore \"%s\"", path)
	}
	if err := backup.Stage(ctx, dirs, path, modes); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "The restore is applied at the next start.")
	return nil
}

// restoreModes picks the named parts, or every part of the file except those
// that would only remove something and the unsent scrobbles, which may have
// been sent since.
func restoreModes(info backup.Info, only []string, add bool) (map[string]string, error) {
	for _, id := range only {
		if !slices.ContainsFunc(info.Parts, func(p backup.Part) bool { return p.ID == id }) {
			return nil, fmt.Errorf("the backup holds no %q", id)
		}
	}
	modes := map[string]string{}
	for _, p := range info.Parts {
		named := slices.Contains(only, p.ID)
		switch {
		case len(only) > 0 && !named, p.ID == "scrobbles" && !named:
		case add && !p.Addable:
			if named {
				return nil, fmt.Errorf("%s can only be replaced", p.ID)
			}
		case add:
			if named || p.Count > 0 {
				modes[p.ID] = backup.Add
			}
		case named || p.Count > 0 || p.Current == 0:
			modes[p.ID] = backup.Replace
		}
	}
	if len(modes) == 0 {
		return nil, errors.New("there is nothing to restore")
	}
	return modes, nil
}

// restartingCall stages a restore, waits for the daemon that applies it and
// reports how it went.
func restartingCall(method string, params map[string]any) error {
	old, err := socketPath(true)
	if err != nil {
		return err
	}
	asked := time.Now().Unix()
	if err := call(true, method, params, nil); err != nil {
		return err
	}
	if err := waitForNewDaemon(old, restoreTimeout); err != nil {
		return err
	}
	var status backupStatus
	if err := call(true, "backup.status", nil, &status); err != nil {
		return err
	}
	return restoreOutcome(status.Result, asked)
}

// restoreOutcome is what became of the restore asked for at asked.
func restoreOutcome(r *backup.Result, asked int64) error {
	switch {
	case r == nil || r.At < asked:
		return errors.New("the restore didn't run")
	case r.Error != "":
		return errors.New(r.Error)
	}
	if len(r.Aside) > 0 {
		fmt.Fprintln(os.Stderr, "Damaged files kept as:", strings.Join(r.Aside, ", "))
	}
	if r.Kept != "" {
		fmt.Fprintln(os.Stderr, "What the undo replaced is in", r.Kept)
	}
	return nil
}
