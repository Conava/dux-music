package ipc

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-music/core/internal/browsersession"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

const (
	fakeBrowserName  = "zen-browser"
	fakeChromiumName = "chromium"
	fakeLoginURL     = "https://accounts.example.com/login?continue=%2F"
)

// service makes the fake kind's sign-in check fail, and counts the checks.
var service struct {
	failure atomic.Pointer[error]
	asks    atomic.Int32
}

// runFakeBrowser behaves like a browser: it locks its profile, writes cookies
// when the file "do-signin" says which, and exits on "do-close". Given a
// Chromium command it leaves SingletonLock behind, as after a crash.
func runFakeBrowser(args []string) {
	var dir string
	if i := slices.Index(args, "--profile"); i >= 0 {
		dir = args[i+1]
		lock, err := os.OpenFile(filepath.Join(dir, ".parentlock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			os.Exit(1)
		}
		if err := unix.FcntlFlock(lock.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}); err != nil {
			os.Exit(1)
		}
	} else {
		dir, _ = strings.CutPrefix(args[0], "--user-data-dir=")
		_ = os.Symlink("elsewhere-1", filepath.Join(dir, "SingletonLock"))
	}
	_ = os.WriteFile(filepath.Join(dir, "running"), nil, 0o600)
	for range 4000 {
		// Looked at first, so a sign-in asked for before the close is not lost.
		_, closing := os.Stat(filepath.Join(dir, "do-close"))
		// Taken before it is read, so a later one is not deleted unread.
		taken := filepath.Join(dir, "taken")
		if os.Rename(filepath.Join(dir, "do-signin"), taken) == nil {
			header, _ := os.ReadFile(taken)
			writeCookies(dir, string(header))
		}
		if closing == nil {
			_ = os.Remove(filepath.Join(dir, "do-close"))
			_ = os.Remove(filepath.Join(dir, "running"))
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func writeCookies(dir, header string) {
	file := filepath.Join(dir, "cookies.sqlite")
	if header == "garbage" {
		_ = os.WriteFile(file, []byte(strings.Repeat("not a database ", 100)), 0o600)
		return
	}
	final := file
	file += ".new"
	_, err := sqlExec(file, `CREATE TABLE IF NOT EXISTS moz_cookies (host TEXT, name TEXT, value TEXT, path TEXT, expiry INTEGER, isSecure INTEGER, isHttpOnly INTEGER, originAttributes TEXT NOT NULL DEFAULT ''); DELETE FROM moz_cookies`)
	if err != nil {
		os.Exit(1)
	}
	for _, part := range strings.Split(header, "; ") {
		name, value, _ := strings.Cut(part, "=")
		if _, err := sqlExec(file, `INSERT INTO moz_cookies (host, name, value, path, expiry, isSecure, isHttpOnly) VALUES ('.example.com', '`+name+`', '`+value+`', '/', 4000000000, 1, 0)`); err != nil {
			os.Exit(1)
		}
	}
	if os.Rename(file, final) != nil {
		os.Exit(1)
	}
}

type windowRig struct {
	*signInRig
	windows *SignInWindows
	dir     string
	bin     string
}

func newWindowRig(t *testing.T) *windowRig {
	t.Helper()
	rig := newSignInRig(t)
	bin := t.TempDir()
	self, err := os.Executable()
	require.NoError(t, err)
	require.NoError(t, os.Symlink(self, filepath.Join(bin, fakeBrowserName)))
	require.NoError(t, os.Symlink(self, filepath.Join(bin, fakeChromiumName)))
	service.failure.Store(nil)
	t.Cleanup(func() { service.failure.Store(nil) })
	rig.env.LookPath = func(name string) (string, error) {
		if name == fakeBrowserName {
			return filepath.Join(bin, name), nil
		}
		return "", exec.ErrNotFound
	}
	rig.env.SnapDirs = []string{filepath.Join(bin, "snap")}
	rig.env.BootID = "boot"
	dir := filepath.Join(t.TempDir(), "signin")
	w := RegisterSignInWindow(rig.r, rig.deps, func() browsersession.Env { return *rig.env }, func() string { return dir })
	w.every, w.grace = 20*time.Millisecond, 2*time.Second
	t.Cleanup(w.Stop)
	return &windowRig{signInRig: rig, windows: w, dir: dir, bin: bin}
}

type windowState struct {
	State      string `json:"state"`
	WindowOpen bool   `json:"windowOpen"`
	Browser    string `json:"browser"`
	Ticket     string `json:"ticket"`
	Account    string `json:"account"`
	ErrorCode  string `json:"errorCode"`
}

func (rig *windowRig) start(t *testing.T, params map[string]any) string {
	t.Helper()
	if params == nil {
		params = map[string]any{"kind": "fake"}
	}
	return result[map[string]any](t, call(t, rig.r, "libraries.windowSignIn", params))["session"].(string)
}

func (rig *windowRig) state(t *testing.T, session string) windowState {
	t.Helper()
	got := call(t, rig.r, "libraries.windowSignInState", map[string]any{"session": session})
	assert.NotContains(t, got.raw, "secret", "no reply carries a cookie")
	return result[windowState](t, got)
}

func (rig *windowRig) await(t *testing.T, session, state string, open bool) windowState {
	t.Helper()
	var got windowState
	require.Eventually(t, func() bool {
		got = rig.state(t, session)
		return got.State == state && got.WindowOpen == open
	}, 5*time.Second, 10*time.Millisecond, "want %s, open %v", state, open)
	return got
}

// profile is the one sign-in profile, once its browser runs.
func (rig *windowRig) profile(t *testing.T) string {
	t.Helper()
	var dir string
	require.Eventually(t, func() bool {
		for _, d := range browsersession.ProfileDirs(rig.dir) {
			if _, err := os.Stat(filepath.Join(d, "running")); err == nil {
				dir = d
				return true
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "no browser runs")
	return dir
}

func (rig *windowRig) noProfiles(t *testing.T) {
	t.Helper()
	assert.Eventually(t, func() bool { return len(browsersession.ProfileDirs(rig.dir)) == 0 }, 5*time.Second, 5*time.Millisecond, "the profile holds a login and must go")
}

func control(t *testing.T, dir, name, content string) {
	t.Helper()
	tmp := filepath.Join(dir, "tmp-"+name)
	require.NoError(t, os.WriteFile(tmp, []byte(content), 0o600))
	require.NoError(t, os.Rename(tmp, filepath.Join(dir, name)))
}

const windowLogin = "SID=secret-win-1; SAPISID=secret-sapi-1"

func TestAWindowSignInEndsInASessionWithNoBrowserProfile(t *testing.T) {
	rig := newWindowRig(t)
	imp := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "browser": "firefox:in.default"}))
	linked := result[source.Library](t, call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "", "session": imp["ticket"]}))
	require.Equal(t, "firefox:in.default", linked.Config[source.ConfigBrowserProfile])

	session := rig.start(t, map[string]any{"kind": "fake", "library": linked.ID})
	dir := rig.profile(t)
	assert.Equal(t, windowState{State: "waiting", WindowOpen: true, Browser: "zen"}, rig.state(t, session))
	prefs, err := os.ReadFile(filepath.Join(dir, "user.js"))
	require.NoError(t, err)
	assert.Contains(t, string(prefs), `"browser.startup.homepage", "`+fakeLoginURL+`"`, "the window opens the login itself")

	const bad = "SID=bad; SAPISID=secret-sapi-1"
	control(t, dir, "do-signin", bad)
	require.Eventually(t, func() bool { return refused.has("fake\x00signin:"+filepath.Base(dir), bad) }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, "waiting", rig.state(t, session).State, "a session the service refuses is waited out")

	control(t, dir, "do-signin", windowLogin)
	signed := rig.await(t, session, "signedIn", true)
	assert.Equal(t, "acct-1", signed.Account)
	assert.DirExists(t, dir, "not deleted under a running browser")

	updated := result[source.Library](t, call(t, rig.r, "libraries.update", map[string]any{"library": linked.ID, "session": signed.Ticket}))
	assert.NotContains(t, updated.Config, source.ConfigBrowserProfile, "renewal would go back to the shared session")
	assert.Contains(t, rig.secrets.m[linked.ID][source.SecretCookies], "SID=secret-win-1")
	assert.Equal(t, "https://music.example.com", updated.Config["url"], "the service's address, not the login's")

	control(t, dir, "do-close", "")
	rig.await(t, session, "signedIn", false)
	rig.noProfiles(t)
}

func TestWindowSignInEndings(t *testing.T) {
	for name, tc := range map[string]struct {
		lifetime time.Duration
		act      func(t *testing.T, dir string)
		want     string
	}{
		"closed without signing in": {act: func(t *testing.T, dir string) { control(t, dir, "do-close", "") }, want: "closed"},
		"signed in and closed at once": {act: func(t *testing.T, dir string) {
			control(t, dir, "do-signin", windowLogin)
			control(t, dir, "do-close", "")
		}, want: "signedIn"},
		"timed out": {lifetime: 500 * time.Millisecond, act: func(*testing.T, string) {}, want: "timedOut"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newWindowRig(t)
			if tc.lifetime > 0 {
				rig.windows.lifetime = tc.lifetime
			}
			session := rig.start(t, nil)
			tc.act(t, rig.profile(t))
			rig.await(t, session, tc.want, false)
			rig.noProfiles(t)
		})
	}
}

