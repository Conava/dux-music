package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// maxNotedPlaylists bounds the playlists one sync reads for new songs.
const maxNotedPlaylists = 100

// OrderFavorites keeps the places of a service's liked tracks, and dates
// them: by the service's own date, else by now, which a like then keeps.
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
	// An undated like with a place is of a first listing that an earlier version
	// left undated: it is as old as the earliest like that has a date.
	if _, err := tx.ExecContext(ctx, `UPDATE marks SET hearted_at = coalesce(min(?1, (SELECT min(hearted_at) FROM marks
		WHERE library_id = ?2 AND kind = ?3 AND favorite = 1 AND hearted_at > 0)), ?1)
		WHERE library_id = ?2 AND kind = ?3 AND favorite = 1 AND hearted_at = 0 AND position > 0`,
		now, libID, source.ItemTrack); err != nil {
		return err
	}
	// Likes past the end of a cut list are dated too.
	if _, err := tx.ExecContext(ctx, "UPDATE marks SET hearted_at = ? WHERE library_id = ? AND kind = ? AND favorite = 1 AND hearted_at = 0",
		now, libID, source.ItemTrack); err != nil {
		return err
	}
	for i, t := range listed.Tracks {
		if _, err := tx.ExecContext(ctx, `UPDATE marks SET position = ?1, hearted_at = CASE WHEN ?2 > 0 THEN ?2 ELSE hearted_at END
			WHERE library_id = ?3 AND kind = ?4 AND id = ?5 AND favorite = 1`,
			i+1, source.Date(t.FavoritedAt), libID, source.ItemTrack, t.ID); err != nil {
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
		tracks[i].FavoritedAt, tracks[i].FavoritePosition = source.Date(h.at), h.position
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
	listed, own := []string{}, []string{}
	for _, p := range list {
		if p.ID == "" {
			continue
		}
		listed = append(listed, p.ID)
		if !p.ReadOnly && len(own) < maxNotedPlaylists {
			own = append(own, p.ID)
		}
	}
	m.PlaylistsListed(ctx, id, listed)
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
		p.ID = pid
		if err := m.store.NotePlaylist(ctx, id, p, time.Now().Unix(), true); err != nil {
			log.Warnf("library %s: note playlist: %v", id, err)
			return
		}
	}
	if err := m.store.KeepNotedPlaylists(ctx, id, listed); err != nil {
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

// NotePlaylist keeps when each song of a playlist was first seen in it. With
// feed, songs that weren't there the time before also count as added now, for
// Recently added; the first listing's don't. A Partial playlist removes
// nothing and isn't a listing yet. A playlist that changes nothing is only
// read, so it never waits for another writer.
func (s *Store) NotePlaylist(ctx context.Context, libID string, p source.Playlist, now int64, feed bool) error {
	have, err := notedSongs(ctx, s.db, libID, p.ID)
	if err != nil || !noteChanges(p, have) {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if have, err = notedSongs(ctx, tx, libID, p.ID); err != nil {
		return err
	}
	// The row of track '' says that the playlist was listed whole once.
	added := now
	if !feed || !have[""] {
		added = 0
	}
	keep := map[string]bool{"": true}
	put := func(id string, added, seen int64, track []byte) error {
		_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO playlist_added (library_id, playlist_id, track_id, added, seen, track) VALUES (?, ?, ?, ?, ?, ?)",
			libID, p.ID, id, added, seen, string(track))
		return err
	}
	if !p.Partial {
		if err := put("", 0, 0, nil); err != nil {
			return err
		}
	}
	for _, t := range p.Tracks {
		if !validID(t.ID) {
			continue
		}
		keep[t.ID] = true
		if have[t.ID] {
			continue
		}
		if r, ok := s.undone(goneSong{libID, p.ID, t.ID}); ok {
			if err := put(t.ID, r.added, r.seen, []byte(r.track)); err != nil {
				return err
			}
			continue
		}
		var data []byte
		if added > 0 {
			t.Library, t.PlaylistAddedAt = libID, 0
			if data, err = json.Marshal(t); err != nil {
				return err
			}
		}
		if err := put(t.ID, added, now, data); err != nil {
			return err
		}
	}
	for id := range have {
		if !keep[id] && !p.Partial {
			if _, err := tx.ExecContext(ctx, "DELETE FROM playlist_added WHERE library_id = ? AND playlist_id = ? AND track_id = ?",
				libID, p.ID, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// notedSongs are the track ids noted for a playlist.
func notedSongs(ctx context.Context, q querier, libID, playlistID string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT track_id FROM playlist_added WHERE library_id = ? AND playlist_id = ?", libID, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		have[id] = true
	}
	return have, rows.Err()
}

// noteChanges says whether noting p would write anything.
func noteChanges(p source.Playlist, have map[string]bool) bool {
	if !p.Partial && !have[""] {
		return true
	}
	keep := map[string]bool{"": true}
	for _, t := range p.Tracks {
		if !validID(t.ID) {
			continue
		}
		if !have[t.ID] {
			return true
		}
		keep[t.ID] = true
	}
	if p.Partial {
		return false
	}
	for id := range have {
		if !keep[id] {
			return true
		}
	}
	return false
}

// What an undo of the app's own removal may need is remembered this long, for
// this many songs in all.
const (
	goneFor = 5 * time.Minute
	maxGone = 2000
)

type goneSong struct{ lib, playlist, track string }

// goneRow is the row in playlist_added of a song the app removed.
type goneRow struct {
	added, seen int64
	track       string
	// undone says an undo put the song back.
	undone bool
	at     time.Time
}

// forgetGone drops the songs that match, and those remembered too long.
func (s *Store) forgetGone(match func(goneSong) bool) {
	s.goneMu.Lock()
	defer s.goneMu.Unlock()
	maps.DeleteFunc(s.gone, func(k goneSong, r goneRow) bool { return time.Since(r.at) >= goneFor || match(k) })
}

// undone is the row of a song an undo put back, if it is still remembered.
func (s *Store) undone(k goneSong) (goneRow, bool) {
	s.goneMu.Lock()
	defer s.goneMu.Unlock()
	r, ok := s.gone[k]
	return r, ok && r.undone && time.Since(r.at) < goneFor
}

// rememberRemoval keeps the rows of songs the app is about to remove.
func (s *Store) rememberRemoval(ctx context.Context, libID, playlistID string, ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT track_id, added, seen, track FROM playlist_added
		WHERE library_id = ? AND playlist_id = ? AND track_id IN (SELECT value FROM json_each(?)) AND track_id <> ''`,
		libID, playlistID, string(data))
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[string]goneRow{}
	for rows.Next() {
		var id string
		var r goneRow
		if err := rows.Scan(&id, &r.added, &r.seen, &r.track); err != nil {
			return err
		}
		found[id] = r
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.forgetGone(func(goneSong) bool { return false })
	s.goneMu.Lock()
	defer s.goneMu.Unlock()
	if s.gone == nil {
		s.gone = map[goneSong]goneRow{}
	}
	now := time.Now()
	for _, id := range ids {
		k := goneSong{libID, playlistID, id}
		r, ok := found[id]
		// A read of an older list may have dropped the row since the last undo.
		if !ok {
			if r, ok = s.gone[k]; !ok {
				continue
			}
		}
		r.undone, r.at = false, now
		s.gone[k] = r
	}
	if over := len(s.gone) - maxGone; over > 0 {
		keys := slices.SortedFunc(maps.Keys(s.gone), func(a, b goneSong) int { return s.gone[a].at.Compare(s.gone[b].at) })
		for _, k := range keys[:over] {
			delete(s.gone, k)
		}
	}
	return nil
}

// undoRemoval marks the songs as put back, so that a read which then finds one
// new notes it as it was, and writes back the rows that are gone or were noted
// anew meanwhile.
func (s *Store) undoRemoval(ctx context.Context, libID, playlistID string, ids []string) error {
	rows := map[string]goneRow{}
	s.goneMu.Lock()
	for _, id := range ids {
		k := goneSong{libID, playlistID, id}
		if r, ok := s.gone[k]; ok && time.Since(r.at) < goneFor {
			r.undone, r.at = true, time.Now()
			s.gone[k], rows[id] = r, r
		}
	}
	s.goneMu.Unlock()
	for id, r := range rows {
		if _, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO playlist_added (library_id, playlist_id, track_id, added, seen, track) VALUES (?, ?, ?, ?, ?, ?)",
			libID, playlistID, id, r.added, r.seen, r.track); err != nil {
			return err
		}
	}
	return nil
}

// RememberRemoval is told of songs the app is about to remove from a server
// playlist, for UndoRemoval.
func (m *Manager) RememberRemoval(ctx context.Context, lib, playlistID string, ids []string) {
	if err := m.store.rememberRemoval(ctx, lib, playlistID, ids); err != nil {
		log.Warnf("library %s: remember playlist dates: %v", lib, err)
	}
}

// UndoRemoval is told of songs an undo put back into a server playlist: they
// keep the dates they had.
func (m *Manager) UndoRemoval(ctx context.Context, lib, playlistID string, ids []string) {
	if err := m.store.undoRemoval(ctx, lib, playlistID, ids); err != nil {
		log.Warnf("library %s: restore playlist dates: %v", lib, err)
	}
}

// ForgetRemoval drops what is remembered of songs added by hand, which are
// new, or of a whole playlist with nil ids.
func (m *Manager) ForgetRemoval(lib, playlistID string, ids []string) {
	m.store.forgetGone(func(k goneSong) bool {
		return k.lib == lib && k.playlist == playlistID && (ids == nil || slices.Contains(ids, k.track))
	})
}

// datePlaylist fills in when each track came into the playlist; a track
// without a row has unknown.
func (s *Store) datePlaylist(ctx context.Context, libID, playlistID string, tracks []source.Track, unknown int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT track_id, coalesce(nullif(added, 0), seen) FROM playlist_added
		WHERE library_id = ? AND playlist_id = ? AND track_id <> ''`, libID, playlistID)
	if err != nil {
		return err
	}
	defer rows.Close()
	at := map[string]int64{}
	for rows.Next() {
		var id string
		var when int64
		if err := rows.Scan(&id, &when); err != nil {
			return err
		}
		at[id] = when
	}
	for i := range tracks {
		tracks[i].PlaylistAddedAt = source.Date(cmp.Or(at[tracks[i].ID], unknown))
	}
	return rows.Err()
}

func (s *Store) notedPlaylist(ctx context.Context, libID, playlistID string) bool {
	var noted bool
	_ = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM playlist_added WHERE library_id = ? AND playlist_id = ?)",
		libID, playlistID).Scan(&noted)
	return noted
}

// KeepNotedPlaylists forgets the playlists of a library that aren't in ids. It
// takes no write lock when there are none.
func (s *Store) KeepNotedPlaylists(ctx context.Context, libID string, ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	s.forgetGone(func(k goneSong) bool { return k.lib == libID && !slices.Contains(ids, k.playlist) })
	const others = " FROM playlist_added WHERE library_id = ? AND playlist_id NOT IN (SELECT value FROM json_each(?))"
	var stale bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1"+others+")", libID, string(data)).Scan(&stale); err != nil || !stale {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE"+others, libID, string(data))
	return err
}

