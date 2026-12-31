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

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

const (
	FileName       = "dev.duxlabs.music.desktop"
	legacyFileName = "io.github.conava.DuxMusic.desktop" // legacy name
	// marker tells the entry written here from one the user made.
	marker = "X-DuxMusic-Autostart=true"
)

var (
	errForeign      = errors.New("another autostart entry has this name; remove it first")
	errUnusablePath = errors.New("the program's path can't go into an autostart entry")
)

// Entry is the autostart file in Dir that runs Exec.
type Entry struct{ Dir, Exec string }

func (e Entry) path() string { return filepath.Join(e.Dir, FileName) }

// adoptLegacy gives an entry written here under the old name the current one.
func (e Entry) adoptLegacy() error {
	old := filepath.Join(e.Dir, legacyFileName)
	_, ours, err := read(old)
	if err != nil || !ours {
		return err
	}
	there, _, err := read(e.path())
	switch {
	case err != nil:
		return err
	case there:
		return os.Remove(old)
	}
	return os.Rename(old, e.path())
}

// read says whether a file is there and whether it was written here.
func read(path string) (there, ours bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, strings.Contains(string(data), "\n"+marker+"\n"), nil
}

// Refresh says whether the entry written here is still on. One a desktop tool
// turned off stays as it is. A program that is gone is replaced in the Exec
// line; a present one stays, so a second build doesn't take the entry over.
func (e Entry) Refresh() (bool, error) {
	if err := e.adoptLegacy(); err != nil {
		return false, err
	}
	_, ours, err := read(e.path())
	if err != nil || !ours {
		return false, err
	}
	data, err := os.ReadFile(e.path())
	if err != nil {
		return false, err
	}
	lines := strings.Split(string(data), "\n")
	at := -1
	for i, line := range lines {
		switch {
		case line == "Hidden=true" || line == "X-GNOME-Autostart-enabled=false":
			return false, nil
		case strings.HasPrefix(line, "Exec="):
			at = i
		}
	}
	if at < 0 {
		return true, nil
	}
	if _, err := exec.LookPath(program(lines[at])); err == nil {
		return true, nil
	}
	if strings.ContainsFunc(e.Exec, unicode.IsControl) {
		return true, errUnusablePath
	}
	lines[at] = "Exec=" + quote(e.Exec) + " daemon"
	return true, atomicfile.WriteFile(e.path(), []byte(strings.Join(lines, "\n")), 0o644)
}

// program is the first argument of an Exec line, quote undone.
func program(line string) string {
	v := strings.ReplaceAll(strings.TrimPrefix(line, "Exec="), `\\`, `\`)
	rest, quoted := strings.CutPrefix(v, `"`)
	if !quoted {
		first, _, _ := strings.Cut(v, " ")
		return first
	}
	var out strings.Builder
	for i := 0; i < len(rest) && rest[i] != '"'; i++ {
		if (rest[i] == '\\' || rest[i] == '%') && i+1 < len(rest) {
			i++
		}
		out.WriteByte(rest[i])
	}
	return out.String()
}

// Set writes or removes the entry. A file someone else put there is left alone.
func (e Entry) Set(on bool) error {
	if err := e.adoptLegacy(); err != nil {
		return err
	}
	there, ours, err := read(e.path())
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
		return errUnusablePath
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