func TestCancellingClosesTheWindowAndForgetsTheSession(t *testing.T) {
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	control(t, rig.profile(t), "do-signin", windowLogin)
	signed := rig.await(t, session, "signedIn", true)

	result[map[string]bool](t, call(t, rig.r, "libraries.windowSignInCancel", map[string]any{"session": session}))
	rig.noProfiles(t)
	assert.Equal(t, "sessionNotFound", call(t, rig.r, "libraries.windowSignInState", map[string]any{"session": session}).Code)
	assert.Equal(t, "sessionNotFound", call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "session": signed.Ticket}).Code)
}

func TestASecondWindowSignInClosesTheFirst(t *testing.T) {
	rig := newWindowRig(t)
	rig.start(t, nil)
	first := rig.profile(t)
	second := rig.start(t, nil)
	assert.Eventually(t, func() bool { _, err := os.Stat(first); return os.IsNotExist(err) }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, "waiting", rig.state(t, second).State)
}

func TestStoppingTheDaemonClosesTheWindow(t *testing.T) {
	rig := newWindowRig(t)
	rig.start(t, nil)
	rig.profile(t)
	rig.windows.Stop()
	assert.Empty(t, browsersession.ProfileDirs(rig.dir))
}

// Inside Flatpak the app starts nothing: the user runs the command, and only
// the profile's lock shows the browser.
func TestInFlatpakTheUsersCommandOpensTheWindow(t *testing.T) {
	rig := newWindowRig(t)
	rig.env.Flatpak = true
	got := result[struct {
		Session  string `json:"session"`
		Commands []struct {
			Browser, Source, Command string
			Default                  bool
		} `json:"commands"`
	}](t, call(t, rig.r, "libraries.windowSignIn", map[string]any{"kind": "fake"}))
	require.Len(t, got.Commands, 22)
	i := slices.IndexFunc(got.Commands, func(c struct {
		Browser, Source, Command string
		Default                  bool
	}) bool {
		return c.Browser == "zen" && c.Source == "system"
	})
	line := got.Commands[i].Command
	for _, c := range got.Commands {
		if c.Browser == "chromium" {
			assert.Contains(t, c.Command, fakeLoginURL)
		}
	}
	assert.Equal(t, windowState{State: "waiting"}, rig.state(t, got.Session))

	run := func() (dir string) {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Env = []string{"PATH=" + rig.bin}
		require.NoError(t, cmd.Start())
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
		return rig.profile(t)
	}
	dir := run()
	rig.await(t, got.Session, "waiting", true)
	control(t, dir, "do-close", "")
	rig.await(t, got.Session, "waiting", false)
	assert.DirExists(t, dir, "the command can be run again")

	run()
	control(t, dir, "do-signin", windowLogin)
	rig.await(t, got.Session, "signedIn", true)

	result[map[string]bool](t, call(t, rig.r, "libraries.windowSignInCancel", map[string]any{"session": got.Session}))
	time.Sleep(150 * time.Millisecond)
	assert.DirExists(t, dir, "that browser isn't the app's to close, so its profile stays while it runs")
	control(t, dir, "do-close", "")
	rig.noProfiles(t)

	// The command stays in the terminal's history; it must not make the profile again.
	require.Eventually(t, func() bool { st, err := os.Stat(dir); return err == nil && st.Mode().IsRegular() }, 5*time.Second, 5*time.Millisecond)
	again := exec.Command("/bin/sh", "-c", line)
	again.Env = []string{"PATH=" + rig.bin}
	assert.Error(t, again.Run())
	assert.Empty(t, browsersession.ProfileDirs(rig.dir))
}

