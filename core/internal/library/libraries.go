package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func (s *Store) Libraries(ctx context.Context) ([]source.Library, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, kind, name, enabled, config FROM libraries ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Library{}
	for rows.Next() {
		var lib source.Library
		var cfg string
		if err := rows.Scan(&lib.ID, &lib.Kind, &lib.Name, &lib.Enabled, &cfg); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &lib.Config); err != nil {
			return nil, fmt.Errorf("source %s config: %w", lib.ID, err)
		}
		out = append(out, lib)
	}
	return out, rows.Err()
}

// Library returns one stored library.
func (s *Store) Library(ctx context.Context, id string) (source.Library, error) {
	lib := source.Library{ID: id}
	var cfg string
	err := s.db.QueryRowContext(ctx, "SELECT kind, name, enabled, config FROM libraries WHERE id = ?", id).
		Scan(&lib.Kind, &lib.Name, &lib.Enabled, &cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return source.Library{}, fmt.Errorf("source %s: %w", id, source.ErrNotFound)
	}
	if err != nil {
		return source.Library{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &lib.Config); err != nil {
		return source.Library{}, fmt.Errorf("source %s config: %w", id, err)
	}
	return lib, nil
}

func (s *Store) AddLibrary(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO libraries (id, kind, name, enabled, config) VALUES (?, ?, ?, ?, ?)",
		lib.ID, lib.Kind, lib.Name, lib.Enabled, string(cfg))
	return err
}

// SetScanned records a finished full scan.
func (s *Store) SetScanned(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET last_scan = unixepoch() WHERE id = ?", id)
	return err
}

// ClearScanned marks a library as not scanned since its config last changed.
func (s *Store) ClearScanned(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET last_scan = 0 WHERE id = ?", id)
	return err
}

// UpdateLibraryIndexed is UpdateLibrary for a config the index follows: the
// same statement resets the last scan, so the change can't outlive its mark.
func (s *Store) UpdateLibraryIndexed(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET name = ?, enabled = ?, config = ?, last_scan = 0 WHERE id = ?",
		lib.Name, lib.Enabled, string(cfg), lib.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %s: %w", lib.ID, source.ErrNotFound)
	}
	return nil
}

// Unscanned lists the turned-on libraries with no finished scan.
func (s *Store) Unscanned(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM libraries WHERE enabled = 1 AND last_scan = 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LastScans returns library id → unix time of the last full scan.
func (s *Store) LastScans(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, last_scan FROM libraries WHERE last_scan > 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var t int64
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// UpdateLibrary stores a library's name, enabled flag and config.
func (s *Store) UpdateLibrary(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET name = ?, enabled = ?, config = ? WHERE id = ?",
		lib.Name, lib.Enabled, string(cfg), lib.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %s: %w", lib.ID, source.ErrNotFound)
	}
	return nil
}

func (s *Store) SetEnabled(ctx context.Context, id string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET enabled = ? WHERE id = ?", enabled, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %s: %w", id, source.ErrNotFound)
	}
	return nil
}

func (s *Store) RemoveLibrary(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM libraries WHERE id = ?", id)
	if err != nil {
		return err
	}
	s.forgetGone(func(k goneSong) bool { return k.lib == id })
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %s: %w", id, source.ErrNotFound)
	}
	return nil
}
