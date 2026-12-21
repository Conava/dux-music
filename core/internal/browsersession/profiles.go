package browsersession

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Profile is one browser profile that has a cookie database.
type Profile struct {
	// ID is stable across runs: "<browser>:<profile directory>".
	ID      string
	Browser string // zen, firefox, chrome, ...
	Name    string
	Path    string
	Family  string // "firefox" or "chromium"
	// Default marks every profile of the browser the system opens https links with.
	Default bool
}

// Install is where one browser, installed one way, keeps its profiles.
type Install struct {
	Browser string
	// Source is "system", "flathub" or "snap".
	Source string
	// Folders are the profile roots in Flatpak's --filesystem syntax: "~/" is
	// the home directory and "xdg-config/" the config directory.
	Folders []string
	family  string
}

func firefoxInstall(browser, source string, folders ...string) Install {
	return Install{Browser: browser, Source: source, Folders: folders, family: "firefox"}
}

func chromiumInstall(browser, source string, folders ...string) Install {
	return Install{Browser: browser, Source: source, Folders: folders, family: "chromium"}
}

// Firefox 147 and its forks moved new profiles to the XDG config directory; a
// Flatpak's config directory is ~/.var/app/<id>/config.
var installs = []Install{
	firefoxInstall("firefox", "system", "~/.mozilla/firefox", "xdg-config/mozilla/firefox"),
	firefoxInstall("firefox", "flathub", "~/.var/app/org.mozilla.firefox/.mozilla/firefox", "~/.var/app/org.mozilla.firefox/config/mozilla/firefox"),
	firefoxInstall("firefox", "snap", "~/snap/firefox/common/.mozilla/firefox"),
	firefoxInstall("zen", "system", "~/.zen", "xdg-config/zen"),
	firefoxInstall("zen", "flathub", "~/.var/app/app.zen_browser.zen/.zen", "~/.var/app/app.zen_browser.zen/config/zen", "~/.var/app/app.zen_browser.zen/.config/zen"),
	firefoxInstall("librewolf", "system", "~/.librewolf", "xdg-config/librewolf"),
	firefoxInstall("librewolf", "flathub", "~/.var/app/io.gitlab.librewolf-community/.librewolf", "~/.var/app/io.gitlab.librewolf-community/config/librewolf"),
	firefoxInstall("floorp", "system", "~/.floorp", "xdg-config/floorp"),
	firefoxInstall("floorp", "flathub", "~/.var/app/one.ablaze.floorp/.floorp", "~/.var/app/one.ablaze.floorp/config/floorp"),
	firefoxInstall("waterfox", "system", "~/.waterfox", "xdg-config/waterfox"),
	firefoxInstall("waterfox", "flathub", "~/.var/app/net.waterfox.waterfox/.waterfox", "~/.var/app/net.waterfox.waterfox/config/waterfox"),
	chromiumInstall("chromium", "system", "xdg-config/chromium"),
	chromiumInstall("chromium", "flathub", "~/.var/app/org.chromium.Chromium/config/chromium"),
	chromiumInstall("chrome", "system", "xdg-config/google-chrome"),
	chromiumInstall("chrome", "flathub", "~/.var/app/com.google.Chrome/config/google-chrome"),
	chromiumInstall("brave", "system", "xdg-config/BraveSoftware/Brave-Browser"),
	chromiumInstall("brave", "flathub", "~/.var/app/com.brave.Browser/config/BraveSoftware/Brave-Browser"),
	chromiumInstall("edge", "system", "xdg-config/microsoft-edge"),
	chromiumInstall("edge", "flathub", "~/.var/app/com.microsoft.Edge/config/microsoft-edge"),
	chromiumInstall("vivaldi", "system", "xdg-config/vivaldi"),
	chromiumInstall("vivaldi", "flathub", "~/.var/app/com.vivaldi.Vivaldi/config/vivaldi"),
	chromiumInstall("opera", "system", "xdg-config/opera"),
	chromiumInstall("opera", "flathub", "~/.var/app/com.opera.Opera/config/opera"),
}

// Installs lists every place a supported browser keeps its profiles: the
// Firefox family, then Chromium, Chrome, Brave, Edge, Vivaldi and Opera, each
// browser's distribution build first.
func Installs() []Install {
	out := make([]Install, len(installs))
	for i, in := range installs {
		out[i] = in
		out[i].Folders = slices.Clone(in.Folders)
	}
	return out
}

