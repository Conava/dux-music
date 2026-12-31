package playlists

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Folders group playlists of any library on this device, one level deep.

const maxFolderName = 60

var errFolderName = source.CodeError{Code: "folderNameTaken", Message: "a folder has that name already"}

// FolderItem is a playlist in a folder; Library is empty for a local one.
type FolderItem struct {
	Library string `json:"library"`
	ID      string `json:"id"`
}

type Folder struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Items []FolderItem `json:"items"`
}

func folderName(name string) (string, error) {
	if r := []rune(source.Clean(name)); len(r) > 0 {
		return strings.TrimSpace(string(r[:min(len(r), maxFolderName)])), nil
	}
	return "", errors.New("a folder needs a name")
}

// Folders are all folders by name, each with its playlists.
func (s *Store) Folders(ctx context.Context) ([]Folder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.name, i.library_id, i.playlist_id FROM folders f
		LEFT JOIN folder_items i ON i.folder_id = f.id AND NOT i.gone
		ORDER BY f.name COLLATE NOCASE, f.id, i.library_id, i.playlist_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		var f Folder
		var lib, playlist sql.NullString
		if err := rows.Scan(&f.ID, &f.Name, &lib, &playlist); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != f.ID {
			f.Items = []FolderItem{}
			out = append(out, f)
		}
		if playlist.Valid {
			last := &out[len(out)-1]
			last.Items = append(last.Items, FolderItem{Library: lib.String, ID: playlist.String})
		}
	}
	return out, rows.Err()
}

// named is the folder of that name in any case, with no error when there is none.
func (s *Store) named(ctx context.Context, name string) (Folder, bool, error) {
	list, err := s.Folders(ctx)
	if err != nil {
		return Folder{}, false, err
	}
	// SQLite's NOCASE folds only ASCII.
	for _, f := range list {
		if strings.EqualFold(f.Name, name) {
			return f, true, nil
		}
	}
	return Folder{}, false, nil
}

// CreateFolder makes a folder, or gives the one that has the name.
func (s *Store) CreateFolder(ctx context.Context, name string) (Folder, error) {
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	if f, ok, err := s.named(ctx, name); ok || err != nil {
		return f, err
	}
	f := Folder{ID: source.NewID(), Name: name, Items: []FolderItem{}}
	_, err = s.db.ExecContext(ctx, "INSERT INTO folders (id, name) VALUES (?, ?)", f.ID, f.Name)
	return f, err
}

func (s *Store) RenameFolder(ctx context.Context, id, name string) error {
	name, err := folderName(name)
	if err != nil {
		return err
	}
	f, ok, err := s.named(ctx, name)
	if err != nil {
		return err
	}
	if ok && f.ID != id {
		return errFolderName
	}
	return one(id)(s.db.ExecContext(ctx, "UPDATE folders SET name = ? WHERE id = ?", name, id))
}

// AddFolders takes over the folders of from. One with the name of a folder
// here, in any case, fills that one; a playlist that has a folder here stays
// where it is.
func (s *Store) AddFolders(ctx context.Context, from *Store) error {
	have, err := s.Folders(ctx)
	if err != nil {
		return err
	}
	// Unseen places are copied too, unlike what Folders gives.
	rows, err := from.db.QueryContext(ctx, `SELECT f.name, i.library_id, i.playlist_id, i.gone FROM folders f
		LEFT JOIN folder_items i ON i.folder_id = f.id ORDER BY f.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for rows.Next() {
		var name string
		var lib, playlist sql.NullString
		var gone sql.NullBool
		if err := rows.Scan(&name, &lib, &playlist, &gone); err != nil {
			return err
		}
		name, err := folderName(name)
		if err != nil {
			continue
		}
		i := slices.IndexFunc(have, func(f Folder) bool { return strings.EqualFold(f.Name, name) })
		if i < 0 {
			f := Folder{ID: source.NewID(), Name: name}
			if _, err := tx.ExecContext(ctx, "INSERT INTO folders (id, name) VALUES (?, ?)", f.ID, f.Name); err != nil {
				return err
			}
			i, have = len(have), append(have, f)
		}
		if playlist.String == "" || source.Clean(playlist.String) != playlist.String || source.Clean(lib.String) != lib.String {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO folder_items (library_id, playlist_id, folder_id, gone) VALUES (?, ?, ?, ?)",
			lib.String, playlist.String, have[i].ID, gone.Bool); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteFolder removes the folder; its playlists stay.
func (s *Store) DeleteFolder(ctx context.Context, id string) error {
	return one(id)(s.db.ExecContext(ctx, "DELETE FROM folders WHERE id = ?", id))
}

func one(id string) func(sql.Result, error) error {
	return func(res sql.Result, err error) error {
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("folder %s: %w", id, source.ErrNotFound)
		}
		return nil
	}
}

// MovePlaylist puts a playlist into a folder, or with no folder out of its own.
func (s *Store) MovePlaylist(ctx context.Context, lib, playlist, folder string) error {
	if playlist == "" || source.Clean(playlist) != playlist || source.Clean(lib) != lib {
		return errors.New("a playlist id is required")
	}
	if folder == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM folder_items WHERE library_id = ? AND playlist_id = ?", lib, playlist)
		return err
	}
	return one(folder)(s.db.ExecContext(ctx, `INSERT OR REPLACE INTO folder_items (library_id, playlist_id, folder_id)
		SELECT ?, ?, id FROM folders WHERE id = ?`, lib, playlist, folder))
}

// PruneFolders hides the playlists of a library that are not among ids from
// their folders, shows those that are again, and says whether either happened.
// They keep their folder for when they come back, as after an account switch.
// An empty list changes nothing: a service also answers with one when it no
// longer knows the account.
func (s *Store) PruneFolders(ctx context.Context, lib string, ids []string) (bool, error) {
	if lib == "" || len(ids) == 0 {
		return false, nil
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE folder_items SET gone = NOT gone WHERE library_id = ?
		AND gone = (playlist_id IN (SELECT value FROM json_each(?)))`, lib, string(data))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
