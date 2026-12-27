package backup

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/pendingmarks"
)

// scratch is a fresh private folder next to the data; the caller removes it.
func scratch(d Dirs) (string, error) { return os.MkdirTemp(d.Data, "backup-tmp-*") }

// maxLyrics is how many chosen lyrics and nudges a backup holds.
var maxLyrics = maxFiles / 2

// restorable checks a written backup the way a restore will.
func restorable(ctx context.Context, work string) func(string) error {
	return func(path string) error {
		dir, err := os.MkdirTemp(work, "verify-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		_, err = open(ctx, path, filepath.Join(dir, "in"), filepath.Join(dir, "check"))
		var failed *inPart
		if errors.As(err, &failed) && !unavailable(err) {
			return unreadable(failed.part, err)
		}
		return err
	}
}

// Create writes a backup of everything to out.
func Create(ctx context.Context, d Dirs, out, version string) (Manifest, error) {
	dir, err := scratch(d)
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(dir)
	m, err := collect(ctx, d, dir, version, Parts, nil)
	if err != nil {
		return m, full(err)
	}
	return m, full(writeArchive(out, dir, m, restorable(ctx, dir)))
}

// collect puts the files of the parts into dir and describes them. A settings
// file that can't be understood is left out and named. A part that fails ends
// the collection, unless tolerate takes its error.
func collect(ctx context.Context, d Dirs, dir, version string, parts []string, tolerate func(part string, err error) bool) (Manifest, error) {
	m := Manifest{Format: Format, App: "dmusic", Version: version, Created: time.Now().UTC().Format(time.RFC3339),
		Parts: map[string]int{}, Files: map[string]File{}}
	work := filepath.Join(dir, ".work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return m, err
	}
	for _, part := range parts {
		n, err := collectPart(ctx, d, dir, work, part, &m.LeftOut)
		if err != nil {
			if tolerate == nil || !tolerate(part, err) {
				// A value of the wrong type fails in the scan.
				if Corrupt(err) || strings.Contains(err.Error(), "sql: Scan error") {
					return m, unreadable(part, err)
				}
				return m, fmt.Errorf("%s: %w", part, err)
			}
			log.Warnf("backup: %s is left out: %v", part, err)
			continue
		}
		m.Parts[part] = n
	}
	for _, name := range append(append([]string{}, jsonNames...), dbNames...) {
		if _, ok := m.Parts[partOf(name)]; !ok {
			continue
		}
		if err := addFile(&m, dir, name); err != nil {
			return m, err
		}
	}
	if _, ok := m.Parts["lyrics"]; ok {
		for _, sub := range lyricsDirs {
			files, err := os.ReadDir(filepath.Join(dir, "lyrics", sub))
			if err != nil {
				continue
			}
			for _, f := range files {
				if err := addFile(&m, dir, "lyrics/"+sub+"/"+f.Name()); err != nil {
					return m, err
				}
			}
		}
	}
	return m, nil
}

// addFile lists a collected file, if the part has it.
func addFile(m *Manifest, dir, name string) error {
	f, err := os.Open(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() > limit(name) {
		return fmt.Errorf("%s is too large to back up", name)
	}
	sum, err := checksum(f)
	if err != nil {
		return err
	}
	m.Files[name] = File{Size: st.Size(), SHA256: sum}
	return nil
}

// leaveOut notes a file that can't be understood.
func leaveOut(leftOut *[]string, name string, cause any) {
	log.Warnf("backup: %s is left out: %v", name, cause)
	*leftOut = append(*leftOut, name)
}

// copyJSON copies a settings file; one a restore would refuse is left out,
// since it would take the whole backup with it.
func copyJSON(src, dst, name string, leftOut *[]string) (any, error) {
	data, err := os.ReadFile(src)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil || len(data) > maxJSON || !shape(name, data) {
		leaveOut(leftOut, name, "not what the app writes")
		return nil, nil
	}
	return v, atomicfile.WriteFile(dst, data, 0o600)
}

// understood reads a JSON file that may be damaged: one that can't be decoded
// is left out, one that can't be read is an error.
func understood(path, name string, v any, leftOut *[]string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		leaveOut(leftOut, name, err)
		return false, nil
	}
	return true, nil
}

func collectPart(ctx context.Context, d Dirs, dir, work, part string, leftOut *[]string) (count int, err error) {
	in := func(name string) string { return filepath.Join(dir, name) }
	for name, path := range d.plain() {
		if partOf(name) != part {
			continue
		}
		v, err := copyJSON(path, in(name), name, leftOut)
		if err != nil {
			return 0, err
		}
		switch {
		case v == nil:
		case part == "settings":
			count++
		default:
			count += entries(name, v)
		}
	}
	switch part {
	case "settings":
		var all map[string]json.RawMessage
		if ok, err := understood(d.scrobbles(), "settings/scrobble.json", &all, leftOut); !ok {
			return count, err
		}
		kept := map[string]json.RawMessage{}
		for _, k := range scrobbleKeys {
			if v, ok := all[k]; ok {
				kept[k] = v
			}
		}
		if len(kept) > 0 {
			return count + 1, writeJSON(in("settings/scrobble.json"), kept)
		}
		return count, nil
	case "libraries", "favorites":
		libs, marks, picks, err := currentLibraries(ctx, d, work)
		if err != nil {
			return 0, err
		}
		if part == "libraries" {
			for i := range libs {
				libs[i].Config = withoutLogin(libs[i].Config)
			}
			if len(libs) == 0 {
				return 0, nil
			}
			if len(picks) > 0 {
				if err := writeJSON(in("libraries/picks.json"), picks); err != nil {
					return 0, err
				}
			}
			return len(libs), writeJSON(in("libraries/libraries.json"), libs)
		}
		var p pending
		if ok, err := understood(d.pendingPath(), "favorites/pending.json", &p, leftOut); !ok {
			if err != nil {
				return 0, err
			}
			p = pending{}
		}
		if len(p.Items) > 0 {
			// The queue writes them in map order.
			slices.SortFunc(p.Items, func(a, b pendingmarks.Change) int {
				return cmp.Or(cmp.Compare(a.Library, b.Library), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
			})
			p.Version = 1
			if err := writeJSON(in("favorites/pending.json"), p); err != nil {
				return 0, err
			}
		}
		asAccounts(marks, libs, p.Items)
		if len(marks) == 0 {
			return len(p.Items), nil
		}
		return len(marks) + len(p.Items), writeJSON(in("favorites/marks.json"), marks)
	case "playlists", "history":
		name, file, query := "playlists/playlists.db", "playlists.db", "SELECT count(*) FROM playlists"
		if part == "history" {
			name, file, query = "history/history.db", "history.db", playsQuery
		}
		src := filepath.Join(d.Data, file)
		if there, err := present(src); !there {
			return 0, err
		}
		copyDB := snapshot
		if part == "history" {
			copyDB = func(ctx context.Context, src, dst string) error { return snapshotHistory(ctx, src, work, dst) }
		}
		if err := copyDB(ctx, src, in(name)); err != nil {
			return 0, err
		}
		// A database from before the last update counts after migrating; the
		// daemon has migrated its own already.
		return queryCount(ctx, in(name), query)
	case "hidden":
		var state uiStateFile
		ok, err := understood(d.uiState(), "hidden/hidden.json", &state, leftOut)
		if err != nil {
			return 0, err
		}
		var items []hidden
		if ok {
			items = state.hidden()
		}
		cur, err := currentBlocks(ctx, d, work)
		if err != nil {
			return 0, err
		}
		artists, songs := cur.artists, cur.songs
		// What the window hasn't moved into the blocks yet counts as one.
		for _, h := range items {
			songs = addBlocks(songs, blockOf(h))
		}
		if len(songs) > 0 {
			list := make([]blockedSong, len(songs))
			for i, s := range songs {
				list[i] = blockedSong{BlockedSong: s, Disliked: s.Disliked}
			}
			if err := writeJSON(in("hidden/blocked.json"), list); err != nil {
				return 0, err
			}
		}
		if len(artists) > 0 {
			if err := writeJSON(in("hidden/artists.json"), artists); err != nil {
				return 0, err
			}
		}
		return len(songs) + len(artists), nil
	case "lyrics":
		for _, sub := range lyricsDirs {
			files, err := os.ReadDir(filepath.Join(d.Data, sub))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return 0, err
			}
			for _, f := range files {
				name := "lyrics/" + sub + "/" + f.Name()
				if !lyricsName.MatchString(name) {
					continue
				}
				if count >= maxLyrics {
					if !slices.Contains(*leftOut, "lyrics") {
						leaveOut(leftOut, "lyrics", "more than a backup holds")
					}
					continue
				}
				v, err := copyJSON(filepath.Join(d.Data, sub, f.Name()), in(name), name, leftOut)
				if err != nil {
					return 0, err
				}
				if v != nil {
					count++
				}
			}
		}
	}
	return count, nil
}

// entries is how many things a whole-copied file holds, for the parts that
// show a number.
func entries(name string, v any) int {
	m, ok := v.(map[string]any)
	if !ok {
		return 0
	}
	key := "rules"
	if name == "scrobbles/scrobble-queue.json" {
		key = "items"
	} else if partOf(name) != "rules" {
		return 0
	}
	list, _ := m[key].([]any)
	return len(list)
}

func checksum(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
