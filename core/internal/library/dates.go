package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/logtext"
	"github.com/Conava/dux-music/core/internal/source"
)

// maxNotedPlaylists bounds the playlists one sync reads for new songs.
const maxNotedPlaylists = 100

// OrderFavorites keeps the places of a service's liked tracks, and dates
// them: by the service's own date, else by when a later listing first shows
// one. Those of the first listing stay undated.
func (s *Store) OrderFavorites(ctx context.Context, libID string, listed source.SearchResult, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A heart taken off and set again is a new one.
	if _, err := tx.ExecContext(ctx, "UPDATE marks SET hearted_at = 0, position = 0 WHERE library_id = ? AND favorite = 0", libID); err != nil {
		return err
	}
	var had bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM marks WHERE library_id = ? AND kind = ? AND position > 0)",
		libID, source.ItemTrack).Scan(&had); err != nil {
		return err
	}
	for i, t := range listed.Tracks {
		if _, err := tx.ExecContext(ctx, `UPDATE marks SET position = ?1,
			hearted_at = CASE WHEN ?2 > 0 THEN ?2 WHEN ?3 AND hearted_at = 0 AND position = 0 THEN ?4 ELSE hearted_at END
			WHERE library_id = ?5 AND kind = ?6 AND id = ?7 AND favorite = 1`,
			i+1, t.FavoritedAt, had, now, libID, source.ItemTrack, t.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// dateFavorites fills in when and where the tracks were hearted.
func (s *Store) dateFavorites(ctx context.Context, libID string, tracks []source.Track) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id, hearted_at, position FROM marks WHERE library_id = ? AND kind = ? AND favorite = 1",
		libID, source.ItemTrack)
	if err != nil {
		return err
	}
	defer rows.Close()
	type heart struct {
		at       int64
		position int
	}
	hearts := map[string]heart{}
	for rows.Next() {
		var id string
		var h heart
		if err := rows.Scan(&id, &h.at, &h.position); err != nil {
			return err
		}
		hearts[id] = h
	}
	for i := range tracks {
		h := hearts[tracks[i].ID]
		tracks[i].FavoritedAt, tracks[i].FavoritePosition = h.at, h.position
	}
	return rows.Err()
}

// notePlaylists records the songs that came into the account's own playlists.
// A playlist that can't be read whole is left as it was. What is still to read
// is kept, so that a walk cut off goes on there; resume reads only that.
func (m *Manager) notePlaylists(ctx context.Context, id string, src source.Source, resume bool) {
	pls, ok := src.(source.Playlists)
	if !ok {
		return
	}
	left, err := m.store.PlaylistsLeft(ctx, id)
	if err != nil {
		log.Warnf("library %s: playlists left: %v", id, err)
		return
	}
	if resume && len(left) == 0 {
		return
	}
	account := m.account(id)
	list, err := pls.Playlists(ctx)
	if err != nil {
		log.Infof("library %s: playlists: %s", id, logtext.Clean(err.Error()))
		return
	}
	own := []string{}
	for _, p := range list {
		if p.ID != "" && !p.ReadOnly && len(own) < maxNotedPlaylists {
			own = append(own, p.ID)
		}
	}
	todo := slices.DeleteFunc(left, func(pid string) bool { return !slices.Contains(own, pid) })
	if !resume {
		for _, pid := range own {
			if !slices.Contains(todo, pid) {
				todo = append(todo, pid)
			}
		}
	}
	for i, pid := range todo {
		if err := m.store.SetPlaylistsLeft(ctx, id, todo[i:]); err != nil {
			log.Warnf("library %s: playlists left: %v", id, err)
			return
		}
		select {
		case <-time.After(pagePause):
		case <-ctx.Done():
			return
		}
		p, err := pls.Playlist(ctx, pid)
		if ctx.Err() != nil || m.account(id) != account {
			return
		}
		if err != nil {
			log.Infof("library %s: playlist: %s", id, logtext.Clean(err.Error()))
			continue
		}
		if p.Partial {
			continue
		}
		if err := m.store.NotePlaylist(ctx, id, pid, p.Tracks, time.Now().Unix()); err != nil {
			log.Warnf("library %s: note playlist: %v", id, err)
			return
		}
	}
	if err := m.store.KeepNotedPlaylists(ctx, id, own); err != nil {
		log.Warnf("library %s: note playlists: %v", id, err)
	}
}

