// Package autostart starts the daemon at login through an entry in the XDG
// autostart folder. A Flatpak asks the Background portal instead.
package autostart

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Conava/dux-music/core/internal/atomicfile"
)

const (
	FileName = "io.github.conava.DuxMusic.desktop"
	// marker tells the entry written here from one the user made.
	marker = "X-DuxMusic-Autostart=true"
)

var errForeign = errors.New("another autostart entry has this name; remove it first")

// Entry is the autostart file in Dir that runs Exec.
type Entry struct{ Dir, Exec string }

func (e Entry) path() string { return filepath.Join(e.Dir, FileName) }

// read says whether a file is there and whether it was written here.
func (e Entry) read() (there, ours bool, err error) {
	data, err := os.ReadFile(e.path())
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, strings.Contains(string(data), "\n"+marker+"\n"), nil
}

// Present says whether the entry written here exists.
func (e Entry) Present() bool {
	_, ours, _ := e.read()
	return ours
}

// Set writes or removes the entry. A file someone else put there is left alone.
func (e Entry) Set(on bool) error {
	there, ours, err := e.read()
	if err != nil {
		return err
	}
	if !on {
		if !ours {
			return nil
		}
		return os.Remove(e.path())
	}
	if there && !ours {
		return errForeign
	}
	if strings.ContainsFunc(e.Exec, unicode.IsControl) {
		return errors.New("the program's path can't go into an autostart entry")
	}
	if err := os.MkdirAll(e.Dir, 0o700); err != nil {
		return err
	}
	body := "[Desktop Entry]\nType=Application\nName=Music\nIcon=dev.duxlabs.music\nExec=" + quote(e.Exec) +
		" daemon\nTerminal=false\n" + marker + "\n"
	return atomicfile.WriteFile(e.path(), []byte(body), 0o644)
}

// quote is one Exec argument: quoted by the desktop entry rules, then escaped
// as a string value, with field codes turned off.
func quote(arg string) string {
	arg = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(arg)
	return `"` + strings.ReplaceAll(arg, `\`, `\\`) + `"`
}

// Program is the path the entry runs: the name on PATH when it leads to this
// binary, so an upgrade that moves the file keeps working.
func Program() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if onPath, err := exec.LookPath(filepath.Base(self)); err == nil && filepath.IsAbs(onPath) {
		if resolved, err := filepath.EvalSymlinks(onPath); err == nil && resolved == self {
			return onPath, nil
		}
	}
	return self, nil
}