// The commands of one sign-in share a folder: what a first browser left there
// must not hide a login made with another.
func TestInFlatpakALoginInAnotherBrowserIsSeen(t *testing.T) {
	rig := newWindowRig(t)
	rig.env.Flatpak = true
	session := rig.start(t, nil)
	var dir string
	require.Eventually(t, func() bool {
		dirs := browsersession.ProfileDirs(rig.dir)
		if len(dirs) == 1 {
			dir = dirs[0]
		}
		return dir != ""
	}, 5*time.Second, 5*time.Millisecond)

	// A Firefox that was closed signed out, then a Chromium that signed in.
	writeCookies(dir, "UNRELATED=x")
	chromium := filepath.Join(dir, "Default")
	require.NoError(t, os.MkdirAll(chromium, 0o700))
	_, err := sqlExec(filepath.Join(chromium, "Cookies"), `CREATE TABLE cookies (host_key TEXT, name TEXT, value TEXT, encrypted_value BLOB, path TEXT, expires_utc INTEGER, is_secure INTEGER, is_httponly INTEGER);
		INSERT INTO cookies VALUES ('.example.com', 'SID', 'secret-win-1', x'', '/', 0, 1, 0), ('.example.com', 'SAPISID', 'secret-sapi-1', x'', '/', 0, 1, 0)`)
	require.NoError(t, err)

	assert.Equal(t, "acct-1", rig.await(t, session, "signedIn", false).Account)
}

