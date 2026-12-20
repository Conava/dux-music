// Package sandbox holds the Flatpak pieces dux-go's portal package lacks yet:
// a folder chooser and the document portal's host paths. It follows that
// package's style so it can move there.
package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-go/portal"
)

// maxPath is Linux's PATH_MAX; a longer host path is no path the host has.
const maxPath = 4096

// InFlatpak reports whether the process runs inside a Flatpak sandbox.
func InFlatpak() bool { return portal.InFlatpak() }

// IsDocumentPath reports whether path lies below a file or folder shared
// through the document portal, $XDG_RUNTIME_DIR/doc/<id>/<name>. Such paths
// stay readable across restarts but get no inotify events for outside
// changes.
func IsDocumentPath(path string) bool {
	_, _, ok := documentID(os.Getenv("XDG_RUNTIME_DIR"), path)
	return ok
}

// documentID splits a document path into its id and what follows the id
// folder ("<name>/rest").
func documentID(runtimeDir, path string) (id, rest string, ok bool) {
	if !filepath.IsAbs(runtimeDir) || !filepath.IsAbs(path) {
		return "", "", false
	}
	docs := filepath.Join(runtimeDir, "doc") + "/"
	below, found := strings.CutPrefix(filepath.Clean(path), docs)
	if !found {
		return "", "", false
	}
	id, rest, _ = strings.Cut(below, "/")
	if id == "" || rest == "" {
		return "", "", false
	}
	return id, rest, true
}

// label is path with its document folder replaced by the host path the
// portal reported for its id. Anything that isn't a plausible host path
// leaves path as it is.
func label(runtimeDir, path string, hosts map[string]string) string {
	id, rest, ok := documentID(runtimeDir, path)
	if !ok {
		return path
	}
	host := hosts[id]
	if !filepath.IsAbs(host) || !printable(host) {
		return path
	}
	// rest starts with the shared item's own name, which host already ends in.
	_, below, _ := strings.Cut(rest, "/")
	out := filepath.Join(host, below)
	if len(out) > maxPath {
		return path
	}
	return out
}

func printable(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}
