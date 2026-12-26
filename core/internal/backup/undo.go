package backup

import (
	"archive/zip"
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

	"github.com/Conava/dux-music/core/internal/reach"
)

// slotNames are the copies for Undo, the newest first.
var slotNames = []string{"data/before-restore", "data/before-restore-2", "data/before-restore-3"}

// slot is the path of the i-th copy for Undo.
func (d Dirs) slot(i int) string {
	name := "before-restore"
	if i > 0 {
		name = fmt.Sprintf("%s-%d", name, i+1)
	}
	return filepath.Join(d.Data, name+Ext)
}

// keptName is the backup of what the last undo replaced.
const keptName = "data/before-undo"

func (d Dirs) keptPath() string { return filepath.Join(d.Data, "before-undo"+Ext) }

// CanUndo says whether a copy from before a restore is there.
func CanUndo(d Dirs) bool { return exists(d.slot(0)) }

// UndoFrom is when the data Undo would bring back was copied, unix seconds; 0
// without a copy.
func UndoFrom(d Dirs) int64 {
	z, err := zip.OpenReader(d.slot(0))
	if err != nil {
		return 0
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != manifestName {
			continue
		}
		var m Manifest
		data, err := readEntry(f, maxJSON)
		if err != nil || json.Unmarshal(data, &m) != nil {
			return 0
		}
		t, err := time.Parse(time.RFC3339, m.Created)
		if err != nil {
			return 0
		}
		return t.Unix()
	}
	return 0
}

// DropUndo deletes the copies kept of replaced data, which hold the history:
// those for Undo, what the last undo replaced and the damaged files.
func DropUndo(d Dirs) error {
	var errs []error
	remove := func(path string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for i := range slotNames {
		remove(d.slot(i))
	}
	remove(d.keptPath())
	for _, path := range d.targets() {
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), filepath.Base(path)+".unreadable") {
				remove(filepath.Join(filepath.Dir(path), e.Name()))
			}
		}
	}
	return errors.Join(errs...)
}

func (d Dirs) stalePath() string { return filepath.Join(d.State, "restore-stale.json") }

// markStale notes the libraries whose cached copies have to go, and drops what
// was learned about reaching their servers.
func (d Dirs) markStale(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := os.Remove(reach.StateFile(d.State, id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warnf("backup: %v", err)
		}
	}
	all := append(StaleLibraries(d), ids...)
	slices.Sort(all)
	return writeJSON(d.stalePath(), slices.Compact(all))
}

// StaleLibraries are those a restore removed or pointed at other data, until
// ClearStale.
func StaleLibraries(d Dirs) []string {
	var ids []string
	if err := readJSON(d.stalePath(), &ids); err != nil {
		log.Warnf("backup: %v", err)
	}
	return ids
}

// ClearStale forgets the list once the cache is cleared.
func ClearStale(d Dirs) {
	if err := os.Remove(d.stalePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("backup: %v", err)
	}
}
