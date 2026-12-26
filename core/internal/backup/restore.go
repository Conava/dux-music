package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

// Restoring takes two steps, since nothing is swapped under a running daemon.
// Stage checks the whole backup and keeps its files and the request in
// data/restore. ApplyPending, before the next daemon opens anything, writes
// every new file next to its target, then commit.json, then renames them into
// place. Without a commit.json the old state is untouched; with one, each
// start finishes the renames until they all went through.

const (
	// Replace makes a part what the backup holds.
	Replace = "replace"
	// Add keeps what is there and adds what the backup has beyond it.
	Add = "add"

	// staged ends the name of a new file that waits next to its target.
	staged = ".restore"
)

// step is called between the steps of applying, for the crash test.
var step = func() {}

// Secrets drops the stored logins of a library.
type Secrets interface{ Delete(library string) error }

// Result is how the last restore went.
type Result struct {
	// At is when it ran, unix seconds.
	At int64 `json:"at"`
	// Error is why nothing was changed, empty when the restore is done.
	Error string   `json:"error,omitempty"`
	Parts []string `json:"parts,omitempty"`
	Undo  bool     `json:"undo,omitempty"`
	// Seen says the window has told the user about it.
	Seen bool `json:"seen,omitempty"`
}

// Part is one part of a backup file.
type Part struct {
	ID string `json:"id"`
	// Count is the entries in the file, Current those on this device.
	Count   int `json:"count"`
	Current int `json:"current"`
	// Addable says the part can be added to instead of replaced.
	Addable bool `json:"addable"`
}

// Info describes a backup file.
type Info struct {
	Version string `json:"version"`
	Created string `json:"created"`
	Parts   []Part `json:"parts"`
}

type request struct {
	Modes    map[string]string `json:"modes"`
	Undo     bool              `json:"undo,omitempty"`
	Manifest Manifest          `json:"manifest"`
}

type operation struct {
	Name   string `json:"name"`
	Delete bool   `json:"delete,omitempty"`
}

type commit struct {
	Ops   []operation `json:"ops"`
	Parts []string    `json:"parts"`
	Undo  bool        `json:"undo,omitempty"`
}

func (d Dirs) restoreDir() string  { return filepath.Join(d.Data, "restore") }
func (d Dirs) requestPath() string { return filepath.Join(d.restoreDir(), "request.json") }
func (d Dirs) commitPath() string  { return filepath.Join(d.restoreDir(), "commit.json") }
func (d Dirs) unpacked() string    { return filepath.Join(d.restoreDir(), "in") }
func (d Dirs) beforePath() string  { return filepath.Join(d.Data, "before-restore"+Ext) }
func (d Dirs) resultPath() string  { return filepath.Join(d.State, "restore-result.json") }

// CanUndo says whether the copy from before the last restore is there.
func CanUndo(d Dirs) bool { return exists(d.beforePath()) }

// LastResult is how the last restore went; nil before the first.
func LastResult(d Dirs) *Result {
	var r *Result
	if err := readJSON(d.resultPath(), &r); err != nil {
		log.Warnf("backup: %v", err)
		return nil
	}
	return r
}

// MarkSeen keeps the window from telling about the last restore again.
func MarkSeen(d Dirs) error {
	r := LastResult(d)
	if r == nil || r.Seen {
		return nil
	}
	r.Seen = true
	return writeJSON(d.resultPath(), r)
}

// open unpacks a backup into dir and checks everything it holds, migrating its
// databases to this version.
func open(ctx context.Context, file, dir, scratch string) (Manifest, error) {
	for _, p := range []string{dir, scratch} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return Manifest{}, err
		}
	}
	m, err := unpack(file, dir)
	if err != nil {
		return m, err
	}
	for name := range m.Files {
		if _, ok := m.Parts[partOf(name)]; !ok {
			return m, damaged("its list of parts doesn't match")
		}
		path := filepath.Join(dir, name)
		if slices.Contains(dbNames, name) {
			if err := checkDB(ctx, name, path, scratch); err != nil {
				return m, err
			}
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return m, err
		}
		if name == "libraries/libraries.json" {
			if _, err := readLibraries(path); err != nil {
				return m, err
			}
		}
		if !shape(name, data) {
			return m, damaged(name)
		}
	}
	for part := range m.Parts {
		if !slices.Contains(Parts, part) {
			return m, damaged("unknown part " + fmt.Sprintf("%q", part))
		}
	}
	return m, nil
}

