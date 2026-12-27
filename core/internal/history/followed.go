package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Followed is the stored followed list of a library, nil while none is stored.
func (s *Store) Followed(ctx context.Context, library string) ([]string, error) {
	var data sql.NullString
	err := s.db.QueryRowContext(ctx, "SELECT followed FROM release_libraries WHERE library = ?", library).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !data.Valid {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	if json.Unmarshal([]byte(data.String), &ids) != nil {
		return nil, nil // read again from the service
	}
	return ids, nil
}

// SetFollowed stores a library's followed list and forgets the checks of
// everyone else, so that what they release meanwhile isn't new later. What
// Local names goes over the list.
func (s *Store) SetFollowed(ctx context.Context, library string, ids []string) error {
	if s.Local != nil {
		add, drop, err := s.Local(ctx, library)
		if err != nil {
			return err
		}
		ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(drop, id) })
		for _, id := range add {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if ids == nil {
		ids = []string{}
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"DELETE FROM release_checks WHERE library = ?1 AND artist_id NOT IN (SELECT value FROM json_each(?2))",
		"DELETE FROM releases WHERE library = ?1 AND album_id = '' AND artist_id NOT IN (SELECT value FROM json_each(?2))",
		"INSERT INTO release_libraries (library, followed) VALUES (?1, ?2) ON CONFLICT (library) DO UPDATE SET followed = ?2",
	} {
		if _, err := tx.ExecContext(ctx, q, library, string(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// follow adds or removes one artist of a stored followed list.
func (s *Store) follow(ctx context.Context, library, artistID string, followed bool) error {
	ids, err := s.Followed(ctx, library)
	if err != nil || ids == nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return id == artistID })
	if followed {
		ids = append(ids, artistID)
	}
	return s.SetFollowed(ctx, library, ids)
}

// forgetFollowed drops the list of an account that is gone.
func (s *Store) forgetFollowed(ctx context.Context, library string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE release_libraries SET followed = NULL WHERE library = ?", library)
	return err
}

// rest is until when a library refused to be asked.
func (s *Store) rest(ctx context.Context, library string) (time.Time, error) {
	var until int64
	err := s.db.QueryRowContext(ctx, "SELECT resting FROM release_libraries WHERE library = ?", library).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return time.Unix(until, 0), err
}

func (s *Store) setRest(ctx context.Context, library string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO release_libraries (library, resting) VALUES (?1, ?2) ON CONFLICT (library) DO UPDATE SET resting = ?2", library, until.Unix())
	return err
}
