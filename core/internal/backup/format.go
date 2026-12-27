// Package backup writes and reads one file holding the user's own data:
// settings and layout, libraries without their logins, playlists, favorites,
// the play history, what was hidden and the rules. Music, covers, caches,
// downloads, recent searches and the logins stay out.
//
// The file is a zip archive. manifest.json names the format version, the app
// version, the date, the number of entries per part and every other file with
// its size and SHA-256. The other files are:
//
//	settings/{settings,ui-settings,devices,lyrics,scrobble}.json
//	libraries/libraries.json  [{id, kind, name, enabled, config}]
//	libraries/picks.json      which library a song plays from [{library, id, pickLibrary, pickId}]
//	favorites/marks.json      [{library, kind, id, favorite, rating, changedAt, heartedAt}]
//	favorites/pending.json    favorites not yet sent to their server
//	playlists/playlists.db    SQLite
//	history/history.db        SQLite
//	rules/{cache,save-rules}.json
//	scrobbles/scrobble-queue.json
//	hidden/blocked.json       blocked songs [{library, id, title, artist, at, disliked}]
//	hidden/hidden.json        hidden songs of earlier versions [{library, id, name, artist}]
//	hidden/artists.json       artists hidden or suggested less
//	lyrics/{lyrics-chosen,lyrics-offset}/<sha256>.json
package backup

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// Format is the version of the archive's layout.
	Format = 1
	// Ext is the file name extension of a backup.
	Ext = ".dmbackup"

	manifestName = "manifest.json"
	// tempPrefix names a backup still being written.
	tempPrefix = ".dmbackup-"

	maxJSON = 16 << 20
	maxDB   = 2 << 30
	// maxTotal bounds what is unpacked, maxFiles the entries.
	maxTotal = 4 << 30
	maxFiles = 20000
)

// Parts are what a backup holds, in the order they are applied: favorites
// belong to libraries, so those come first.
var Parts = []string{"settings", "libraries", "favorites", "playlists", "history", "rules", "scrobbles", "hidden", "lyrics"}

// addable are the parts a restore can add to instead of replacing.
var addable = []string{"libraries", "favorites", "playlists", "history", "scrobbles", "hidden", "lyrics"}

var errNewer = errors.New("this backup was made by a newer version of Dux Music; update the app first")

var errNotBackup = errors.New("this isn't a Dux Music backup, or it is incomplete")

func damaged(what string) error { return fmt.Errorf("the backup is damaged: %s", what) }

// Manifest describes an archive.
type Manifest struct {
	Format  int    `json:"format"`
	App     string `json:"app"`
	Version string `json:"version"`
	Created string `json:"created"`
	// Parts maps each part in the file to its number of entries.
	Parts map[string]int  `json:"parts"`
	Files map[string]File `json:"files"`
	// LeftOut names what couldn't be read and isn't in the file: entries, or
	// "lyrics" when there are more than a backup holds. A restore keeps those
	// of the device.
	LeftOut []string `json:"leftOut,omitempty"`
	// KnownMarks says the marks' changed_at is 0 exactly for those the account
	// has. Earlier versions kept the click's time of those too.
	KnownMarks bool `json:"knownMarks,omitempty"`
}