// Inspect checks a backup and counts what it and this device hold.
func Inspect(ctx context.Context, d Dirs, file string) (Info, error) {
	dir, err := scratch(d)
	if err != nil {
		return Info{}, err
	}
	defer os.RemoveAll(dir)
	m, err := open(ctx, file, filepath.Join(dir, "in"), filepath.Join(dir, "check"))
	if err != nil {
		return Info{}, err
	}
	info := Info{Version: m.Version, Created: m.Created, Parts: []Part{}}
	var parts []string
	for _, p := range Parts {
		if _, ok := m.Parts[p]; ok {
			parts = append(parts, p)
		}
	}
	current, err := collect(ctx, d, filepath.Join(dir, "current"), m.Version, parts, true)
	if err != nil {
		return Info{}, err
	}
	for _, p := range parts {
		info.Parts = append(info.Parts, Part{ID: p, Count: max(m.Parts[p], 0), Current: current.Parts[p], Addable: slices.Contains(addable, p)})
	}
	return info, nil
}

// Stage checks a backup and asks the next start to restore the parts in modes,
// each with Replace or Add.
func Stage(ctx context.Context, d Dirs, file string, modes map[string]string) error {
	if len(modes) == 0 {
		return errors.New("choose what to restore")
	}
	return stage(ctx, d, file, modes)
}

// StageUndo asks the next start to put back what the last restore replaced.
func StageUndo(ctx context.Context, d Dirs) error {
	if !CanUndo(d) {
		return errors.New("there is no restore to undo")
	}
	return stage(ctx, d, d.beforePath(), nil)
}

// stage with nil modes replaces every part of the file, which is an undo.
func stage(ctx context.Context, d Dirs, file string, modes map[string]string) (err error) {
	// A committed restore has to finish first.
	if exists(d.commitPath()) {
		return errors.New("a restore is still unfinished; restart the player first")
	}
	if err := os.RemoveAll(d.restoreDir()); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(d.restoreDir())
		}
	}()
	check := filepath.Join(d.restoreDir(), "check")
	m, err := open(ctx, file, d.unpacked(), check)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(check); err != nil {
		return err
	}
	req := request{Modes: modes, Undo: modes == nil, Manifest: m}
	if req.Undo {
		req.Modes = map[string]string{}
		for p := range m.Parts {
			req.Modes[p] = Replace
		}
	}
	for part, mode := range req.Modes {
		switch {
		case mode != Replace && mode != Add:
			return fmt.Errorf("%s: the mode is %s or %s", part, Replace, Add)
		case !hasPart(m, part):
			return fmt.Errorf("the backup holds no %q", part)
		case mode == Add && !slices.Contains(addable, part):
			return fmt.Errorf("%s can only be replaced", part)
		}
	}
	return writeJSON(d.requestPath(), req)
}

func hasPart(m Manifest, part string) bool {
	_, ok := m.Parts[part]
	return ok
}

// ApplyPending finishes a staged restore; it runs before anything opens the
// app's files. Nothing pending is a nil result. A restore that can't be
// prepared changes nothing and says why in the result. An error means a
// committed restore couldn't finish, and the daemon must not run on it.
func ApplyPending(ctx context.Context, d Dirs, secrets Secrets, version string) (*Result, error) {
	// Scratch folders of a process that didn't get to remove them.
	left, _ := filepath.Glob(filepath.Join(d.Data, "backup-tmp-*"))
	for _, dir := range left {
		os.RemoveAll(dir)
	}
	if exists(d.commitPath()) {
		return finish(d)
	}
	var req request
	switch data, err := os.ReadFile(d.requestPath()); {
	case errors.Is(err, fs.ErrNotExist):
		os.RemoveAll(d.restoreDir())
		return nil, nil
	case err != nil:
		return fail(d, request{}, err)
	default:
		if err := json.Unmarshal(data, &req); err != nil {
			return fail(d, request{}, damaged("the request"))
		}
	}
	c, err := prepare(ctx, d, req, secrets, version)
	if err != nil {
		return fail(d, req, err)
	}
	step()
	if err := writeJSON(d.commitPath(), c); err != nil {
		return fail(d, req, err)
	}
	syncDir(d.restoreDir())
	step()
	return finish(d)
}