// The row of playlist '' holds the ids still to read; KeepNotedPlaylists
// drops it once all are.

// PlaylistsLeft are the playlists a walk hasn't read yet.
func (s *Store) PlaylistsLeft(ctx context.Context, libID string) ([]string, error) {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT track FROM playlist_added WHERE library_id = ? AND playlist_id = ''", libID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	if json.Unmarshal([]byte(data), &ids) != nil {
		return nil, nil
	}
	return ids, nil
}

// SetPlaylistsLeft keeps the playlists still to read.
func (s *Store) SetPlaylistsLeft(ctx context.Context, libID string, ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT OR REPLACE INTO playlist_added (library_id, playlist_id, track_id, added, track) VALUES (?, '', '', 0, ?)",
		libID, string(data))
	return err
}

// NotePlaylist takes a whole playlist: songs that weren't in it last time are
// dated now. The first time, none is.
func (s *Store) NotePlaylist(ctx context.Context, libID, playlistID string, tracks []source.Track, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT track_id FROM playlist_added WHERE library_id = ? AND playlist_id = ?", libID, playlistID)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		have[id] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(have) == 0 {
		now = 0
	}
	keep := map[string]bool{"": true}
	put := func(id string, added int64, track []byte) error {
		_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO playlist_added (library_id, playlist_id, track_id, added, track) VALUES (?, ?, ?, ?, ?)",
			libID, playlistID, id, added, string(track))
		return err
	}
	if err := put("", 0, nil); err != nil {
		return err
	}
	for _, t := range tracks {
		if !validID(t.ID) {
			continue
		}
		keep[t.ID] = true
		if have[t.ID] {
			continue
		}
		var data []byte
		if now > 0 {
			t.Library = libID
			if data, err = json.Marshal(t); err != nil {
				return err
			}
		}
		if err := put(t.ID, now, data); err != nil {
			return err
		}
	}
	for id := range have {
		if !keep[id] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM playlist_added WHERE library_id = ? AND playlist_id = ? AND track_id = ?",
				libID, playlistID, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// KeepNotedPlaylists forgets the playlists of a library that aren't in ids.
func (s *Store) KeepNotedPlaylists(ctx context.Context, libID string, ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM playlist_added WHERE library_id = ? AND playlist_id NOT IN (SELECT value FROM json_each(?))",
		libID, string(data))
	return err
}

// maxAddedTracks bounds what AddedTracks answers.
const maxAddedTracks = 100

// AddedTracks are the songs that came into playlists, newest first.
func (m *Manager) AddedTracks(ctx context.Context) ([]source.Track, error) {
	return m.store.AddedTracks(ctx, maxAddedTracks)
}

// NotePlaylistRead takes a playlist a client just read, so songs added since
// the last sync are dated now.
func (m *Manager) NotePlaylistRead(ctx context.Context, lib string, p source.Playlist) {
	src, err := m.get(lib)
	if _, undated := src.(source.Undated); err != nil || !undated || p.ReadOnly || p.Partial {
		return
	}
	if err := m.store.NotePlaylist(ctx, lib, p.ID, p.Tracks, time.Now().Unix()); err != nil {
		log.Warnf("library %s: note playlist: %v", lib, err)
	}
}

// AddedTracks are the songs that came into playlists, newest first, each once.
func (s *Store) AddedTracks(ctx context.Context, limit int) ([]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT track, max(added) AS at FROM playlist_added WHERE added > 0
		GROUP BY library_id, track_id ORDER BY at DESC, library_id, track_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Track{}
	for rows.Next() {
		var data string
		var t source.Track
		var at int64
		if err := rows.Scan(&data, &at); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(data), &t) != nil {
			continue
		}
		t.Added = at
		out = append(out, t)
	}
	return out, rows.Err()
}