// resolveFolder turns a folder of an Install into a path.
func resolveFolder(env Env, folder string) string {
	if rest, ok := strings.CutPrefix(folder, "xdg-config/"); ok {
		return filepath.Join(env.ConfigHome, rest)
	}
	return filepath.Join(env.Home, strings.TrimPrefix(folder, "~/"))
}

// Profiles lists the profiles found for the supported browsers, the default
// browser's first. Browsers that aren't installed are skipped silently.
func Profiles(env Env) ([]Profile, error) {
	return profilesFor(env, DefaultBrowser(env)), nil
}

func profilesFor(env Env, def string) []Profile {
	var out []Profile
	for _, in := range installs {
		for _, folder := range in.Folders {
			root := resolveFolder(env, folder)
			if in.family == "firefox" {
				out = append(out, firefoxProfiles(in.Browser, root)...)
				continue
			}
			// Profile ids are kept with a library, so the system install's stay as they were.
			prefix := in.Browser
			if in.Source != "system" {
				prefix += "@" + in.Source
			}
			out = append(out, chromiumProfiles(in.Browser, prefix, root)...)
		}
	}
	for i := range out {
		out[i].Default = def != "" && out[i].Browser == def
	}
	slices.SortStableFunc(out, func(a, b Profile) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return 0
	})
	return out
}

// SignInProfiles are the profiles a sign-in page opened through the system
// lands in: the default browser's, or every profile when the default browser
// is unknown, in which case browser is "".
func SignInProfiles(env Env) (browser string, profiles []Profile) {
	browser = DefaultBrowser(env)
	all := profilesFor(env, browser)
	if browser == "" {
		return "", all
	}
	return browser, slices.DeleteFunc(all, func(p Profile) bool { return !p.Default })
}

// firefoxProfiles reads root/profiles.ini. A profile counts when it has a
// cookie database.
func firefoxProfiles(browser, root string) []Profile {
	f, err := os.Open(filepath.Join(root, "profiles.ini"))
	if err != nil {
		return nil
	}
	defer f.Close()

	type entry struct {
		name, path string
		relative   bool
		isDefault  bool
	}
	var entries []entry
	installDefaults := map[string]bool{}
	var section string
	var cur *entry
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			section = line[1 : len(line)-1]
			cur = nil
			if strings.HasPrefix(section, "Profile") {
				entries = append(entries, entry{relative: true})
				cur = &entries[len(entries)-1]
			}
		case strings.HasPrefix(line, "#"), strings.HasPrefix(line, ";"):
		default:
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			switch {
			case cur != nil && k == "Name":
				cur.name = v
			case cur != nil && k == "Path":
				cur.path = v
			case cur != nil && k == "IsRelative":
				cur.relative = v != "0"
			case cur != nil && k == "Default":
				cur.isDefault = v == "1"
			case strings.HasPrefix(section, "Install") && k == "Default":
				installDefaults[v] = true
			}
		}
	}

	var out []Profile
	var defaults []Profile
	for _, e := range entries {
		if e.path == "" {
			continue
		}
		dir := e.path
		if e.relative {
			dir = filepath.Join(root, e.path)
		}
		if _, err := os.Stat(filepath.Join(dir, "cookies.sqlite")); err != nil {
			continue
		}
		name := e.name
		if name == "" {
			name = filepath.Base(dir)
		}
		p := Profile{ID: browser + ":" + filepath.Base(dir), Browser: browser, Name: name, Path: dir, Family: "firefox"}
		if e.isDefault || installDefaults[e.path] {
			defaults = append(defaults, p)
			continue
		}
		out = append(out, p)
	}
	return append(defaults, out...)
}

// chromiumProfiles lists root's Default and "Profile N" folders, or root
// itself for a browser that keeps one profile there, as Opera does.
func chromiumProfiles(browser, idPrefix, root string) []Profile {
	if hasChromiumCookies(root) {
		return []Profile{{ID: idPrefix + ":Default", Browser: browser, Name: "Default", Path: root, Family: "chromium"}}
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Profile
	for _, d := range dirs {
		name := d.Name()
		if !d.IsDir() || (name != "Default" && !isProfileN(name)) {
			continue
		}
		dir := filepath.Join(root, name)
		if !hasChromiumCookies(dir) {
			continue
		}
		out = append(out, Profile{ID: idPrefix + ":" + name, Browser: browser, Name: name, Path: dir, Family: "chromium"})
	}
	return out
}

func hasChromiumCookies(dir string) bool {
	return fileExists(filepath.Join(dir, "Network", "Cookies")) || fileExists(filepath.Join(dir, "Cookies"))
}

func isProfileN(name string) bool {
	n, ok := strings.CutPrefix(name, "Profile ")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