// Nothing read from a sign-in profile is remembered once it is deleted.
func TestADeletedProfileLeavesNoRefusalBehind(t *testing.T) {
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	dir := rig.profile(t)
	const bad = "SID=bad; SAPISID=secret-sapi-1"
	key := "fake\x00signin:" + filepath.Base(dir)
	control(t, dir, "do-signin", bad)
	require.Eventually(t, func() bool { return refused.has(key, bad) }, 5*time.Second, 5*time.Millisecond)

	result[map[string]bool](t, call(t, rig.r, "libraries.windowSignInCancel", map[string]any{"session": session}))
	rig.noProfiles(t)
	assert.Eventually(t, func() bool { return !refused.has(key, bad) }, 5*time.Second, 5*time.Millisecond)
}

func TestLeftOverProfilesGoAtTheNextStart(t *testing.T) {
	rig := newWindowRig(t)
	leftover := func(root string) string {
		dir, err := browsersession.NewProfile(*rig.env, root, "system", "")
		require.NoError(t, err)
		return dir
	}
	idle := leftover(rig.dir)
	snap := leftover(filepath.Join(rig.env.Home, "snap", "firefox", "common", "dmusic-signin"))
	open := leftover(rig.dir)
	cmd := exec.Command(filepath.Join(rig.bin, fakeBrowserName), "--profile", open)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	rig.profile(t)
	other := filepath.Join(rig.dir, "not-a-profile")
	require.NoError(t, os.Mkdir(other, 0o700))

	rig.windows.Start()
	assert.Eventually(t, func() bool { return !exists(idle) && !exists(snap) }, 5*time.Second, 5*time.Millisecond)
	assert.DirExists(t, open, "its browser still runs")
	control(t, open, "do-close", "")
	rig.noProfiles(t)
	assert.DirExists(t, other)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestWindowSignInWithoutASupportedBrowser(t *testing.T) {
	rig := newWindowRig(t)
	ask := func() map[string]any {
		return result[map[string]any](t, call(t, rig.r, "libraries.windowSignInBrowser", nil))
	}
	assert.Equal(t, map[string]any{"browser": "zen", "flatpak": false}, ask())

	rig.env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	assert.Equal(t, map[string]any{"browser": "", "flatpak": false}, ask())
	assert.Equal(t, "noBrowser", call(t, rig.r, "libraries.windowSignIn", map[string]any{"kind": "fake"}).Code)
	assert.Equal(t, "", call(t, rig.r, "libraries.windowSignIn", map[string]any{"kind": "nope"}).Code)
	assert.Empty(t, browsersession.ProfileDirs(rig.dir))
	assert.Empty(t, result[[]library.Info](t, call(t, rig.r, "libraries.list", nil)))
}

func TestAProfileThatCannotBeDeletedIsTriedUntilItGoes(t *testing.T) {
	testenv.NeedsPermissions(t)
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	dir := rig.profile(t)
	stuck := filepath.Join(dir, "stuck")
	require.NoError(t, os.Mkdir(stuck, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(stuck, "file"), nil, 0o600))
	require.NoError(t, os.Chmod(stuck, 0o500))
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })

	control(t, dir, "do-close", "")
	rig.await(t, session, "closed", false)
	time.Sleep(100 * time.Millisecond)
	require.DirExists(t, stuck)
	require.NoError(t, os.Chmod(stuck, 0o700))
	rig.noProfiles(t)
}