// fail drops a restore that hasn't changed anything yet.
func fail(d Dirs, req request, cause error) (*Result, error) {
	log.Warnf("backup: the restore was not done: %v", cause)
	for _, name := range d.names() {
		if path, ok := d.target(name); ok {
			os.Remove(path + staged)
		}
	}
	res := &Result{At: time.Now().Unix(), Error: cause.Error(), Undo: req.Undo}
	if err := writeJSON(d.resultPath(), res); err != nil {
		log.Warnf("backup: %v", err)
	}
	if err := os.RemoveAll(d.restoreDir()); err != nil {
		return res, err
	}
	return res, nil
}

// finish renames the committed files into place. Every step can be repeated.
func finish(d Dirs) (*Result, error) {
	var c commit
	if err := readJSON(d.commitPath(), &c); err != nil {
		return nil, fmt.Errorf("finish the restore: %w", err)
	}
	// From here on the commit alone says what to do; a request left behind
	// would restore a second time, over the copy for Undo.
	if err := os.Remove(d.requestPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("finish the restore: %w", err)
	}
	dirs := map[string]bool{}
	for _, op := range c.Ops {
		step()
		path, ok := d.target(op.Name)
		if !ok {
			return nil, fmt.Errorf("finish the restore: unknown file %q", op.Name)
		}
		if err := apply(op, path); err != nil {
			return nil, fmt.Errorf("finish the restore: %w", err)
		}
		dirs[filepath.Dir(path)] = true
	}
	for dir := range dirs {
		syncDir(dir)
	}
	step()
	res := &Result{At: time.Now().Unix(), Parts: c.Parts, Undo: c.Undo}
	if err := writeJSON(d.resultPath(), res); err != nil {
		log.Warnf("backup: %v", err)
	}
	step()
	if err := os.Remove(d.commitPath()); err != nil {
		return nil, fmt.Errorf("finish the restore: %w", err)
	}
	step()
	if err := os.RemoveAll(d.restoreDir()); err != nil {
		log.Warnf("backup: %v", err)
	}
	return res, nil
}

func apply(op operation, path string) error {
	db := strings.HasSuffix(path, ".db")
	remove := func(p string) error {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	// A log or index left by the old database would be replayed into the new one.
	sidecars := func() error { return errors.Join(remove(path+"-wal"), remove(path+"-shm")) }
	if op.Delete {
		if err := remove(path); err != nil || !db {
			return err
		}
		return sidecars()
	}
	// No staged file means an earlier start moved it already.
	if _, err := os.Lstat(path + staged); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if db {
		if err := sidecars(); err != nil {
			return err
		}
	}
	return os.Rename(path+staged, path)
}

// syncDir makes renames in a folder last through a power cut, where the file
// system allows it.
func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	_ = f.Sync()
}

// targets are the files a restore writes besides the lyrics, by name.
func (d Dirs) targets() map[string]string {
	t := d.plain()
	t["settings/scrobble.json"] = d.scrobbles()
	t["favorites/pending.json"] = d.pendingPath()
	t["hidden/ui-state.json"] = d.uiState()
	t["data/library.db"] = d.libraryDB()
	t["data/playlists.db"] = d.playlistsDB()
	t["data/history.db"] = d.historyDB()
	t["data/before-restore"] = d.beforePath()
	return t
}

// target is the path a name stands for. A commit holds names, never paths.
func (d Dirs) target(name string) (string, bool) {
	if lyricsName.MatchString(name) {
		return filepath.Join(d.Data, strings.TrimPrefix(name, "lyrics/")), true
	}
	path, ok := d.targets()[name]
	return path, ok
}

// names are every name that can have a staged file now.
func (d Dirs) names() []string {
	var names []string
	for name := range d.targets() {
		names = append(names, name)
	}
	for _, sub := range lyricsDirs {
		files, _ := os.ReadDir(filepath.Join(d.Data, sub))
		for _, f := range files {
			if name := "lyrics/" + sub + "/" + strings.TrimSuffix(f.Name(), staged); lyricsName.MatchString(name) {
				names = append(names, name)
			}
		}
	}
	return names
}
