package backup

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

// Intervals of the automatic backups; any other value is off.
const (
	Daily  = "daily"
	Weekly = "weekly"
)

// keptAuto is how many automatic backups stay in the folder.
const keptAuto = 5

// autoPrefix starts the names of this install's automatic backups, so that
// devices sharing a folder prune only their own.
func autoPrefix(d Dirs) (string, error) {
	path := filepath.Join(d.State, "backup-id")
	data, err := os.ReadFile(path)
	if id := string(data); err == nil && installID.MatchString(id) {
		return "dux-music-auto-" + id + "-", nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw)
	return "dux-music-auto-" + id + "-", atomicfile.WriteFile(path, []byte(id), 0o600)
}

var (
	installID = regexp.MustCompile(`^[0-9a-f]{8}$`)
	autoStamp = regexp.MustCompile(`^\d{8}-\d{6}\.dmbackup$`)
)

// retryAfter is how long after a failed backup the folder is left alone.
const retryAfter = time.Hour

// lossKept is how long a backup from before playlists went missing stays.
const lossKept = 30 * 24 * time.Hour

// loss is a backup followed by one with fewer playlists: it held Count, and At
// is when the next one was written, unix seconds.
type loss struct {
	File  string `json:"file"`
	Count int    `json:"count"`
	At    int64  `json:"at"`
}

// stillKept are the losses to keep backups for: the latest and the one that
// held the most, while neither is older than lossKept.
func stillKept(had []loss, fresh *loss, now time.Time) []loss {
	var out []loss
	for _, l := range had {
		if now.Sub(time.Unix(l.At, 0)) < lossKept {
			out = append(out, l)
		}
	}
	if fresh != nil {
		out = append(out, *fresh)
	}
	if len(out) < 2 {
		return out
	}
	latest := out[len(out)-1]
	most := slices.MaxFunc(out, func(a, b loss) int { return cmp.Or(cmp.Compare(a.Count, b.Count), cmp.Compare(a.At, b.At)) })
	if most == latest {
		return []loss{latest}
	}
	return []loss{most, latest}
}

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
	// Error is why the last try failed, Tried when.
	Error string `json:"error,omitempty"`
	Tried int64  `json:"tried,omitempty"`
	// LeftOut names what couldn't be read and isn't in File.
	LeftOut []string `json:"leftOut,omitempty"`
	// Mount says Folder was a mount point.
	Mount bool `json:"mount,omitempty"`
	// Lost are the backups kept because playlists went missing after them.
	Lost []loss `json:"lost,omitempty"`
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
	// A time ahead of now is a clock that was wrong, so it is due.
	within := func(at int64, d time.Duration) bool {
		since := now.Sub(time.Unix(at, 0))
		return since >= 0 && since < d
	}
	// The folder isn't looked at before something is due: that would wake a
	// drive or a network share.
	if last.Folder == folder && (last.Error == "" && within(last.At, every) || last.Error != "" && within(last.Tried, retryAfter)) {
		return false, nil
	}
	wrote, next, err := writeAuto(ctx, d, folder, version, now, last)
	if err != nil {
		next = last
		next.Folder, next.Error, next.Tried = folder, err.Error(), now.Unix()
	}
	return wrote, errors.Join(err, writeJSON(d.autoPath(), next))
}

func writeAuto(ctx context.Context, d Dirs, folder, version string, now time.Time, last AutoState) (bool, AutoState, error) {
	gone := errors.New("the backup folder doesn't exist")
	st, err := os.Stat(folder)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return false, last, gone
	}
	if err != nil {
		return false, last, err
	}
	mount := isMount(folder)
	// A drive that isn't mounted leaves its mount point, empty.
	if last.Folder == folder && last.Mount && !mount {
		entries, err := os.ReadDir(folder)
		if err != nil {
			return false, last, err
		}
		if len(entries) == 0 {
			return false, last, gone
		}
	}
	prefix, err := autoPrefix(d)
	if err != nil {
		return false, last, err
	}
	dir, err := scratch(d)
	if err != nil {
		return false, last, err
	}
	defer os.RemoveAll(dir)
	m, err := collect(ctx, d, dir, version, Parts, nil)
	if err != nil {
		return false, last, err
	}
	sum := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(m.Files)) {
		fmt.Fprintf(sum, "%s %s\n", name, m.Files[name].SHA256)
	}
	next := AutoState{At: now.Unix(), Written: last.Written, Folder: folder, File: last.File, Changes: fmt.Sprintf("%x", sum.Sum(nil)),
		LeftOut: m.LeftOut, Mount: mount}
	if last.Folder == folder {
		next.Lost = last.Lost
	}
	if last.Folder == folder && last.Changes == next.Changes && last.File != "" && exists(filepath.Join(folder, last.File)) {
		return false, next, nil
	}
	next.File = prefix + now.Format("20060102-150405") + Ext
	next.Written = now.Unix()
	if err := writeArchive(filepath.Join(folder, next.File), dir, m, restorable(ctx, dir)); err != nil {
		return false, last, full(err)
	}
	var fresh *loss
	if last.Folder == folder && last.File != "" {
		if had := playlistCount(filepath.Join(folder, last.File)); had > m.Parts["playlists"] {
			fresh = &loss{File: last.File, Count: had, At: now.Unix()}
		}
	}
	next.Lost = stillKept(next.Lost, fresh, now)
	prune(folder, prefix, next.File, m.Parts["playlists"] == 0, next.Lost)
	return true, next, nil
}

// isMount says whether dir is on another file system than the folder it is in.
var isMount = func(dir string) bool {
	// A link's target is what has to be mounted.
	if target, err := filepath.EvalSymlinks(dir); err == nil {
		dir = target
	}
	device := func(path string) (uint64, bool) {
		st, err := os.Stat(path)
		if err != nil {
			return 0, false
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return 0, false
		}
		return uint64(sys.Dev), true
	}
	inner, ok := device(dir)
	outer, found := device(filepath.Dir(filepath.Clean(dir)))
	return ok && found && inner != outer
}

// prune removes this install's oldest automatic backups and what a killed
// write left. Other files are left alone, and so is the one just written,
// whatever the clock said. With noPlaylists, the latest that has some stays
// too: the device's may be lost. So do those in lost.
func prune(folder, prefix, written string, noPlaylists bool, lost []loss) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		log.Warnf("backup: %v", err)
		return
	}
	var old []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(e.Name(), tempPrefix) {
			// A day old: another device may be writing a younger one.
			if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(folder, e.Name()))
			}
			continue
		}
		if stamp, ours := strings.CutPrefix(e.Name(), prefix); ours && autoStamp.MatchString(stamp) && e.Name() != written {
			old = append(old, e.Name())
		}
	}
	// The names sort by time.
	kept := ""
	for i := len(old) - 1; noPlaylists && i >= 0; i-- {
		if playlistCount(filepath.Join(folder, old[i])) > 0 {
			kept = old[i]
			break
		}
	}
	for _, name := range old[:max(0, len(old)-(keptAuto-1))] {
		if name == kept || slices.ContainsFunc(lost, func(l loss) bool { return l.File == name }) {
			continue
		}
		if err := os.Remove(filepath.Join(folder, name)); err != nil {
			log.Warnf("backup: %v", err)
		}
	}
}

// playlistCount is how many playlists the backup's list of parts counts, 0 for
// a file that can't be read.
func playlistCount(path string) int {
	z, err := zip.OpenReader(path)
	if err != nil {
		return 0
	}
	defer z.Close()
	m, ok := manifestOf(&z.Reader)
	if !ok {
		return 0
	}
	return m.Parts["playlists"]
}