// Once the browser's process group is empty its id may belong to anyone.
func TestAnEmptiedProcessGroupIsNeverSignalled(t *testing.T) {
	rig := newWindowRig(t)
	var signalled atomic.Int32
	rig.windows.every = time.Hour
	rig.windows.kill = func(pid int, sig syscall.Signal) error {
		if sig != 0 {
			signalled.Add(1)
		}
		return syscall.Kill(pid, sig)
	}
	session := rig.start(t, nil)
	dir := rig.profile(t)
	rig.windows.mu.Lock()
	proc := rig.windows.cur.proc
	rig.windows.mu.Unlock()
	control(t, dir, "do-close", "")
	require.Eventually(t, func() bool { return !proc.alive() }, 5*time.Second, 5*time.Millisecond)

	// Something else still holds the profile.
	f, err := os.OpenFile(filepath.Join(dir, ".parentlock"), os.O_RDWR, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	require.NoError(t, unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}))

	result[map[string]bool](t, call(t, rig.r, "libraries.windowSignInCancel", map[string]any{"session": session}))
	require.Eventually(t, func() bool {
		rig.windows.mu.Lock()
		defer rig.windows.mu.Unlock()
		return len(rig.windows.leftover) == 1
	}, 5*time.Second, 5*time.Millisecond)
	assert.Zero(t, signalled.Load())
	assert.DirExists(t, dir)
}

// A Chromium that crashed or was killed leaves its lock. For a browser the app
// started, the empty process group says it is gone.
func TestAStaleLockOfTheAppsOwnBrowserDoesNotKeepTheProfile(t *testing.T) {
	rig := newWindowRig(t)
	rig.env.LookPath = func(name string) (string, error) {
		if name == fakeChromiumName {
			return filepath.Join(rig.bin, name), nil
		}
		return "", exec.ErrNotFound
	}
	session := rig.start(t, nil)
	control(t, rig.profile(t), "do-close", "")
	rig.await(t, session, "closed", false)
	rig.noProfiles(t)
}

// A login must survive a service that can't answer, without being asked every
// poll.
func TestAServiceThatFailsIsAskedAgainLater(t *testing.T) {
	for name, failure := range map[string]error{
		"rate limited": source.ErrRateLimited,
		"server error": errors.New("500 internal server error"),
		"unreachable":  &net.OpError{Op: "dial", Err: errors.New("network unreachable")},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newWindowRig(t)
			session := rig.start(t, nil)
			dir := rig.profile(t)
			service.failure.Store(&failure)
			service.asks.Store(0)
			control(t, dir, "do-signin", windowLogin)
			control(t, dir, "do-close", "")
			rig.await(t, session, "waiting", false)
			time.Sleep(600 * time.Millisecond)
			assert.LessOrEqual(t, service.asks.Load(), int32(8), "the delay grows")
			assert.DirExists(t, dir)

			service.failure.Store(nil)
			assert.Equal(t, "acct-1", rig.await(t, session, "signedIn", false).Account)
			rig.noProfiles(t)
		})
	}
}

func TestCookiesThatCannotBeReadEndTheSignIn(t *testing.T) {
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	control(t, rig.profile(t), "do-signin", "garbage")
	got := rig.await(t, session, "failed", false)
	assert.Equal(t, "browserUnreadable", got.ErrorCode)
	rig.noProfiles(t)
}

func TestATicketThatIsGoneIsNoLongerAnswered(t *testing.T) {
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	control(t, rig.profile(t), "do-signin", windowLogin)
	signed := rig.await(t, session, "signedIn", true)
	sessions.drop(signed.Ticket)
	assert.Empty(t, rig.state(t, session).Ticket)
}

func TestReplacingAWindowDropsItsTicket(t *testing.T) {
	rig := newWindowRig(t)
	session := rig.start(t, nil)
	control(t, rig.profile(t), "do-signin", windowLogin)
	signed := rig.await(t, session, "signedIn", true)
	rig.start(t, nil)
	assert.Equal(t, "sessionNotFound", call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "session": signed.Ticket}).Code)
}
