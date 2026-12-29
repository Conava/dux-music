package browsersession

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

// This file is about a browser window with a profile of the app's own, which
// a sign-in happens in: which browsers can open one, with what command, and
// whether one is still open.

// Build is one supported browser installed one way.
type Build struct {
	Browser string
	// Source is "system", "flathub" or "snap".
	Source string
	// Default marks the build the system opens https links with.
	Default bool
	// program is what starts it: a program name or path, or a Flatpak app id.
	program string
}

type launcher struct {
	browser string
	// programs are the distribution builds' names, the usual one first; none for
	// a browser that only has its own name on Flathub.
	programs []string
	// snap is the name of its Snap, "" for none.
	snap string
}

var launchers = []launcher{
	{browser: "firefox", programs: []string{"firefox", "firefox-esr", "firefox-developer-edition", "firefox-devedition", "firefox-beta", "firefox-nightly"}, snap: "firefox"},
	{browser: "zen", programs: []string{"zen-browser", "zen"}},
	{browser: "librewolf", programs: []string{"librewolf"}},
	{browser: "floorp", programs: []string{"floorp"}},
	{browser: "waterfox", programs: []string{"waterfox"}},
	{browser: "chromium", programs: []string{"chromium", "chromium-browser"}, snap: "chromium"},
	// Distribution packages of it go by Chromium's names.
	{browser: "ungoogled-chromium"},
	{browser: "chrome", programs: []string{"google-chrome-stable", "google-chrome"}},
	{browser: "brave", programs: []string{"brave-browser", "brave"}, snap: "brave"},
	{browser: "brave-origin", programs: []string{"brave-origin"}},
	{browser: "edge", programs: []string{"microsoft-edge-stable", "microsoft-edge"}},
	{browser: "vivaldi", programs: []string{"vivaldi-stable", "vivaldi"}},
	{browser: "opera", programs: []string{"opera"}, snap: "opera"},
	{browser: "opera-gx", programs: []string{"opera-gx"}, snap: "opera-gx"},
	{browser: "helium", programs: []string{"helium", "helium-browser"}},
}

// flathubApp is the app id of a browser's Flathub build, "" for none, taken
// from where its install keeps profiles.
func flathubApp(browser string) string {
	for _, in := range installs {
		if in.Browser != browser || in.Source != "flathub" {
			continue
		}
		rest := strings.TrimPrefix(in.Folders[0], "~/.var/app/")
		id, _, _ := strings.Cut(rest, "/")
		return id
	}
	return ""
}

func chromiumBrowser(browser string) bool {
	_, ok := chromiumApplications[browser]
	return ok
}

// installedBuilds lists the browsers a window can be opened with.
func installedBuilds(env Env) []Build {
	var out []Build
	for _, l := range launchers {
		// A distribution's program beside a Snap is often only a wrapper for
		// it, which couldn't write to a hidden folder; the Snap stands for both.
		if path := snapProgram(env, l.snap); path != "" {
			out = append(out, Build{Browser: l.browser, Source: "snap", program: path})
			l.programs = nil
		}
		if env.LookPath == nil {
			continue
		}
		for _, name := range l.programs {
			if path, err := env.LookPath(name); err == nil {
				out = append(out, Build{Browser: l.browser, Source: "system", program: path})
				break
			}
		}
		id := flathubApp(l.browser)
		if _, err := env.LookPath("flatpak"); err != nil || id == "" {
			continue
		}
		for _, root := range []string{filepath.Join(env.DataHome, "flatpak"), env.FlatpakSystemDir} {
			if _, err := os.Stat(filepath.Join(root, "app", id)); err == nil {
				out = append(out, Build{Browser: l.browser, Source: "flathub", program: id})
				break
			}
		}
	}
	return out
}

// snapProgram is what starts a Snap, "" when it isn't installed. Distributions
// mount them in one of two places.
func snapProgram(env Env, name string) string {
	for _, dir := range env.SnapDirs {
		if name == "" {
			break
		}
		path := filepath.Join(dir, "bin", name)
		if _, err := os.Lstat(path); err == nil {
			return path
		}
	}
	return ""
}

// SignInBuild is the browser a sign-in window opens in: the default browser
// installed the way the system opens links with it, else the first installed.
func SignInBuild(env Env) (Build, bool) {
	all := installedBuilds(env)
	if len(all) == 0 {
		return Build{}, false
	}
	browser, source := defaultBuild(env)
	best := slices.IndexFunc(all, func(b Build) bool { return b.Browser == browser && b.Source == source })
	if best < 0 {
		best = slices.IndexFunc(all, func(b Build) bool { return b.Browser == browser })
	}
	if best < 0 {
		return all[0], true
	}
	return all[best], true
}

