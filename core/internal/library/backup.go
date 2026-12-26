package library

import (
	"context"
	"encoding/json"

	"github.com/Conava/dux-music/core/internal/source"
)

// Mark is a favorite or rating the app keeps itself.
type Mark struct {
	Library   string `json:"library"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Favorite  bool   `json:"favorite,omitempty"`
	Rating    int    `json:"rating,omitempty"`
	ChangedAt int64  `json:"changedAt,omitempty"`
}

// Marks lists every mark.
func (s *Store) Marks(ctx context.Context) ([]Mark, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library_id, kind, id, favorite, rating, changed_at FROM marks ORDER BY library_id, kind, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mark{}
	for rows.Next() {
		var m Mark
		if err := rows.Scan(&m.Library, &m.Kind, &m.ID, &m.Favorite, &m.Rating, &m.ChangedAt); err != nil {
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
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO marks (library_id, kind, id, favorite, rating, changed_at)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6 WHERE EXISTS (SELECT 1 FROM libraries WHERE id = ?1)`,
			m.Library, m.Kind, m.ID, m.Favorite, m.Rating, m.ChangedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RestoreLibraries writes the libraries of a backup: with replace, those it
// doesn't name are removed with their index; else libraries already here stay
// as they are. A changed or new library is scanned again.
func (s *Store) RestoreLibraries(ctx context.Context, libs []source.Library, replace bool) error {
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

// OtherServer says whether two server addresses are different servers, so a
// stored password must not follow from one to the other.
func OtherServer(a, b string) bool { return otherHost(a, b) }
