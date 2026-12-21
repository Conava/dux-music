package browsersession

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// desktopBrowsers maps desktop file ids to browser names.
var desktopBrowsers = map[string]string{
	"firefox.desktop":                       "firefox",
	"firefox-esr.desktop":                   "firefox",
	"org.mozilla.firefox.desktop":           "firefox",
	"zen.desktop":                           "zen",
	"zen-browser.desktop":                   "zen",
	"zen-alpha.desktop":                     "zen",
	"zen-twilight.desktop":                  "zen",
	"app.zen_browser.zen.desktop":           "zen",
	"librewolf.desktop":                     "librewolf",
	"io.gitlab.librewolf-community.desktop": "librewolf",
	"floorp.desktop":                        "floorp",
	"one.ablaze.floorp.desktop":             "floorp",
	"waterfox.desktop":                      "waterfox",
	"waterfox-g.desktop":                    "waterfox",
	"net.waterfox.waterfox.desktop":         "waterfox",
	"chromium.desktop":                      "chromium",
	"chromium-browser.desktop":              "chromium",
	"org.chromium.Chromium.desktop":         "chromium",
	"google-chrome.desktop":                 "chrome",
	"google-chrome-stable.desktop":          "chrome",
	"com.google.Chrome.desktop":             "chrome",
	"brave-browser.desktop":                 "brave",
	"brave.desktop":                         "brave",
	"com.brave.Browser.desktop":             "brave",
	"microsoft-edge.desktop":                "edge",
	"com.microsoft.Edge.desktop":            "edge",
	"vivaldi-stable.desktop":                "vivaldi",
	"vivaldi.desktop":                       "vivaldi",
	"com.vivaldi.Vivaldi.desktop":           "vivaldi",
	"opera.desktop":                         "opera",
	"com.opera.Opera.desktop":               "opera",
}

// DefaultBrowser names the browser mimeapps.list opens https links with
// ("zen", "chrome", ...), or "" when it is unset or not a supported one.
// The user's file wins over the system ones.
func DefaultBrowser(env Env) string {
	files := []string{filepath.Join(env.ConfigHome, "mimeapps.list")}
	for _, d := range env.ConfigDirs {
		files = append(files, filepath.Join(d, "mimeapps.list"))
	}
	files = append(files, filepath.Join(env.DataHome, "applications", "mimeapps.list"))
	for _, d := range env.DataDirs {
		files = append(files, filepath.Join(d, "applications", "mimeapps.list"))
	}
	for _, f := range files {
		ids, ok := httpsHandlers(f)
		if !ok {
			continue
		}
		for _, id := range ids {
			if b := desktopBrowsers[id]; b != "" {
				return b
			}
		}
		return ""
	}
	return ""
}

// httpsHandlers returns the desktop ids listed for https links under
// [Default Applications]; ok is false when the file doesn't say.
func httpsHandlers(path string) ([]string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	inDefaults := false
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inDefaults = line == "[Default Applications]"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !inDefaults || !ok || strings.TrimSpace(k) != "x-scheme-handler/https" {
			continue
		}
		var ids []string
		for _, id := range strings.Split(v, ";") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		return ids, len(ids) > 0
	}
	return nil, false
}