// ManualBuilds lists the builds a command can be given for without seeing what
// is installed, as inside Flatpak. A Snap can't write to the app's folder.
func ManualBuilds(env Env) []Build {
	browser, source := defaultBuild(env)
	var out []Build
	for _, l := range launchers {
		if len(l.programs) > 0 {
			out = append(out, Build{Browser: l.browser, Source: "system", program: l.programs[0]})
		}
		if id := flathubApp(l.browser); id != "" {
			out = append(out, Build{Browser: l.browser, Source: "flathub", program: id})
		}
	}
	for i := range out {
		out[i].Default = out[i].Browser == browser && out[i].Source == source
	}
	return out
}

// Command is the argv that opens a window with the profile in dir. A Firefox
// takes url from the profile (NewProfile): one handed over as an argument
// gets a second window in Zen.
// Never add remote debugging or automation flags: Google refuses sign-ins
// from such browsers.
func (b Build) Command(dir, url string) []string {
	args := []string{"--no-remote", "--profile", dir}
	if chromiumBrowser(b.Browser) {
		// The basic store's key is fixed, so reading the cookies needs no keyring.
		args = []string{"--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--password-store=basic", url}
	}
	if b.Source != "flathub" {
		return append([]string{b.program}, args...)
	}
	// ':' separates the access mode in Flatpak's syntax.
	grant := "--filesystem=" + strings.ReplaceAll(dir, ":", `\:`) + ":create"
	return append([]string{"flatpak", "run", grant, b.program}, args...)
}

// ShellLine writes argv as one line that bash, zsh and fish read back alike.
func ShellLine(argv []string) (string, error) {
	words := make([]string, len(argv))
	for i, arg := range argv {
		if strings.ContainsFunc(arg, unicode.IsControl) {
			return "", errors.New("the command holds a control character")
		}
		words[i] = shellWord(arg)
	}
	return strings.Join(words, " "), nil
}