// PlaylistsListed keeps which playlists the account's own list has, and drops
// the dates of those gone from it. An empty list is no proof of that, as a
// server in trouble can answer so; without dates of its own a source's walk
// does the dropping.
func (m *Manager) PlaylistsListed(ctx context.Context, lib string, ids []string) {
	if src, err := m.get(lib); err == nil && len(ids) > 0 {
		if _, undated := src.(source.Undated); !undated {
			if err := m.store.KeepNotedPlaylists(ctx, lib, ids); err != nil {
				log.Warnf("library %s: note playlists: %v", lib, err)
			}
		}
	}
	listed := make(map[string]bool, len(ids))
	for _, id := range ids {
		listed[id] = true
	}
	m.listedMu.Lock()
	defer m.listedMu.Unlock()
	if m.listed == nil {
		m.listed = map[string]map[string]bool{}
	}
	m.listed[lib] = listed
}

// DatePlaylist notes a server playlist a client just read and fills in when
// each of its tracks came into it. It changes p in place, so a cached value
// must be copied first. A read-only playlist is noted only if the account
// lists it: catalog playlists and mixes that are just opened leave nothing.
func (m *Manager) DatePlaylist(ctx context.Context, lib string, p *source.Playlist) {
	if !validID(p.ID) {
		return
	}
	m.listedMu.Lock()
	listed := m.listed[lib][p.ID]
	m.listedMu.Unlock()
	// unknown dates the new songs of a playlist whose note failed
	var unknown int64
	if src, err := m.get(lib); err == nil && (!p.ReadOnly || listed || m.store.notedPlaylist(ctx, lib, p.ID)) {
		_, undated := src.(source.Undated)
		now := time.Now().Unix()
		if err := m.store.NotePlaylist(ctx, lib, *p, now, undated && !p.ReadOnly); err != nil {
			log.Warnf("library %s: note playlist: %v", lib, err)
			unknown = now
		}
	}
	if err := m.store.datePlaylist(ctx, lib, p.ID, p.Tracks, unknown); err != nil {
		log.Warnf("library %s: playlist dates: %v", lib, err)
	}
}
