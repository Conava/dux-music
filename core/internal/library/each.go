package library

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// EachTrack calls fn for every indexed track of a library, one row at a time.
func (s *Store) EachTrack(ctx context.Context, libID string, fn func(source.Track)) error {
	rows, err := s.db.QueryContext(ctx, "SELECT "+trackCols+tracksFrom+"WHERE t.library_id = ? ORDER BY t.id", libID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := s.scanTrack(rows)
		if err != nil {
			return err
		}
		fn(t.Track)
	}
	return rows.Err()
}
