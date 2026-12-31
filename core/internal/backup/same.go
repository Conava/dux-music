package backup

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A source of the backup that is already here under another id takes this
// device's: its favorites, playlists and history would else point to a second
// copy of it. That only happens where the sources here stay.
func (b *builder) takeIDs(manifest Manifest) error {
	list := b.from("libraries/libraries.json")
	current := b.d.libraryDB()
	if b.undo || b.modes["libraries"] == Replace || list == "" || !b.there(current) {
		return nil
	}
	theirs, err := readLibraries(list)
	if err != nil {
		return err
	}
	// Its own folder: the restore makes its copy of the database in work.
	scratch, err := os.MkdirTemp(b.work, "mine")
	if err != nil {
		return err
	}
	mine, _, _, err := currentLibraries(b.ctx, b.d, scratch)
	if err != nil {
		return err
	}
	ids := map[string]string{}
	taken := map[string]bool{}
	for _, l := range theirs {
		taken[l.ID] = true
	}
	for _, l := range theirs {
		if slices.ContainsFunc(mine, func(m source.Library) bool { return m.ID == l.ID }) {
			continue
		}
		i := slices.IndexFunc(mine, func(m source.Library) bool { return !taken[m.ID] && library.SameSource(m, l) })
		if i < 0 {
			continue
		}
		ids[l.ID], taken[mine[i].ID] = mine[i].ID, true
		if library.SameAccount(mine[i], l) {
			b.adopted = append(b.adopted, mine[i].ID)
		}
		if extra := newFolders(mine, i, l); len(extra) > 0 {
			b.folders = append(b.folders, extra...)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	out := filepath.Join(b.work, "renamed")
	for name := range manifest.Files {
		src := b.from(name)
		if src == "" {
			continue
		}
		dst := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		switch filepath.Ext(name) {
		case ".json":
			err = renameInJSON(src, dst, ids)
		case ".db":
			err = b.renameInDB(src, dst, ids)
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("rename the sources of %s: %w", name, err)
		}
	}
	b.renamed = out
	return nil
}

// newFolders is what to add to the local source mine[i] so that it holds the
// folders of theirs too, leaving out any that another source here has.
func newFolders(mine []source.Library, i int, theirs source.Library) []folder {
	have := source.ConfigFolders(mine[i].Config)
	var out []folder
	for _, f := range source.ConfigFolders(theirs.Config) {
		held := slices.ContainsFunc(mine, func(m source.Library) bool {
			return slices.ContainsFunc(source.ConfigFolders(m.Config), func(root string) bool { return source.InFolder(f, root) })
		})
		if len(have) > 0 && !held {
			out = append(out, folder{mine[i].ID, f})
		}
	}
	return out
}

type folder struct{ library, path string }

// keepAccounts holds the backup's marks against the sources that stay here, here
// being them and marked what they have a mark for. An account's own marks go
// nowhere but to that account, and hearts of the app's that a source here now
// syncs are queued for it.
func (b *builder) keepAccounts(here []source.Library, marks []library.Mark, marked map[[3]string]bool) ([]library.Mark, error) {
	src := b.from("libraries/libraries.json")
	if b.undo || b.modes["libraries"] == Replace || src == "" {
		return marks, nil
	}
	theirs, err := readLibraries(src)
	if err != nil {
		return nil, err
	}
	foreign, synced, owes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, l := range theirs {
		i := slices.IndexFunc(here, func(m source.Library) bool { return m.ID == l.ID })
		if i < 0 {
			continue
		}
		foreign[l.ID] = !library.SameAccount(here[i], l)
		synced[l.ID] = library.SyncsFavorites(l)
		owes[l.ID] = !library.OtherData(here[i], l) && library.SyncsFavorites(here[i]) && !library.SyncsFavorites(l)
	}
	var p pending
	if err := b.read("favorites/pending.json", &p); err != nil {
		return nil, err
	}
	queued := map[[3]string]bool{}
	for _, c := range p.Items {
		queued[[3]string{c.Library, c.Kind, c.ID}] = true
	}
	// Of a syncing source even a heart its server never took is that
	// account's; only one still waiting stays in the app.
	marks = slices.DeleteFunc(marks, func(m library.Mark) bool {
		return foreign[m.Library] && (m.ChangedAt == 0 || synced[m.Library] && !queued[[3]string{m.Library, m.Kind, m.ID}])
	})
	for _, m := range marks {
		if owes[m.Library] && m.Favorite && m.ChangedAt > 0 && !marked[[3]string{m.Library, m.Kind, m.ID}] {
			on := true
			b.owed = append(b.owed, pendingmarks.Change{Library: m.Library, Kind: m.Kind, ID: m.ID, Favorite: &on, Paced: true})
		}
	}
	return marks, nil
}

// addFolders puts the folders found by takeIDs into their sources.
func (b *builder) addFolders(s *library.Store) error {
	libs, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	for _, l := range libs {
		list, _ := l.Config["folders"].([]any)
		was := len(list)
		for _, f := range b.folders {
			if f.library == l.ID {
				list = append(list, f.path)
			}
		}
		if len(list) == was {
			continue
		}
		l.Config["folders"] = list
		if err := s.UpdateLibraryIndexed(b.ctx, l); err != nil {
			return err
		}
	}
	return nil
}

// renameInJSON replaces the ids wherever one is a whole string or key.
func renameInJSON(src, dst string, ids map[string]string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	for from, to := range ids {
		a, _ := json.Marshal(from)
		z, _ := json.Marshal(to)
		data = bytes.ReplaceAll(data, a, z)
	}
	return os.WriteFile(dst, data, 0o600)
}

// renameInDB copies a database and renames the ids in every column that names
// a library, and in the tracks kept as JSON beside them. A row that would
// double one already there stays as it is.
func (b *builder) renameInDB(src, dst string, ids map[string]string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := snapshot(b.ctx, src, dst); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+dst+"?_pragma=busy_timeout(5000)&_pragma=trusted_schema(OFF)")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(b.ctx, `SELECT m.name, c.name, c.type FROM sqlite_schema m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type column struct{ table, name, kind string }
	var columns []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.table, &c.name, &c.kind); err != nil {
			return err
		}
		columns = append(columns, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, c := range columns {
		table, col := quote(c.table), quote(c.name)
		var q string
		switch {
		case strings.Contains(strings.ToLower(c.name), "library"):
			q = "UPDATE OR IGNORE " + table + " SET " + col + " = ?2 WHERE " + col + " = ?1"
		case c.name == "track" || c.name == "data" || c.name == "cover":
			q = `UPDATE OR IGNORE ` + table + ` SET ` + col + ` = CAST(replace(CAST(` + col + ` AS TEXT), '"library":"' || ?1 || '"', '"library":"' || ?2 || '"') AS ` +
				blobOrText(c.kind) + `) WHERE instr(CAST(` + col + ` AS TEXT), '"library":"' || ?1 || '"') > 0`
		default:
			continue
		}
		for from, to := range ids {
			if _, err := db.ExecContext(b.ctx, q, from, to); err != nil {
				return err
			}
		}
	}
	return db.Close()
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func blobOrText(kind string) string {
	if strings.EqualFold(kind, "BLOB") {
		return "BLOB"
	}
	return "TEXT"
}