func shellWord(s string) string {
	plain := func(r rune) bool {
		return r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_./:=", r))
	}
	if s == "" {
		return "''"
	}
	// zsh expands a word that starts with '='.
	if s[0] != '=' && !strings.ContainsFunc(s, func(r rune) bool { return !plain(r) }) {
		return s
	}
	// fish reads \' and \\ inside single quotes, the others don't, so both
	// characters go outside the quotes.
	var out strings.Builder
	for s != "" {
		i := strings.IndexAny(s, `'\`)
		if i < 0 {
			i = len(s)
		}
		if i > 0 {
			out.WriteString("'" + s[:i] + "'")
		}
		if i == len(s) {
			break
		}
		out.WriteString(`\` + s[i:i+1])
		s = s[i+1:]
	}
	return out.String()
}

// snapRoot is where a Snap's sign-in profiles go: it can't write to hidden
// folders in the home directory, only to its own one.
func snapRoot(env Env, name string) string {
	return filepath.Join(env.Home, "snap", name, "common", "dmusic-signin")
}

// ProfileRoot is the folder a build's sign-in profiles are made in; dir is the
// app's own.
func ProfileRoot(env Env, b Build, dir string) string {
	if b.Source == "snap" {
		return snapRoot(env, filepath.Base(b.program))
	}
	return dir
}

// ProfileRoots lists every folder that can hold sign-in profiles.
func ProfileRoots(env Env, dir string) []string {
	roots := []string{dir}
	for _, l := range launchers {
		if l.snap != "" {
			roots = append(roots, snapRoot(env, l.snap))
		}
	}
	return roots
}

const (
	profilePrefix = "profile-"
	markerFile    = "dmusic-signin.json"
)

// profileName is what NewProfile names a folder; nothing else is deleted.
var profileName = regexp.MustCompile("^" + profilePrefix + "[0-9a-f]{16}$")

// marker is what a later daemon needs to know about a profile.
type marker struct {
	Source string `json:"source"`
	Boot   string `json:"boot"`
}

// firefoxPrefs make the sign-in page the one thing a new profile opens (no
// welcome, privacy or what's-new pages), and keep LibreWolf from clearing the
// cookies when the window closes.
const firefoxPrefs = `user_pref("browser.startup.page", 1);
user_pref("browser.startup.homepage", %s);
user_pref("browser.startup.firstrunSkipsHomepage", false);
user_pref("browser.startup.homepage_override.mstone", "ignore");
user_pref("startup.homepage_welcome_url", "");
user_pref("startup.homepage_welcome_url.additional", "");
user_pref("startup.homepage_override_url", "");
user_pref("datareporting.policy.dataSubmissionPolicyBypassNotification", true);
user_pref("browser.sessionstore.resume_from_crash", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("zen.welcome-screen.seen", true);
user_pref("zen.updates.show-update-notification", false);
user_pref("privacy.sanitize.sanitizeOnShutdown", false);
`

func symlinked(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&fs.ModeSymlink != 0
}

// NewProfile makes an empty private profile folder below root. source is the
// Build's, or "" when any browser may use it; url is what a Firefox opens.
func NewProfile(env Env, root, source, url string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	// Profiles are deleted below root, so it must not lead somewhere else.
	if symlinked(root) {
		return "", errors.New("the sign-in folder is a symlink")
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return "", err
	}
	name := make([]byte, 8)
	if _, err := rand.Read(name); err != nil {
		return "", err
	}
	dir := filepath.Join(root, profilePrefix+fmt.Sprintf("%x", name))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.Marshal(marker{Source: source, Boot: env.BootID})
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, markerFile), data, 0o600)
	}
	if err == nil {
		// A Go string literal of a URL is a JavaScript one too.
		err = os.WriteFile(filepath.Join(dir, "user.js"), fmt.Appendf(nil, firefoxPrefs, strconv.Quote(url)), 0o600)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// ProfileDirs lists the sign-in profile folders below root.
func ProfileDirs(root string) []string {
	if symlinked(root) {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && profileName.MatchString(e.Name()) {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

// ProfileInUse reports whether a browser may still run with the profile in
// dir. In doubt it says yes: the folder must not go under a running browser,
// and one in a sandbox shows only through its lock.
func ProfileInUse(env Env, dir string) bool {
	var m marker
	if f, err := os.Open(filepath.Join(dir, markerFile)); err == nil {
		_ = json.NewDecoder(io.LimitReader(f, 4096)).Decode(&m)
		f.Close()
	}
	if m.Boot != "" && env.BootID != "" && m.Boot != env.BootID {
		return false
	}
	return ProfileLocked(dir) || chromiumInUse(env, dir, m.Source)
}

// ProfileLocked asks for the lock Firefox holds on .parentlock. The file and,
// after a crash, the lock link stay behind, so their presence says little.
func ProfileLocked(dir string) bool {
	f, err := os.Open(filepath.Join(dir, ".parentlock"))
	if errors.Is(err, fs.ErrNotExist) {
		_, err = os.Lstat(filepath.Join(dir, "lock"))
		return err == nil
	}
	if err != nil {
		return true
	}
	defer f.Close()
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lock); err != nil {
		return true
	}
	return lock.Type != unix.F_UNLCK
}

// chromiumInUse reads SingletonLock, a link to "host-pid" that stays behind
// after a crash. The pid means something only for a browser that shares this
// process's pid namespace.
func chromiumInUse(env Env, dir, source string) bool {
	target, err := os.Readlink(filepath.Join(dir, "SingletonLock"))
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	if env.Flatpak || (source != "system" && source != "snap") {
		return true
	}
	i := strings.LastIndexByte(target, '-')
	if i < 0 || target[:i] != env.Hostname {
		return true
	}
	pid, err := strconv.Atoi(target[i+1:])
	return err != nil || pid <= 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// WindowProfiles are the profiles browsers have written cookies to in dir, the
// latest written first. In Flatpak the commands of one sign-in share dir, so
// there can be one of each family.
func WindowProfiles(dir string) []Profile {
	id := "signin:" + filepath.Base(dir)
	out := chromiumProfiles("chromium", id, dir)
	p := Profile{ID: id, Name: filepath.Base(dir), Path: dir, Family: "firefox"}
	if fileExists(firefoxFile(p)) {
		out = append(out, p)
	}
	written := func(p Profile) time.Time {
		file := chromiumFile(p)
		if p.Family == "firefox" {
			file = firefoxFile(p)
		}
		sig := sigOf(file)
		if sig.walMod.After(sig.dbMod) {
			return sig.walMod
		}
		return sig.dbMod
	}
	slices.SortStableFunc(out, func(a, b Profile) int { return written(b).Compare(written(a)) })
	return out
}
