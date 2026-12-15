package browsersession

import (
	"bufio"
	"fmt"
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

type firefoxRoot struct {
	browser string
	dirs    []string // relative to the home directory, or ConfigHome when prefixed with "~config/"
}

var firefoxRoots = []firefoxRoot{
	{"firefox", []string{".mozilla/firefox", ".var/app/org.mozilla.firefox/.mozilla/firefox", "snap/firefox/common/.mozilla/firefox"}},
	{"zen", []string{".zen", ".var/app/app.zen_browser.zen/.zen", "~config/zen", ".var/app/app.zen_browser.zen/.config/zen"}},
	{"librewolf", []string{".librewolf", ".var/app/io.gitlab.librewolf-community/.librewolf"}},
	{"floorp", []string{".floorp", ".var/app/one.ablaze.floorp/.floorp"}},
	{"waterfox", []string{".waterfox", ".var/app/net.waterfox.waterfox/.waterfox"}},
}

var chromiumRoots = []struct{ browser, dir string }{
	{"chromium", "chromium"},
	{"chrome", "google-chrome"},
	{"brave", "BraveSoftware/Brave-Browser"},
	{"edge", "microsoft-edge"},
	{"vivaldi", "vivaldi"},
}

// Profiles lists the profiles found for the supported browsers, the default
// browser's first. Browsers that aren't installed are skipped silently.
func Profiles(env Env) ([]Profile, error) {
	return profilesFor(env, DefaultBrowser(env)), nil
}

func profilesFor(env Env, def string) []Profile {
	var out []Profile
	for _, r := range firefoxRoots {
		for _, d := range r.dirs {
			root := filepath.Join(env.Home, d)
			if rest, ok := strings.CutPrefix(d, "~config/"); ok {
				root = filepath.Join(env.ConfigHome, rest)
			}
			out = append(out, firefoxProfiles(r.browser, root)...)
		}
	}
	for _, r := range chromiumRoots {
		out = append(out, chromiumProfiles(r.browser, filepath.Join(env.ConfigHome, r.dir))...)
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

func chromiumProfiles(browser, root string) []Profile {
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
		if !fileExists(filepath.Join(dir, "Network", "Cookies")) && !fileExists(filepath.Join(dir, "Cookies")) {
			continue
		}
		out = append(out, Profile{ID: fmt.Sprintf("%s:%s", browser, name), Browser: browser, Name: name, Path: dir, Family: "chromium"})
	}
	return out
}

func isProfileN(name string) bool {
	n, ok := strings.CutPrefix(name, "Profile ")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
