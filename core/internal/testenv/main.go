package testenv

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// tmpBase is fixed, so unix socket paths stay short and a run finds what
	// killed runs left.
	tmpBase   = "/tmp"
	dirPrefix = "dmt-"
	// marker names the run's folder to the processes a test starts.
	marker = "DMUSIC_TESTENV"
)

// unset are the variables that lead to the desktop or to the user's own files.
var unset = []string{
	"GOTMPDIR", "DMUSIC_SOCKET", "WAYLAND_DISPLAY", "DISPLAY", "HYPRLAND_INSTANCE_SIGNATURE", "MANGO_INSTANCE_SIGNATURE",
	"NIRI_SOCKET", "SWAYSOCK", "PIPEWIRE_RUNTIME_DIR", "PULSE_RUNTIME_PATH", "XDG_DOWNLOAD_DIR", "LANGUAGE",
}

// root is the folder of this run, empty without Main.
var root string

// Main is the whole of a package's TestMain; it runs the tests and exits. A
// test binary that stands in for another program branches off before calling it.
//
// The run gets its own folder as TMPDIR, removed at the end, and one a killed
// run left is removed at the next start. It also gets a private
// XDG_RUNTIME_DIR, no session or system bus, display or sound server, the
// C.UTF-8 locale and UTC. Processes the tests start inherit all of it and, under
// the race detector, exit without its one second pause.
//
// Each setup runs before the tests, inside that environment.
func Main(m *testing.M, setup ...func()) {
	os.Exit(run(m, setup))
}

func run(m *testing.M, setup []func()) int {
	// A test binary started by a test shares that run's folder and environment.
	if dir := os.Getenv(marker); inUse(dir) {
		root = dir
	} else {
		sweep(tmpBase, os.Getuid())
		lock, err := claim(tmpBase)
		if err != nil {
			fmt.Fprintln(os.Stderr, "testenv:", err)
			return 1
		}
		root = lock.Name()
		defer func() {
			if err := removeAll(root); err != nil {
				fmt.Fprintln(os.Stderr, "testenv:", err)
			}
			lock.Close()
		}()
		if err := sandbox(root); err != nil {
			fmt.Fprintln(os.Stderr, "testenv:", err)
			return 1
		}
	}
	for _, f := range setup {
		f()
	}
	return m.Run()
}

func sandbox(dir string) error {
	runtimeDir := filepath.Join(dir, "run")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		return err
	}
	env := map[string]string{
		"TMPDIR":                   dir,
		marker:                     dir,
		"XDG_RUNTIME_DIR":          runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/nonexistent",
		"DBUS_SYSTEM_BUS_ADDRESS":  "unix:path=/nonexistent",
		"PIPEWIRE_REMOTE":          filepath.Join(dir, "no-pipewire"),
		"PULSE_SERVER":             filepath.Join(dir, "no-pulse"),
		"LANG":                     "C.UTF-8",
		"LC_ALL":                   "C.UTF-8",
		"TZ":                       "UTC",
		// The race runtime reads this as a process starts, so this process keeps
		// its pause and still reports a race in a last goroutine.
		"GORACE": strings.TrimSpace(os.Getenv("GORACE") + " atexit_sleep_ms=0"),
	}
	for name, value := range env {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	for _, name := range unset {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	// TZ is not read again once the process has used the local time.
	time.Local = time.UTC
	return nil
}

// claim makes this run's folder and returns it open and locked. The lock lasts
// as long as the process, also where a sweep cannot see its pid.
func claim(base string) (*os.File, error) {
	for {
		dir := filepath.Join(base, fmt.Sprintf("%s%d-%s", dirPrefix, os.Getpid(), strings.ToLower(rand.Text()[:4])))
		if err := os.Mkdir(dir, 0o700); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		f, err := os.Open(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
		// A sweep that got the lock first has removed the folder.
		if _, err := os.Stat(dir); err != nil {
			f.Close()
			continue
		}
		return f, nil
	}
}

// inUse reports whether dir is the folder of a run that still holds its lock.
func inUse(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// dirName matches the names claim makes and no others: the sweep deletes them.
var dirName = regexp.MustCompile(`^` + dirPrefix + `(\d+)-[a-z2-7]{4}$`)

// sweep removes the folders in base of uid's runs that are gone: no process has
// the pid in the name and nothing holds the lock.
func sweep(base string, uid int) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		m := dirName.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(m[1])
		if err != nil || pid <= 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			continue
		}
		removeDead(filepath.Join(base, e.Name()), uid)
	}
}

func removeDead(dir string, uid int) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
		return
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	_ = removeAll(dir)
}

// removeAll is os.RemoveAll that also gets past folders a test made read-only.
func removeAll(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// SocketDir is a folder for unix sockets, removed after the test. Its path is
// short however long the test's name is, which t.TempDir's is not.
func SocketDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
