package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

// Intervals of the automatic backups; any other value is off.
const (
	Daily  = "daily"
	Weekly = "weekly"
)

// keptAuto is how many automatic backups stay in the folder.
const keptAuto = 5

var autoName = regexp.MustCompile(`^dux-music-auto-\d{8}-\d{6}\.dmbackup$`)

// AutoState is what became of the automatic backups.
type AutoState struct {
	// At is when the data was last compared, Written when a file was last
	// written; both unix seconds.
	At      int64  `json:"at,omitempty"`
	Written int64  `json:"written,omitempty"`
	Folder  string `json:"folder,omitempty"`
	File    string `json:"file,omitempty"`
	// Changes identifies the data in File.
	Changes string `json:"changes,omitempty"`
	// Error is why the last try failed.
	Error string `json:"error,omitempty"`
}

func (d Dirs) autoPath() string { return filepath.Join(d.State, "backup-auto.json") }

// LastAuto is the state of the automatic backups.
func LastAuto(d Dirs) AutoState {
	var s AutoState
	if err := readJSON(d.autoPath(), &s); err != nil {
		log.Warnf("backup: %v", err)
		return AutoState{}
	}
	return s
}

// Auto writes a backup into folder when one is due and something changed since
// the last, and drops all but the newest keptAuto. The folder is never made: a
// drive that isn't there must not turn into files in its empty mount point.
func Auto(ctx context.Context, d Dirs, folder, interval, version string, now time.Time) (bool, error) {
	every := map[string]time.Duration{Daily: 24 * time.Hour, Weekly: 7 * 24 * time.Hour}[interval]
	if every == 0 || folder == "" {
		return false, nil
	}
	last := LastAuto(d)
	present := last.File != "" && exists(filepath.Join(folder, last.File))
	if last.Folder == folder && last.Error == "" && present && now.Sub(time.Unix(last.At, 0)) < every {
		return false, nil
	}
	wrote, next, err := writeAuto(ctx, d, folder, version, now, last)
	if err != nil {
		next = last
		next.Folder, next.Error = folder, err.Error()
	}
	return wrote, errors.Join(err, writeJSON(d.autoPath(), next))
}

func writeAuto(ctx context.Context, d Dirs, folder, version string, now time.Time, last AutoState) (bool, AutoState, error) {
	if st, err := os.Stat(folder); errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return false, last, errors.New("the backup folder doesn't exist")
	} else if err != nil {
		return false, last, err
	}
	dir, err := scratch(d)
	if err != nil {
		return false, last, err
	}
	defer os.RemoveAll(dir)
	m, err := collect(ctx, d, dir, version, Parts, false)
	if err != nil {
		return false, last, err
	}
	sum := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(m.Files)) {
		fmt.Fprintf(sum, "%s %s\n", name, m.Files[name].SHA256)
	}
	next := AutoState{At: now.Unix(), Written: last.Written, Folder: folder, File: last.File, Changes: fmt.Sprintf("%x", sum.Sum(nil))}
	if last.Folder == folder && last.Changes == next.Changes && last.File != "" && exists(filepath.Join(folder, last.File)) {
		return false, next, nil
	}
	next.File = "dux-music-auto-" + now.Format("20060102-150405") + Ext
	next.Written = now.Unix()
	if err := writeArchive(filepath.Join(folder, next.File), dir, m); err != nil {
		return false, last, err
	}
	prune(folder, next.File)
	return true, next, nil
}

// prune removes the oldest automatic backups. Other files are left alone, and
// so is the one just written, whatever the clock said.
func prune(folder, written string) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		log.Warnf("backup: %v", err)
		return
	}
	var old []string
	for _, e := range entries {
		if e.Type().IsRegular() && autoName.MatchString(e.Name()) && e.Name() != written {
			old = append(old, e.Name())
		}
	}
	// The names sort by time.
	for _, name := range old[:max(0, len(old)-(keptAuto-1))] {
		if err := os.Remove(filepath.Join(folder, name)); err != nil {
			log.Warnf("backup: %v", err)
		}
	}
}
