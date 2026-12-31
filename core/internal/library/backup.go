package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Mark is a favorite or rating the app keeps itself.
type Mark struct {
	Library   string `json:"library"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Favorite  bool   `json:"favorite,omitempty"`
	Rating    int    `json:"rating,omitempty"`
	ChangedAt int64  `json:"changedAt,omitempty"`
	HeartedAt int64  `json:"heartedAt,omitempty"`
}

// Marks lists every mark.
func (s *Store) Marks(ctx context.Context) ([]Mark, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library_id, kind, id, favorite, rating, changed_at, hearted_at FROM marks ORDER BY library_id, kind, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mark{}
	for rows.Next() {
		var m Mark
		if err := rows.Scan(&m.Library, &m.Kind, &m.ID, &m.Favorite, &m.Rating, &m.ChangedAt, &m.HeartedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RestoreMarks writes the marks of a backup: with replace they are all there
// is, else marks already kept stay. Marks of unknown libraries are left out.
func (s *Store) RestoreMarks(ctx context.Context, marks []Mark, replace bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if replace {
		if _, err := tx.ExecContext(ctx, "DELETE FROM marks"); err != nil {
			return err
		}
	}
	for _, m := range marks {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO marks (library_id, kind, id, favorite, rating, changed_at, hearted_at)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6, iif(?7 > 0, ?7, iif(?4, ?6, 0)) WHERE EXISTS (SELECT 1 FROM libraries WHERE id = ?1)`,
			m.Library, m.Kind, m.ID, m.Favorite, m.Rating, m.ChangedAt, m.HeartedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Pick is a remembered choice: the song plays from the copy (PickLibrary,
// PickID).
type Pick struct {
	Library     string `json:"library"`
	ID          string `json:"id"`
	PickLibrary string `json:"pickLibrary"`
	PickID      string `json:"pickId"`
}

// Picks lists every remembered choice.
func (s *Store) Picks(ctx context.Context) ([]Pick, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library_id, track_id, pick_library, pick_id FROM copy_picks ORDER BY library_id, track_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pick{}
	for rows.Next() {
		var p Pick
		if err := rows.Scan(&p.Library, &p.ID, &p.PickLibrary, &p.PickID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RestorePicks writes the choices of a backup, as RestoreMarks does marks.
// Those that name an unknown library are left out.
func (s *Store) RestorePicks(ctx context.Context, picks []Pick, replace bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if replace {
		if _, err := tx.ExecContext(ctx, "DELETE FROM copy_picks"); err != nil {
			return err
		}
	}
	for _, p := range picks {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO copy_picks (library_id, track_id, pick_library, pick_id)
			SELECT ?1, ?2, ?3, ?4 WHERE EXISTS (SELECT 1 FROM libraries WHERE id = ?1) AND EXISTS (SELECT 1 FROM libraries WHERE id = ?3)`,
			p.Library, p.ID, p.PickLibrary, p.PickID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// OtherData says whether b reads another server's or account's data than a
// did, so what was kept by id under a no longer names the same things.
func OtherData(a, b source.Library) bool {
	was, _ := a.Config["url"].(string)
	now, _ := b.Config["url"].(string)
	if a.Kind != b.Kind || otherServer(was, now) {
		return true
	}
	// A library without an account has nothing of another one.
	if anonymous, _ := a.Config[source.ConfigAnonymous].(bool); anonymous {
		return false
	}
	text := func(l source.Library, key string) string {
		v, _ := l.Config[key].(string)
		return v
	}
	// The account's id survives a change of its handle and of its place in the
	// sign-in order.
	if ka, kb := text(a, "accountKey"), text(b, "accountKey"); ka != "" && kb != "" {
		return ka != kb
	}
	// A server account without a name signs in with a key, so a name on one
	// side only is another account. YouTube Music learns its name later.
	ua, ub := text(a, "username"), text(b, "username")
	if !strings.EqualFold(ua, ub) && (a.Kind != "ytmusic" || ua != "" && ub != "") {
		return true
	}
	// No stored index is the first account.
	index := func(l source.Library) float64 {
		n, _ := l.Config["accountIndex"].(float64)
		return n
	}
	return index(a) != index(b) || text(a, "accountPage") != text(b, "accountPage")
}

// SameAccount says whether b is known to read the same account's data as a.
// An account that has no name yet could be anyone's.
func SameAccount(a, b source.Library) bool {
	if OtherData(a, b) {
		return false
	}
	if a.Kind == "local" {
		return true
	}
	named := func(l source.Library) bool {
		anonymous, _ := l.Config[source.ConfigAnonymous].(bool)
		key, _ := l.Config["accountKey"].(string)
		user, _ := l.Config["username"].(string)
		return !anonymous && key+user != ""
	}
	return named(a) && named(b)
}

// SyncsFavorites says whether a library sends its hearts to an account: it
// signs in to a server or service and Sync favorites is on.
func SyncsFavorites(l source.Library) bool {
	anonymous, _ := l.Config[source.ConfigAnonymous].(bool)
	return l.Kind != "local" && !anonymous && configSyncFavorites(l.Config)
}

// RestoreLibraries writes the libraries of a backup: with replace, those it
// doesn't name are removed with their index; else libraries already here stay
// as they are. A changed or new library is scanned again. A library that
// reads other data now (OtherData) loses its index and, when its server
// changed or it syncs favorites, its marks.
func (s *Store) RestoreLibraries(ctx context.Context, libs []source.Library, replace bool) error {
	current, err := s.Libraries(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keep := make([]string, 0, len(libs))
	for _, l := range libs {
		cfg, err := json.Marshal(l.Config)
		if err != nil {
			return err
		}
		keep = append(keep, l.ID)
		i := slices.IndexFunc(current, func(c source.Library) bool { return c.ID == l.ID })
		if replace && i >= 0 && OtherData(current[i], l) {
			if err := forgetData(ctx, tx, current[i], l); err != nil {
				return err
			}
		}
		conflict := "DO NOTHING"
		if replace {
			// Only a library that reads other tracks now is scanned again.
			conflict = `DO UPDATE SET kind = excluded.kind, name = excluded.name, enabled = excluded.enabled, config = excluded.config,
				last_scan = CASE WHEN kind = excluded.kind AND config = excluded.config THEN last_scan ELSE 0 END,
				catalog_stamp = CASE WHEN kind = excluded.kind AND config = excluded.config THEN catalog_stamp ELSE '' END`
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO libraries (id, kind, name, enabled, config) VALUES (?, ?, ?, ?, ?) ON CONFLICT (id) "+conflict,
			l.ID, l.Kind, l.Name, l.Enabled, string(cfg)); err != nil {
			return err
		}
	}
	if replace {
		ids, err := json.Marshal(keep)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM libraries WHERE id NOT IN (SELECT value FROM json_each(?))", string(ids)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func forgetData(ctx context.Context, tx *sql.Tx, was, now source.Library) error {
	queries := []string{
		"DELETE FROM copy_picks WHERE ?1 IN (library_id, pick_library)",
		"DELETE FROM tracks WHERE library_id = ?",
		"DELETE FROM albums WHERE library_id = ?",
		"DELETE FROM artists WHERE library_id = ?",
		"DELETE FROM artist_pictures WHERE library_id = ?",
		"DELETE FROM item_artists WHERE library_id = ?",
	}
	before, _ := was.Config["url"].(string)
	after, _ := now.Config["url"].(string)
	// Another account of the same server keeps the app's own hearts.
	if configSyncFavorites(was.Config) || was.Kind != now.Kind || otherServer(before, after) {
		queries = append(queries, "DELETE FROM marks WHERE library_id = ?")
	} else {
		queries = append(queries, forgetAccountFollows)
	}
	for _, q := range queries {
		if _, err := tx.ExecContext(ctx, q, was.ID); err != nil {
			return err
		}
	}
	return nil
}

// OtherServer says whether two server addresses are different servers, so a
// stored password must not follow from one to the other.
func OtherServer(a, b string) bool { return otherHost(a, b) }

// SameSource says whether two libraries with different ids are one source, as
// after a source was set up again: a shared folder, the same server and user,
// or YouTube Music, of which there is one.
func SameSource(a, b source.Library) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == "ytmusic" {
		return true
	}
	folders := source.ConfigFolders(b.Config)
	if slices.ContainsFunc(source.ConfigFolders(a.Config), func(f string) bool { return slices.Contains(folders, f) }) {
		return true
	}
	key, user := serverAccount(a.Config)
	other, otherUser := serverAccount(b.Config)
	return key != "" && user != "" && key == other && strings.EqualFold(user, otherUser)
}
