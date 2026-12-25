package history

import (
	"context"

	"github.com/Conava/dux-music/core/internal/ipc"
)

// maxPlaylistEdits bounds the rows of one edit.
const maxPlaylistEdits = 500

// PlaylistEdited stores the tracks the user put into (value 1) or took out of
// (0) a playlist. Every one counts, also when it repeats.
func (s *Store) PlaylistEdited(ctx context.Context, c ipc.PlaylistChange) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if on, _ := s.recording(); s.beforeClear(c.Told) || !on && !c.Undo {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at, value := s.now().Unix(), 0
	if c.Added {
		value = 1
	}
	for _, r := range c.Tracks[:min(len(c.Tracks), maxPlaylistEdits)] {
		if r.Library == "" || r.ID == "" {
			continue
		}
		// Undo leaves no trace: the removal goes and no add is recorded.
		if c.Undo {
			if _, err := tx.ExecContext(ctx, `DELETE FROM reactions WHERE rowid = (SELECT rowid FROM reactions
				WHERE library = ? AND id = ? AND kind = 'track' AND what = 'playlist' AND value = 0 ORDER BY rowid DESC LIMIT 1)`, r.Library, r.ID); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO reactions (at, library, kind, id, what, value) VALUES (?, ?, 'track', ?, 'playlist', ?)",
			at, r.Library, r.ID, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}
