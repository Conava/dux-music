// Package saverules writes tracks of a library as tagged audio files into
// folders the user chose: by rule after each sync, or once for tracks picked
// by hand. Saved files belong to the user; nothing here deletes or rewrites
// one. The state database remembers what went where, so a file that was
// removed is not written again.
package saverules

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Rule kinds.
const (
	KindEverything = "everything"
	KindFavorites  = "favorites"
	KindPlaylist   = "playlist"
	KindAlbum      = "album"
	KindArtist     = "artist"
)

var kinds = []string{KindFavorites, KindPlaylist, KindAlbum, KindArtist, KindEverything}

const (
	rulesFile = "save-rules.json"
	maxRules  = 200
	maxPath   = 4096
	maxItemID = 512
)

// Rule saves the tracks of one scope of one library into Folder.
type Rule struct {
	ID      string `json:"id"`
	Library string `json:"library"`
	Kind    string `json:"kind"`
	ItemID  string `json:"itemId,omitempty"`
	// Name is the item's title when the rule was added, for display.
	Name   string `json:"name,omitempty"`
	Folder string `json:"folder"`
	// Mount is where the share or drive that holds Folder is mounted, if it is
	// on one.
	Mount string `json:"mount,omitempty"`
	// extra holds the saved fields this version doesn't know.
	extra map[string]any
}

var ruleKeys = []string{"id", "library", "kind", "itemId", "name", "folder", "mount"}

// saved is the rule as the file stores it, with its unknown fields.
func (r Rule) saved() any {
	if len(r.extra) == 0 {
		return r
	}
	data, _ := json.Marshal(r)
	m := map[string]any{}
	_ = json.Unmarshal(data, &m)
	for k, v := range r.extra {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	return m
}

func (r Rule) same(x Rule) bool {
	return r.Library == x.Library && r.Kind == x.Kind && r.ItemID == x.ItemID && r.Folder == x.Folder
}

// ruleFile is save-rules.json: the format, the save location, the rules and
// whatever else the file holds, which a rewrite keeps.
type ruleFile struct {
	format string
	rules  []Rule
	// mode and folder are the save location, "" while the user chose none.
	mode, folder string
	// mount is where the share or drive that holds the save location is
	// mounted, if it is on one.
	mount string
	// unknown are the rules this version can't read, kept as they are.
	unknown []any
	top     map[string]any
	// unread is set when the file exists but isn't valid JSON: nothing is
	// written over it.
	unread bool
}

// readRules loads the file in dir; a missing file is the defaults.
func readRules(dir string) (ruleFile, error) {
	f := ruleFile{format: source.FormatOpus, top: map[string]any{}}
	data, err := os.ReadFile(filepath.Join(dir, rulesFile))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &f.top)
	}
	if err != nil || f.top == nil {
		f.top, f.unread = map[string]any{}, true
		return f, fmt.Errorf("%s is unreadable: %v", rulesFile, err)
	}
	if v, _ := f.top["format"].(string); v == source.FormatOpus || v == source.FormatAAC {
		f.format = v
	}
	if v, _ := f.top[modeKey].(string); v == LocationAsk || v == LocationFolder {
		f.mode = v
	}
	if v, _ := f.top[folderKey].(string); filepath.IsAbs(v) && v == source.Clean(v) && len(v) <= maxPath {
		f.folder = filepath.Clean(v)
	}
	if v, _ := f.top[mountKey].(string); filepath.IsAbs(v) && len(v) <= maxPath {
		f.mount = v
	}
	list, _ := f.top["rules"].([]any)
	for _, raw := range list {
		if r, ok := parseRule(raw); ok && len(f.rules) < maxRules {
			f.rules = append(f.rules, r)
			continue
		}
		f.unknown = append(f.unknown, raw)
	}
	return f, nil
}

func parseRule(raw any) (Rule, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return Rule{}, false
	}
	data, _ := json.Marshal(m)
	var r Rule
	if json.Unmarshal(data, &r) != nil {
		return Rule{}, false
	}
	if r.ID == "" || r.Library == "" || !slices.Contains(kinds, r.Kind) || !filepath.IsAbs(r.Folder) || len(r.Folder) > maxPath {
		return Rule{}, false
	}
	if needsItem(r.Kind) != (r.ItemID != "") {
		return Rule{}, false
	}
	r.extra = map[string]any{}
	for k, v := range m {
		if !slices.Contains(ruleKeys, k) {
			r.extra[k] = v
		}
	}
	return r, true
}

func needsItem(kind string) bool {
	return kind == KindPlaylist || kind == KindAlbum || kind == KindArtist
}

// write stores the file atomically.
func (f ruleFile) write(dir string) error {
	if f.unread {
		return fmt.Errorf("%s is unreadable and isn't overwritten", rulesFile)
	}
	out := make(map[string]any, len(f.top)+2)
	for k, v := range f.top {
		out[k] = v
	}
	out["format"] = f.format
	if f.mode != "" {
		out[modeKey] = f.mode
	}
	if f.folder != "" {
		out[folderKey] = f.folder
	}
	if f.mount != "" {
		out[mountKey] = f.mount
	}
	list := make([]any, 0, len(f.rules)+len(f.unknown))
	for _, r := range f.rules {
		list = append(list, r.saved())
	}
	out["rules"] = append(list, f.unknown...)
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dir, rulesFile), data, 0o600)
}

// cleanFolder checks a target folder: absolute, existing, a directory, no
// control characters.
func cleanFolder(p string) (string, error) {
	if p == "" || len(p) > maxPath || p != source.Clean(p) || strings.ContainsRune(p, 0) {
		return "", errors.New("give a folder path")
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("the folder must be an absolute path")
	}
	p = filepath.Clean(p)
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", errFolderMissing
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", errors.New("the path isn't a folder")
	}
	return p, nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
