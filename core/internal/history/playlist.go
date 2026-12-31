package history

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

// maxPlaylistEdits bounds the rows of one edit.
const maxPlaylistEdits = 500

// undoable names an action that can be taken back.
type undoable struct{ what, library, id string }

// note remembers whether an action was stored; s.writing is held.
func (s *Store) note(a undoable, stored bool) {
	if stored {
		delete(s.unstored, a)
		return
	}
	if s.unstored == nil {
		s.unstored = map[undoable]int{}
	}
	s.unstored[a]++
}

// wasUnstored says that the action being taken back was never stored; s.writing
// is held.
func (s *Store) wasUnstored(a undoable) bool {
	if s.unstored[a] == 0 {
		return false
	}
	s.unstored[a]--
	return true
}

// PlaylistEdited stores the tracks the user put into (value 1) or took out of
// (0) a playlist. Every one counts, also when it repeats.
func (s *Store) PlaylistEdited(ctx context.Context, c ipc.PlaylistChange) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	on, _ := s.recording()
	if s.beforeClear(c.Told) {
		return nil
	}
	if !on && !c.Undo {
		if !c.Added {
			for _, r := range c.Tracks[:min(len(c.Tracks), maxPlaylistEdits)] {
				s.note(undoable{"playlist", r.Library, r.ID}, false)
			}
		}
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
			if s.wasUnstored(undoable{"playlist", r.Library, r.ID}) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM reactions WHERE rowid = (SELECT rowid FROM reactions
				WHERE library = ? AND id = ? AND kind = 'track' AND what = 'playlist' AND value = 0 ORDER BY rowid DESC LIMIT 1)`, r.Library, r.ID); err != nil {
				return err
			}
			continue
		}
		if !c.Added {
			s.note(undoable{"playlist", r.Library, r.ID}, true)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO reactions (at, library, kind, id, what, value) VALUES (?, ?, 'track', ?, 'playlist', ?)",
			at, r.Library, r.ID, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}