// File is the checksum of one entry.
type File struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func fileOf(data []byte) File {
	sum := sha256.Sum256(data)
	return File{Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
}

var jsonNames = []string{
	"settings/settings.json", "settings/ui-settings.json", "settings/devices.json", "settings/lyrics.json", "settings/scrobble.json",
	"libraries/libraries.json", "libraries/picks.json", "favorites/marks.json", "favorites/pending.json",
	"rules/cache.json", "rules/save-rules.json", "scrobbles/scrobble-queue.json", "hidden/blocked.json", "hidden/hidden.json", "hidden/artists.json",
}

var dbNames = []string{"playlists/playlists.db", "history/history.db"}

var lyricsName = regexp.MustCompile(`^lyrics/(lyrics-chosen|lyrics-offset)/[0-9a-f]{64}\.json$`)

// limit is the largest size of an entry; 0 is a name no backup holds. Names
// are matched whole, so none can leave the folder it is unpacked into.
func limit(name string) int64 {
	switch {
	case slices.Contains(jsonNames, name) || lyricsName.MatchString(name):
		return maxJSON
	case slices.Contains(dbNames, name):
		return maxDB
	}
	return 0
}

func partOf(name string) string {
	part, _, _ := strings.Cut(name, "/")
	return part
}

// writeArchive writes the files under dir that m lists, through a temporary
// file only the user can read, and puts it at out once verify accepts it.
func writeArchive(out, dir string, m Manifest, verify func(path string) error) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(out), tempPrefix+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	z := zip.NewWriter(tmp)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	w, err := z.Create(manifestName)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	for name := range m.Files {
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := verify(tmp.Name()); err != nil {
		return fmt.Errorf("the backup couldn't be restored: %w", err)
	}
	return os.Rename(tmp.Name(), out)
}

// unpack checks the archive's names, sizes and checksums and writes its files
// into dir, which must be empty.
func unpack(path, dir string) (Manifest, error) {
	var m Manifest
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, errors.New("the backup file doesn't exist")
	}
	if err != nil {
		return m, err
	}
	// A pipe or a device would never end.
	if !st.Mode().IsRegular() {
		return m, errNotBackup
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return m, errNotBackup
	}
	defer z.Close()
	if len(z.File) > maxFiles {
		return m, damaged("too many files")
	}
	entries := map[string]*zip.File{}
	for _, f := range z.File {
		if entries[f.Name] != nil {
			return m, damaged("a file is in it twice")
		}
		entries[f.Name] = f
	}
	mf := entries[manifestName]
	if mf == nil {
		return m, errNotBackup
	}
	data, err := readEntry(mf, maxJSON)
	if err != nil {
		return m, err
	}
	if json.Unmarshal(data, &m) != nil || m.App != "dmusic" || m.Format < 1 {
		return m, errNotBackup
	}
	if m.Format > Format {
		return m, errNewer
	}
	delete(entries, manifestName)
	if len(entries) != len(m.Files) {
		return m, damaged("its list of files doesn't match")
	}
	var total int64
	for name, f := range entries {
		max := limit(name)
		if max == 0 {
			return m, damaged("unexpected file " + fmt.Sprintf("%q", name))
		}
		want, ok := m.Files[name]
		if !ok {
			return m, damaged("its list of files doesn't match")
		}
		if want.Size > max || f.UncompressedSize64 > uint64(max) {
			return m, damaged(name + " is too large")
		}
		if total += want.Size; total > maxTotal {
			return m, damaged("it is too large")
		}
		if err := unpackEntry(f, filepath.Join(dir, name), want); err != nil {
			return m, fmt.Errorf("%s: %w", name, err)
		}
	}
	return m, nil
}

func readEntry(f *zip.File, max int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, errNotBackup
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, errNotBackup
	}
	if int64(len(data)) > max {
		return nil, damaged(f.Name + " is too large")
	}
	return data, nil
}

func unpackEntry(f *zip.File, path string, want File) error {
	r, err := f.Open()
	if err != nil {
		return damaged("unreadable entry")
	}
	defer r.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := copyEntry(out, r, want); err != nil {
		return err
	}
	return out.Close()
}

// copyEntry writes an entry and checks it. A failed write is returned as it is:
// a full disk says nothing about the backup.
func copyEntry(w io.Writer, r io.Reader, want File) error {
	out := &writeFailure{w: w}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(r, want.Size+1))
	if out.err != nil {
		return out.err
	}
	if err != nil || n != want.Size || hex.EncodeToString(hash.Sum(nil)) != want.SHA256 {
		return damaged("a file doesn't match its checksum")
	}
	return nil
}

// writeFailure remembers why writing failed.
type writeFailure struct {
	w   io.Writer
	err error
}

func (f *writeFailure) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	f.err = err
	return n, err
}
