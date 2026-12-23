package testenv

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helperEnv picks what TestHelper does in a child process of a test.
const helperEnv = "TESTENV_HELPER"

func TestMain(m *testing.M) { Main(m) }

// helper is the test binary as a test run of its own, or with shared as a
// child that inherits this run's environment.
func helper(mode string, shared bool) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelper$")
	for _, kv := range os.Environ() {
		if !shared && (strings.HasPrefix(kv, marker+"=") || strings.HasPrefix(kv, "GORACE=")) {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env, helperEnv+"="+mode)
	return cmd
}

func TestHelper(t *testing.T) {
	switch os.Getenv(helperEnv) {
	case "":
		t.Skip("only runs as a child of another test")
	case "report":
		fmt.Println("dir=" + os.TempDir())
	case "leave":
		require.NoError(t, os.WriteFile(filepath.Join(os.TempDir(), "left"), nil, 0o600))
		locked := filepath.Join(os.TempDir(), "locked")
		require.NoError(t, os.MkdirAll(filepath.Join(locked, "in"), 0o700))
		require.NoError(t, os.Chmod(locked, 0o500))
		fmt.Println("dir=" + os.TempDir())
		t.Fail()
	case "hold":
		fmt.Println("dir=" + os.TempDir())
		_, _ = io.Copy(io.Discard, os.Stdin)
	case "race":
		lateRace()
	case "steps":
		failingSteps(t)
	}
}

func printedDir(t *testing.T, out string) string {
	t.Helper()
	for line := range strings.Lines(out) {
		if dir, ok := strings.CutPrefix(line, "dir="); ok {
			return strings.TrimSpace(dir)
		}
	}
	require.Fail(t, "the helper printed no folder", out)
	return ""
}

func TestMainSandboxesTheTestProcess(t *testing.T) {
	dir := os.TempDir()
	assert.Regexp(t, fmt.Sprintf(`^/tmp/dmt-%d-[a-z2-7]{4}$`, os.Getpid()), dir)

	run := os.Getenv("XDG_RUNTIME_DIR")
	assert.Equal(t, filepath.Join(dir, "run"), run)
	fi, err := os.Stat(run)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm())

	for name, want := range map[string]string{
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/nonexistent",
		"DBUS_SYSTEM_BUS_ADDRESS":  "unix:path=/nonexistent",
		"PIPEWIRE_REMOTE":          filepath.Join(dir, "no-pipewire"),
		"PULSE_SERVER":             filepath.Join(dir, "no-pulse"),
		"LANG":                     "C.UTF-8",
		"LC_ALL":                   "C.UTF-8",
		"TZ":                       "UTC",
	} {
		assert.Equal(t, want, os.Getenv(name), name)
	}
	assert.Equal(t, time.UTC, time.Local)
	assert.True(t, strings.HasSuffix(os.Getenv("GORACE"), "atexit_sleep_ms=0"), os.Getenv("GORACE"))
	for _, name := range unset {
		_, ok := os.LookupEnv(name)
		assert.False(t, ok, "%s is still set", name)
	}
}

func TestSocketDirStaysShortUnderATestNameSoLongThatTempDirWouldNotFit(t *testing.T) {
	l, err := net.Listen("unix", filepath.Join(SocketDir(t), "a-rather-long-name.sock"))
	require.NoError(t, err)
	require.NoError(t, l.Close())
}

func TestARunRemovesItsFolderAlsoWhenItFails(t *testing.T) {
	out, err := helper("leave", false).CombinedOutput()
	require.Error(t, err, "the failing test's exit code was lost")
	dir := printedDir(t, string(out))
	assert.NotEqual(t, os.TempDir(), dir)
	assert.NoDirExists(t, dir)
}

func TestAChildSharesItsParentsFolder(t *testing.T) {
	out, err := helper("report", true).CombinedOutput()
	require.NoError(t, err, string(out))
	assert.Equal(t, os.TempDir(), printedDir(t, string(out)))
	assert.DirExists(t, os.TempDir())
}

func TestASweepSparesALiveRun(t *testing.T) {
	cmd := helper("hold", false)
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer in.Close()
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	dir := printedDir(t, line)

	sweep(tmpBase, os.Getuid())
	// Another run sweeps at its start too.
	other, err := helper("report", false).CombinedOutput()
	require.NoError(t, err, string(other))
	require.DirExists(t, dir)

	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()
	require.DirExists(t, dir, "a killed run cannot clean up after itself")
	sweep(tmpBase, os.Getuid())
	assert.NoDirExists(t, dir)
}

// deadPID is the pid of a process that has exited.
func deadPID(t *testing.T) int {
	cmd := exec.Command("true")
	require.NoError(t, cmd.Run())
	return cmd.Process.Pid
}

func TestSweep(t *testing.T) {
	dead := deadPID(t)
	for _, tt := range []struct {
		name  string
		make  func(t *testing.T, base string) string
		uid   int
		swept bool
	}{
		{name: "a dead run", make: mkdir(fmt.Sprintf("dmt-%d-aaaa", dead)), swept: true},
		{name: "a dead run with a folder it cannot write to", swept: true, make: func(t *testing.T, base string) string {
			dir := mkdir(fmt.Sprintf("dmt-%d-aaaa", dead))(t, base)
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "ro", "in"), 0o700))
			require.NoError(t, os.Chmod(filepath.Join(dir, "ro"), 0o500))
			return dir
		}},
		{name: "a running process", make: mkdir(fmt.Sprintf("dmt-%d-aaaa", os.Getpid()))},
		{name: "a run in another pid namespace, which holds its lock", make: func(t *testing.T, base string) string {
			dir := mkdir(fmt.Sprintf("dmt-%d-aaaa", dead))(t, base)
			f, err := os.Open(dir)
			require.NoError(t, err)
			t.Cleanup(func() { f.Close() })
			require.NoError(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX))
			return dir
		}},
		{name: "another user's", uid: 1, make: mkdir(fmt.Sprintf("dmt-%d-aaaa", dead))},
		{name: "another name", make: mkdir(fmt.Sprintf("dmx-%d-aaaa", dead))},
		{name: "no pid in the name", make: mkdir("dmt-notes-aaaa")},
		{name: "a folder of notes", make: mkdir(fmt.Sprintf("dmt-%d-notes", dead))},
		{name: "a folder named for a number", make: mkdir(fmt.Sprintf("dmt-%d", dead))},
		{name: "a longer name", make: mkdir(fmt.Sprintf("dmt-%d-aaaa-old", dead))},
		{name: "a file", make: func(t *testing.T, base string) string {
			path := filepath.Join(base, fmt.Sprintf("dmt-%d-aaaa", dead))
			require.NoError(t, os.WriteFile(path, nil, 0o600))
			return path
		}},
		{name: "a link to a folder", make: func(t *testing.T, base string) string {
			path := filepath.Join(base, fmt.Sprintf("dmt-%d-aaaa", dead))
			require.NoError(t, os.Symlink(t.TempDir(), path))
			return path
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			path := tt.make(t, base)
			sweep(base, os.Getuid()+tt.uid)
			_, err := os.Lstat(path)
			assert.Equal(t, tt.swept, os.IsNotExist(err), "swept")
		})
	}
}

func mkdir(name string) func(*testing.T, string) string {
	return func(t *testing.T, base string) string {
		dir := filepath.Join(base, name)
		require.NoError(t, os.Mkdir(dir, 0o700))
		return dir
	}
}
