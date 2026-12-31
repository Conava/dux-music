package history

import (
	"context"
	"encoding/json"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// maxSeenReleases bounds one artist's releases.
const maxSeenReleases = 500

// releaseGap is how long an artist may go unchecked before what turned up
// meanwhile counts as out already.
const releaseGap = 30 * 24 * time.Hour

// SeenReleases notes what a followed artist's page lists. A release is new
// when its id was never listed before; what the first check finds was out
// already, and so is what the page shows late with a year long past. The row
// with no album id says the artist has been read. While the history is off
// nothing is dated, and what is listed then counts as out already.
func (s *Store) SeenReleases(ctx context.Context, library, artistID string, albums []source.Album) error {
	albums = albums[:min(len(albums), maxSeenReleases)]
	if albums == nil {
		albums = []source.Album{}
	}
	listed, err := json.Marshal(albums)
	if err != nil {
		return err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	dated, _ := s.recording()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last int64
	var read bool
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT checked FROM release_checks WHERE library = ?1 AND artist_id = ?2), 0),
		EXISTS (SELECT 1 FROM releases WHERE library = ?1 AND artist_id = ?2 AND album_id = '')`,
		library, artistID).Scan(&last, &read); err != nil {
		return err
	}
	now := s.now().In(s.zone())
	var seen int64
	if dated {
		seen = now.Unix()
	}
	const add = "INSERT OR IGNORE INTO releases (library, artist_id, album_id, first_seen, baseline) VALUES (?, ?, ?, ?, ?)"
	if _, err := tx.ExecContext(ctx, add, library, artistID, "", seen, true); err != nil {
		return err
	}
	news := false
	for _, a := range albums {
		var out bool
		switch {
		case last > 0 && now.Unix()-last > int64(releaseGap/time.Second):
			out = true
		case last > 0:
			out = a.Year != 0 && a.Year < now.Year()-1
		case read:
			// Read by a version that noted only the recent releases.
			out = a.Year != now.Year() && (a.Year != now.Year()-1 || now.Month() > time.April)
		default:
			out = true
		}
		res, err := tx.ExecContext(ctx, add, library, artistID, a.ID, seen, out || !dated)
		if err != nil {
			return err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return err
		}
		news = news || added > 0
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO release_checks (library, artist_id, checked, albums) VALUES (?, ?, ?, ?)",
		library, artistID, now.Unix(), listed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if news && s.Released != nil {
		s.Released()
	}
	return nil
}

// CheckTimes is when each checked artist of a library was checked last.
func (s *Store) CheckTimes(ctx context.Context, library string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT artist_id, checked FROM release_checks WHERE library = ?", library)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// ReleaseChecks is what the last check of each artist of a library found.
func (s *Store) ReleaseChecks(ctx context.Context, library string) (map[string]source.ReleaseCheck, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT artist_id, checked, albums FROM release_checks WHERE library = ?", library)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]source.ReleaseCheck{}
	for rows.Next() {
		var id string
		var data []byte
		c := source.ReleaseCheck{New: map[string]int64{}}
		if err := rows.Scan(&id, &c.At, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &c.Albums); err != nil {
			continue // read again as if never checked
		}
		out[id] = c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	newer, err := s.db.QueryContext(ctx, "SELECT artist_id, album_id, first_seen FROM releases WHERE library = ? AND baseline = 0", library)
	if err != nil {
		return nil, err
	}
	defer newer.Close()
	for newer.Next() {
		var artist, album string
		var at int64
		if err := newer.Scan(&artist, &album, &at); err != nil {
			return nil, err
		}
		if c, ok := out[artist]; ok {
			c.New[album] = at
		}
	}
	return out, newer.Err()
}
