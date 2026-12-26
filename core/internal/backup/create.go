package backup

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/pendingmarks"
)

// scratch is a fresh private folder next to the data; the caller removes it.
func scratch(d Dirs) (string, error) { return os.MkdirTemp(d.Data, "backup-tmp-*") }

// Create writes a backup of everything to out.
func Create(ctx context.Context, d Dirs, out, version string) (Manifest, error) {
	dir, err := scratch(d)
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(dir)
	m, err := collect(ctx, d, dir, version, Parts, false)
	if err != nil {
		return m, err
	}
	return m, writeArchive(out, dir, m)
}

// collect puts the files of the parts into dir and describes them. With
// salvage, a part that can't be read is left out instead of failing, for the
// copy made before a restore replaces that very part.
func collect(ctx context.Context, d Dirs, dir, version string, parts []string, salvage bool) (Manifest, error) {
	m := Manifest{Format: Format, App: "dmusic", Version: version, Created: time.Now().UTC().Format(time.RFC3339),
		Parts: map[string]int{}, Files: map[string]File{}}
	work := filepath.Join(dir, ".work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return m, err
	}
	for _, part := range parts {
		n, err := collectPart(ctx, d, dir, work, part)
		if err != nil {
			if !salvage {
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

// copyJSON copies a settings file; one a restore would refuse is left out,
// since it would take the whole backup with it.
func copyJSON(src, dst, name string) (any, error) {
	data, err := os.ReadFile(src)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil || len(data) > maxJSON || !shape(name, data) {
		log.Warnf("backup: %s is unreadable and left out", filepath.Base(src))
		return nil, nil
	}
	return v, atomicfile.WriteFile(dst, data, 0o600)
}

func collectPart(ctx context.Context, d Dirs, dir, work, part string) (count int, err error) {
	in := func(name string) string { return filepath.Join(dir, name) }
	for name, path := range d.plain() {
		if partOf(name) != part {
			continue
		}
		v, err := copyJSON(path, in(name), name)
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
		if err := readJSON(d.scrobbles(), &all); err != nil {
			log.Warnf("backup: scrobble.json is left out: %v", err)
			return count, nil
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
		libs, marks, err := currentLibraries(ctx, d, work)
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
			return len(libs), writeJSON(in("libraries/libraries.json"), libs)
		}
		var p pending
		if err := readJSON(d.pendingPath(), &p); err != nil {
			log.Warnf("backup: pending favorites are left out: %v", err)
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
		if !exists(src) {
			return 0, nil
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
		items, err := readHidden(d.uiState())
		if err != nil {
			log.Warnf("backup: ui-state.json is left out: %v", err)
		}
		if len(items) > 0 {
			if err := writeJSON(in("hidden/hidden.json"), items); err != nil {
				return 0, err
			}
		}
		artists, err := currentChoices(ctx, d, work)
		if err != nil {
			return 0, err
		}
		if len(artists) > 0 {
			if err := writeJSON(in("hidden/artists.json"), artists); err != nil {
				return 0, err
			}
		}
		return len(items) + len(artists), nil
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
				if !lyricsName.MatchString(name) || count >= maxFiles/2 {
					continue
				}
				v, err := copyJSON(filepath.Join(d.Data, sub, f.Name()), in(name), name)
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
