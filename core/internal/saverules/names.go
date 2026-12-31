package saverules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// maxComponent caps one file or folder name, well under the usual 255 bytes.
const maxComponent = 200

// component turns server text into one safe path element: no separators, no
// control characters nor any that SMB, FAT and exFAT refuse, no leading dots,
// at most max bytes cut on a rune boundary. fallback stands in for an empty
// result.
func component(s, fallback string, max int) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, s)
	// Spaces and dots go together: trimming dots first would leave ".." from " ..".
	s = strings.TrimLeftFunc(s, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "")
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return fallback
	}
	return s
}

// folderName is a component for a folder: Windows and the filesystems made for
// it don't keep a dot or space at the end of a name. A file's name ends with
// its extension.
func folderName(s, fallback string) string {
	s = component(s, fallback, maxComponent)
	if cut := strings.TrimRight(s, ". "); cut != s {
		return cut + "_"
	}
	return s
}

// targetParts is the path of a track below the chosen folder:
// Artist/Album/NN Title.ext.
func targetParts(t source.Track, ext string) []string {
	artist := t.AlbumArtist
	if artist == "" {
		artist = t.Artist
	}
	title := t.Title
	if title == "" {
		title = t.ID
	}
	if t.TrackNo > 0 {
		title = fmt.Sprintf("%02d %s", t.TrackNo, title)
	}
	return []string{
		folderName(artist, "Unknown artist"),
		folderName(t.Album, "Singles"),
		component(title, "Track", maxComponent-len(ext)) + ext,
	}
}

// numbered is the nth name a file of parts can have below root: itself, then
// with " (2)", " (3)" and so on before the extension.
func numbered(root string, parts []string, n int) string {
	last := parts[len(parts)-1]
	ext := filepath.Ext(last)
	stem := strings.TrimSuffix(last, ext)
	name := stem + ext
	if n > 1 {
		suffix := " (" + strconv.Itoa(n) + ")"
		name = component(stem, "Track", maxComponent-len(ext)-len(suffix)) + suffix + ext
	}
	return filepath.Join(filepath.Join(append([]string{root}, parts[:len(parts)-1]...)...), name)
}

// maxNumbered bounds the files that share a name.
const maxNumbered = 1000

// freeName is the first numbered name no file has.
func freeName(root string, parts []string) (string, error) {
	for n := 1; n <= maxNumbered; n++ {
		p := numbered(root, parts, n)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("too many files share this name")
}
