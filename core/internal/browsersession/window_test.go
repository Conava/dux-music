package browsersession

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// windowEnv is a machine with the named programs on PATH.
func windowEnv(t *testing.T, programs ...string) Env {
	e := testEnv(t)
	bin := t.TempDir()
	e.LookPath = func(name string) (string, error) {
		if slices.Contains(programs, name) {
			return filepath.Join(bin, name), nil
		}
		return "", exec.ErrNotFound
	}
	e.SnapDirs = []string{filepath.Join(t.TempDir(), "snap"), filepath.Join(t.TempDir(), "snapd")}
	e.FlatpakSystemDir = filepath.Join(t.TempDir(), "flatpak")
	e.Hostname = "box"
	e.BootID = "boot-1"
	return e
}

func builds(list []Build) []string {
	var out []string
	for _, b := range list {
		out = append(out, b.Browser+"/"+b.Source)
	}
	return out
}

func TestTheSignInBrowserIsTheDefaultOneThatIsInstalled(t *testing.T) {
	for name, tc := range map[string]struct {
		programs []string
		flathub  []string
		snaps    []string
		handler  string
		want     string
	}{
		"the default one":                      {programs: []string{"firefox", "zen-browser"}, handler: "zen.desktop", want: "zen/system"},
		"the default one's flathub build":      {programs: []string{"firefox", "flatpak"}, flathub: []string{"org.mozilla.firefox"}, handler: "org.mozilla.firefox.desktop", want: "firefox/flathub"},
		"the default one's distribution build": {programs: []string{"firefox", "flatpak"}, flathub: []string{"org.mozilla.firefox"}, handler: "firefox.desktop", want: "firefox/system"},
		"a snap over the wrapper beside it":    {programs: []string{"firefox"}, snaps: []string{"firefox"}, handler: "firefox_firefox.desktop", want: "firefox/snap"},
		"a snap mounted below /var/lib":        {snaps: []string{"../snapd/firefox"}, want: "firefox/snap"},
		"developer edition":                    {programs: []string{"chromium", "firefox-developer-edition"}, handler: "firefox-developer-edition.desktop", want: "firefox/system"},
		"nightly alone":                        {programs: []string{"firefox-nightly"}, want: "firefox/system"},
		"ungoogled from flathub":               {programs: []string{"firefox", "flatpak"}, flathub: []string{"io.github.ungoogled_software.ungoogled_chromium"}, handler: "io.github.ungoogled_software.ungoogled_chromium.desktop", want: "ungoogled-chromium/flathub"},
		"opera gx beside opera":                {programs: []string{"opera", "opera-gx"}, handler: "opera-gx.desktop", want: "opera-gx/system"},
		"opera gx as a snap":                   {programs: []string{"firefox"}, snaps: []string{"opera-gx"}, handler: "opera-gx_opera-gx.desktop", want: "opera-gx/snap"},
		"helium under its upstream name":       {programs: []string{"firefox", "helium"}, handler: "helium.desktop", want: "helium/system"},
		"helium under its AUR name":            {programs: []string{"firefox", "helium-browser"}, handler: "net.imput.helium.desktop", want: "helium/system"},
		"brave origin beside brave":            {programs: []string{"brave", "brave-origin"}, handler: "brave-origin.desktop", want: "brave-origin/system"},
		"another one when it isn't supported":  {programs: []string{"chromium"}, handler: "org.gnome.Epiphany.desktop", want: "chromium/system"},
		"a flathub one without flatpak":        {flathub: []string{"org.mozilla.firefox"}},
		"none":                                 {},
	} {
		t.Run(name, func(t *testing.T) {
			e := windowEnv(t, tc.programs...)
			for _, id := range tc.flathub {
				require.NoError(t, os.MkdirAll(filepath.Join(e.FlatpakSystemDir, "app", id), 0o755))
			}
			for _, s := range tc.snaps {
				dir := e.SnapDirs[0]
				if name, second := strings.CutPrefix(s, "../snapd/"); second {
					dir, s = e.SnapDirs[1], name
				}
				write(t, filepath.Join(dir, "bin", s), "")
			}
			if tc.handler != "" {
				write(t, filepath.Join(e.ConfigHome, "mimeapps.list"), "[Default Applications]\nx-scheme-handler/https="+tc.handler+"\n")
			}
			b, ok := SignInBuild(e)
			got := ""
			if ok {
				got = b.Browser + "/" + b.Source
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// Inside Flatpak the host's programs can't be seen, so every build the app's
// folder can be handed to is offered. A snap can't write there.
func TestManualBuildsOfferEveryDistributionAndFlathubBrowser(t *testing.T) {
	e := windowEnv(t)
	got := builds(ManualBuilds(e))
	require.Len(t, got, 27)
	assert.Equal(t, []string{"firefox/system", "firefox/flathub", "zen/system", "zen/flathub", "librewolf/system"}, got[:5])
	assert.NotContains(t, strings.Join(got, " "), "snap")
	assert.Contains(t, got, "ungoogled-chromium/flathub")
	assert.NotContains(t, got, "ungoogled-chromium/system", "it has no program of its own")
}

func TestWindowCommands(t *testing.T) {
	all := map[string]Build{}
	for _, b := range ManualBuilds(windowEnv(t)) {
		all[b.Browser+"/"+b.Source] = b
	}
	const dir, url = "/home/a b/dir", "https://music.example.com"
	for build, want := range map[string][]string{
		"zen/system":          {"zen-browser", "--no-remote", "--profile", dir},
		"zen/flathub":         {"flatpak", "run", "--filesystem=" + dir + ":create", "app.zen_browser.zen", "--no-remote", "--profile", dir},
		"chrome/system":       {"google-chrome-stable", "--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--password-store=basic", url},
		"helium/system":       {"helium", "--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--password-store=basic", url},
		"brave-origin/system": {"brave-origin", "--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--password-store=basic", url},
		"chrome/flathub":      {"flatpak", "run", "--filesystem=" + dir + ":create", "com.google.Chrome", "--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--password-store=basic", url},
	} {
		assert.Equal(t, want, all[build].Command(dir, url), build)
	}
}

// The command is pasted by hand: every shell must read back the same arguments.
func TestShellLineReadsBackInEveryShell(t *testing.T) {
	argv := []string{"--profile", "/home/a b/it's", `back\slash\`, "$HOME", "~/x", "=eq", "a&b;c|d", "*?[", "#x", "!x", "", "--filesystem=/h/u:create", "https://x.example/?a=1&b=%20"}
	line, err := ShellLine(argv)
	require.NoError(t, err)
	assert.NotContains(t, line, "\n")
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " isn't installed")
			}
			cmd := exec.Command(path, "-c", `printf '%s\n' `+line)
			cmd.Env = []string{"HOME=" + t.TempDir()}
			out, err := cmd.Output()
			require.NoError(t, err)
			assert.Equal(t, strings.Join(argv, "\n")+"\n", string(out))
		})
	}
	_, err = ShellLine([]string{"a\nb"})
	assert.Error(t, err, "a line break would split the command")
}

func TestProfileRoots(t *testing.T) {
	e := windowEnv(t, "firefox")
	snapRoot := filepath.Join(e.Home, "snap/firefox/common/dmusic-signin")
	got := ProfileRoots(e, "/data/signin")
	assert.Equal(t, "/data/signin", got[0])
	assert.Contains(t, got, snapRoot)

	system, ok := SignInBuild(e)
	require.True(t, ok)
	assert.Equal(t, "/data/signin", ProfileRoot(e, system, "/data/signin"))
	write(t, filepath.Join(e.SnapDirs[0], "bin", "firefox"), "")
	snap, ok := SignInBuild(e)
	require.True(t, ok)
	assert.Equal(t, snapRoot, ProfileRoot(e, snap, "/data/signin"), "a snap can't write to hidden folders")
}

func TestNewProfileIsPrivateAndStartsOnTheSignInPageAlone(t *testing.T) {
	e := windowEnv(t)
	root := filepath.Join(t.TempDir(), "signin")
	dir, err := NewProfile(e, root, "system", "https://x.example/?a=%2F")
	require.NoError(t, err)
	assert.Equal(t, root, filepath.Dir(dir))
	for _, d := range []string{root, dir} {
		st, err := os.Stat(d)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), st.Mode().Perm(), d)
	}
	prefs, err := os.ReadFile(filepath.Join(dir, "user.js"))
	require.NoError(t, err)
	for _, p := range []string{`"browser.aboutwelcome.enabled", false`, `"browser.shell.checkDefaultBrowser", false`, `"zen.welcome-screen.seen", true`, `"privacy.sanitize.sanitizeOnShutdown", false`,
		`"browser.startup.page", 1`, `"browser.startup.homepage", "https://x.example/?a=%2F"`, `"browser.startup.firstrunSkipsHomepage", false`,
		`"browser.startup.homepage_override.mstone", "ignore"`, `"startup.homepage_welcome_url", ""`, `"startup.homepage_welcome_url.additional", ""`,
		`"startup.homepage_override_url", ""`, `"zen.updates.show-update-notification", false`} {
		assert.Contains(t, string(prefs), p)
	}
	other, err := NewProfile(e, root, "system", "https://x.example/?a=%2F")
	require.NoError(t, err)
	assert.NotEqual(t, dir, other)
}

// lockHeld locks a file as a running Firefox does, until the test ends.
func lockHeld(t *testing.T, path string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	// An open file description lock conflicts with a query from this same process.
	require.NoError(t, unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}))
}

func deadPID(t *testing.T) int {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	require.NoError(t, cmd.Run())
	return cmd.Process.Pid
}

func TestProfileInUse(t *testing.T) {
	lockLink := func(t *testing.T, dir, name, target string) {
		require.NoError(t, os.Symlink(target, filepath.Join(dir, name)))
	}
	singleton := func(t *testing.T, dir, host string, pid int) {
		lockLink(t, dir, "SingletonLock", host+"-"+strconv.Itoa(pid))
	}
	for name, tc := range map[string]struct {
		source  string
		flatpak bool
		reboot  bool
		setup   func(t *testing.T, dir string)
		want    bool
	}{
		"untouched":       {setup: func(*testing.T, string) {}},
		"firefox running": {setup: func(t *testing.T, dir string) { lockHeld(t, filepath.Join(dir, ".parentlock")) }, want: true},
		"firefox closed":  {setup: func(t *testing.T, dir string) { write(t, filepath.Join(dir, ".parentlock"), "") }},
		"firefox crashed": {setup: func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".parentlock"), "")
			lockLink(t, dir, "lock", "127.0.0.1:+1")
		}},
		"only the lock link":               {setup: func(t *testing.T, dir string) { lockLink(t, dir, "lock", "127.0.0.1:+1") }, want: true},
		"chromium running":                 {source: "system", setup: func(t *testing.T, dir string) { singleton(t, dir, "box", os.Getpid()) }, want: true},
		"chromium crashed":                 {source: "system", setup: func(t *testing.T, dir string) { singleton(t, dir, "box", deadPID(t)) }},
		"chromium of another machine":      {source: "system", setup: func(t *testing.T, dir string) { singleton(t, dir, "other", deadPID(t)) }, want: true},
		"flathub pids mean nothing here":   {source: "flathub", setup: func(t *testing.T, dir string) { singleton(t, dir, "box", deadPID(t)) }, want: true},
		"nor do any inside flatpak":        {source: "system", flatpak: true, setup: func(t *testing.T, dir string) { singleton(t, dir, "box", deadPID(t)) }, want: true},
		"nothing runs on across a restart": {source: "flathub", reboot: true, setup: func(t *testing.T, dir string) { singleton(t, dir, "box", 2) }},
	} {
		t.Run(name, func(t *testing.T) {
			e := windowEnv(t)
			dir, err := NewProfile(e, t.TempDir(), tc.source, "")
			require.NoError(t, err)
			tc.setup(t, dir)
			e.Flatpak = tc.flatpak
			if tc.reboot {
				e.BootID = "boot-2"
			}
			assert.Equal(t, tc.want, ProfileInUse(e, dir))
		})
	}
}

// In Flatpak every command of one sign-in shares a folder, so a second browser
// writes beside what the first left.
func TestWindowProfilesListsEveryBrowsersCookiesNewestFirst(t *testing.T) {
	dir := t.TempDir()
	assert.Empty(t, WindowProfiles(dir), "nothing written yet")

	stamp := func(path string, age time.Duration) {
		write(t, path, "")
		at := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(path, at, at))
	}
	firefox := filepath.Join(dir, "cookies.sqlite")
	chromium := filepath.Join(dir, "Default", "Network", "Cookies")
	stamp(firefox, time.Hour)
	stamp(chromium, time.Minute)

	found := func() (out []string) {
		for _, p := range WindowProfiles(dir) {
			out = append(out, p.Family+" "+p.Path)
		}
		return out
	}
	assert.Equal(t, []string{"chromium " + filepath.Join(dir, "Default"), "firefox " + dir}, found())
	stamp(firefox, 0)
	assert.Equal(t, []string{"firefox " + dir, "chromium " + filepath.Join(dir, "Default")}, found())
}

func TestForgettingAProfileDropsWhatWasReadFromIt(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	read := func(name string) {
		dir := filepath.Join(root, name)
		firefoxDB(t, dir, nil)
		_, err := SessionPresent(context.Background(), Profile{Path: dir, Family: "firefox"}, []string{"youtube.com"}, []string{"SID"}, env)
		require.NoError(t, err)
	}
	read("gone")
	read(filepath.Join("gone", "Default"))
	read("gone-not")

	Forget(filepath.Join(root, "gone"))

	presenceMu.Lock()
	defer presenceMu.Unlock()
	var kept []string
	for key := range presenceCache {
		if rest, ok := strings.CutPrefix(key, root+string(filepath.Separator)); ok {
			kept = append(kept, rest)
		}
	}
	assert.Equal(t, []string{"gone-not\x00youtube.com"}, kept)
}

// Profiles are deleted below a root, so only the app's own folders count.
func TestOnlyProfilesTheAppMadeAreListed(t *testing.T) {
	e := windowEnv(t)
	root := filepath.Join(t.TempDir(), "signin")
	dir, err := NewProfile(e, root, "system", "https://x.example/?a=%2F")
	require.NoError(t, err)
	for _, name := range []string{"profile-mine", "profile-0123456789abcde", "profile-0123456789abcdef.bak", "other"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, name), 0o700))
	}
	assert.Equal(t, []string{dir}, ProfileDirs(root))

	link := filepath.Join(t.TempDir(), "signin")
	require.NoError(t, os.Symlink(root, link))
	assert.Empty(t, ProfileDirs(link))
	_, err = NewProfile(e, link, "system", "")
	assert.Error(t, err)
}
