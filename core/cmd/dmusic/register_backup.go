package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/backup"
	"github.com/Conava/dux-music/core/internal/ipc"
)

const (
	backupTopic = "backup"
	// An automatic backup is looked at this often, first a while after the
	// start so it doesn't slow it down.
	autoEvery = time.Hour
	autoFirst = time.Minute
	// restoreTimeout covers the restart, which applies the restore first.
	restoreTimeout = 2 * time.Minute
)

func (d *daemon) backupDirs() backup.Dirs {
	return backup.Dirs{Config: d.ConfigDir, Data: d.DataDir, State: d.StateDir}
}

// backupStatus is what backup.status returns and the backup event carries.
type backupStatus struct {
	CanUndo bool             `json:"canUndo"`
	Result  *backup.Result   `json:"result,omitempty"`
	Auto    backup.AutoState `json:"auto"`
}

func statusOfBackup(d backup.Dirs) backupStatus {
	return backupStatus{CanUndo: backup.CanUndo(d), Result: backup.LastResult(d), Auto: backup.LastAuto(d)}
}

func init() {
	var stop func()
	// staging is held while a restore is staged; two would share the folder.
	var staging sync.Mutex
	addFeature(feature{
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
			stop = runAutoBackups(d)
			return nil
		},
		stop: func() {
			if stop != nil {
				stop()
			}
		},
	})
	restoreCmd.Flags().StringSliceVar(&restoreOnly, "only", nil, "parts to restore: "+strings.Join(backup.Parts, ", "))
	restoreCmd.Flags().BoolVar(&restoreAdd, "add", false, "add to what is there instead of replacing it")
	restoreCmd.Flags().BoolVar(&restoreUndo, "undo", false, "put back what the last restore replaced")
	rootCmd.AddCommand(backupCmd, restoreCmd)
}

// handleBackup answers one request; after runs once the reply is out.
func handleBackup(ctx context.Context, d *daemon, staging *sync.Mutex, req ipc.Request) (res any, after func(), err error) {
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
		return map[string]any{"path": path, "parts": m.Parts}, nil, err
	case "backup.inspect":
		info, err := backup.Inspect(ctx, dirs, path)
		return info, nil, err
	case "backup.restore", "backup.undo":
		staging.Lock()
		defer staging.Unlock()
		if req.Method == "backup.undo" {
			err = backup.StageUndo(ctx, dirs)
		} else {
			var modes map[string]string
			if modes, err = modesParam(req.Params["modes"]); err == nil {
				err = backup.Stage(ctx, dirs, path, modes)
			}
		}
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
			autoBackup(ctx, d)
		}
	}()
	return func() {
		cancel()
		<-done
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
	Short: "Write settings, libraries, playlists, favorites and history into one file, without logins",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		path, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		return call(true, "backup.create", map[string]any{"path": path}, nil)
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
			return err
		}
		modes, err := restoreModes(info, restoreOnly, restoreAdd)
		if err != nil {
			return err
		}
		return restartingCall("backup.restore", map[string]any{"path": path, "modes": modes})
	},
}

// restoreModes picks the named parts, or every part of the file except those
// that would only remove something.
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
		case len(only) > 0 && !named:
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
	if status.Result != nil && status.Result.Error != "" {
		return errors.New(status.Result.Error)
	}
	return nil
}
