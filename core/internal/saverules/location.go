package saverules

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Modes of the save location.
const (
	// LocationAsk is a folder picked for every save.
	LocationAsk = "ask"
	// LocationFolder is one folder for all.
	LocationFolder = "folder"
)

// Location is where tracks picked by hand are saved. Rules have folders of
// their own.
type Location struct {
	Mode string `json:"mode"`
	// Folder is the one for LocationFolder. Default says that it is the user's
	// downloads folder because none was chosen.
	Folder  string `json:"folder"`
	Default bool   `json:"default"`
}

const (
	modeKey   = "location"
	folderKey = "folder"
	mountKey  = "folderMount"
)

// ErrNoFolder is a save without a folder while the user wants to pick one.
var ErrNoFolder = source.CodeError{Code: "saveNeedsFolder", Message: "pick a folder to save to"}

var errFolderMissing = source.CodeError{Code: codeFolderGone, Message: "the folder doesn't exist"}

func (f ruleFile) location() Location {
	l := Location{Mode: LocationAsk}
	if f.mode != "" {
		l.Mode = f.mode
	}
	if l.Folder = f.folder; l.Folder == "" {
		l.Folder, l.Default = downloads(), true
	}
	return l
}

// SetLocation changes the mode, the folder or both; nil leaves either as it
// is, and an empty folder is the downloads folder again.
func (r *Runner) SetLocation(mode, folder *string) (Location, error) {
	if mode == nil && folder == nil {
		return Location{}, errors.New("give a mode or a folder")
	}
	if mode != nil && *mode != LocationAsk && *mode != LocationFolder {
		return Location{}, errors.New("mode must be ask or folder")
	}
	dir := ""
	if folder != nil && *folder != "" {
		var err error
		if dir, err = cleanFolder(*folder); err != nil {
			return Location{}, err
		}
		if err := checkFolder(dir, ""); err != nil {
			return Location{}, err
		}
	}
	var l Location
	err := r.edit(func(f *ruleFile) error {
		f.top = maps.Clone(f.top)
		if mode != nil {
			f.mode = *mode
		}
		if folder != nil {
			if f.folder = dir; dir == "" {
				delete(f.top, folderKey)
			}
		}
		l = f.location()
		// The mode alone changes nothing about a chosen folder, whose share may
		// be away right now.
		if folder == nil && !l.Default {
			return nil
		}
		if f.mount = r.mountAt(l.Folder); f.mount == "" {
			delete(f.top, mountKey)
		}
		return nil
	})
	return l, err
}

// target is the folder to save to, with the one a request names before the
// fixed one, and where its filesystem is mounted.
func (r *Runner) target(folder string) (dir, mount string, err error) {
	if folder == "" {
		r.mu.Lock()
		l, at := r.file.location(), r.file.mount
		r.mu.Unlock()
		if l.Mode != LocationFolder {
			return "", "", ErrNoFolder
		}
		// The downloads folder may have moved off the share since.
		if within(at, l.Folder) {
			mount = at
		}
		folder = l.Folder
	}
	if dir, err = cleanFolder(folder); err != nil {
		return "", "", err
	}
	if mount == "" {
		return dir, r.mountAt(dir), checkFolder(dir, "")
	}
	return dir, mount, checkFolder(dir, mount)
}

// downloads is the user's XDG downloads folder.
func downloads() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if dir := os.Getenv("XDG_DOWNLOAD_DIR"); filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	data, _ := os.ReadFile(filepath.Join(paths.XDGConfigHome(), "user-dirs.dirs"))
	for _, line := range strings.Split(string(data), "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"`)
		if rest, ok := strings.CutPrefix(v, "$HOME"); ok {
			v = home + "/" + rest
		}
		// The home folder itself means that there is no such folder.
		if v = filepath.Clean(v); filepath.IsAbs(v) && v != filepath.Clean(home) {
			return v
		}
	}
	return filepath.Join(home, "Downloads")
}
