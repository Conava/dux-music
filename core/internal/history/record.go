package history

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"time"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

// Bits of listens.flags.
const (
	flagAuto = 1 << iota
	flagAdded
	flagShuffle
	flagCast
	// flagDamaged marks a play of an earlier version whose snapshot can't be
	// read: it counts, and is left out wherever its track would be shown.
	flagDamaged
	flagImported
)

// listens.began and listens.ended are the place of the word here; NULL is
// unknown. Only append.
var (
	beganCodes = []string{"", player.BeganPicked, player.BeganAuto, player.BeganNext, player.BeganPrevious, player.BeganRestored}
	endCodes   = []string{"", player.EndPlayed, player.EndNext, player.EndPrevious, player.EndPick, player.EndRemoved, player.EndStopped, player.EndFailed, player.EndQuit}
)

func code(words []string, word string) any {
	if i := slices.Index(words, word); i > 0 {
		return i
	}
	return nil
}

// A listen's id is its start in unix seconds times perSecond, plus its place
// among the listens begun in that second: the table is then in time order and
// needs no index on the start.
const (
	perSecond = 1000
	// maxStart keeps a damaged time from overflowing an id.
	maxStart = 1 << 33
)

func firstID(start int64) int64 { return min(max(start, 0), maxStart) * perSecond }

// running is the listen stored when it counted and still to be completed; id
// is 0 once Clear has deleted it.
type running struct {
	seq uint64
	id  int64
}

// zone is the system's zone as it is now: time.Local is read once per process,
// and the daemon may outlive a journey.
func (s *Store) zone() *time.Location {
	if s.loc != nil {
		return s.loc
	}
	if os.Getenv("TZ") == "" {
		if data, err := os.ReadFile("/etc/localtime"); err == nil {
			if loc, err := time.LoadLocationFromTZData("Local", data); err == nil {
				return loc
			}
		}
	}
	return time.Local
}

func seconds(v float64) int64 { return int64(math.Round(v)) }

// Record stores a listen: once when it counts and once when it ends, which
// completes the row, or once at its end when it never counted.
func (s *Store) Record(ctx context.Context, l player.Listen) error {
	if l.End != "" {
		s.mu.Lock()
		r := s.running
		if r.seq == l.Seq {
			s.running = running{}
		}
		s.mu.Unlock()
		if r.seq == l.Seq {
			flags := 0
			if l.Cast {
				flags = flagCast
			}
			_, err := s.db.ExecContext(ctx, "UPDATE listens SET heard = ?, end_pos = ?, duration = ?, ended = ?, flags = flags | ? WHERE id = ?",
				seconds(l.Heard), seconds(l.To), seconds(l.Duration), code(endCodes, l.End), flags, r.id)
			return err
		}
	}
	id, moved, err := s.insert(ctx, l)
	if err != nil {
		return err
	}
	if l.End == "" {
		s.mu.Lock()
		s.running = running{l.Seq, id}
		s.mu.Unlock()
	}
	// The track's album changed, so its earlier plays count for the new one.
	if moved {
		return s.reload(ctx)
	}
	if l.Counted {
		s.bump(l.Track, id/perSecond)
	}
	return nil
}

func (s *Store) bump(t source.Track, when int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	add := func(m map[string]stat, id string) {
		if id == "" {
			return
		}
		st := m[key(t.Library, id)]
		st.n++
		st.last = max(st.last, when)
		m[key(t.Library, id)] = st
	}
	add(s.tracks, t.ID)
	add(s.albums, t.AlbumID)
}

// insert adds a listen; moved says its track is under another album than
// before.
func (s *Store) insert(ctx context.Context, l player.Listen) (id int64, moved bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	track, moved, err := putTrack(ctx, tx, l.Track)
	if err != nil {
		return 0, false, err
	}
	var origin any
	if o := l.Origin; o.Kind != "" {
		var row int64
		err := tx.QueryRowContext(ctx, `INSERT INTO sources (kind, library, ref, name) VALUES (?, ?, ?, ?)
			ON CONFLICT (kind, library, ref) DO UPDATE SET name = CASE WHEN excluded.name = '' THEN name ELSE excluded.name END
			RETURNING id`, source.Clean(o.Kind), source.Clean(o.Library), source.Clean(o.ID), source.Clean(o.Name)).Scan(&row)
		if err != nil {
			return 0, false, err
		}
		origin = row
	}
	flags := 0
	for bit, set := range map[int]bool{flagAuto: l.Auto, flagAdded: l.Added, flagShuffle: l.Shuffle, flagCast: l.Cast} {
		if set {
			flags |= bit
		}
	}
	// A listen still running has no heard, end and end position yet.
	var heard, to, ended any
	if l.End != "" {
		heard, to, ended = seconds(l.Heard), seconds(l.To), code(endCodes, l.End)
	}
	_, offset := time.Unix(l.Start, 0).In(s.zone()).Zone()
	err = tx.QueryRowContext(ctx, `INSERT INTO listens (id, track, source, utc_offset, counted, heard, start_pos, end_pos, duration, began, ended, flags)
		VALUES (COALESCE((SELECT MAX(id) + 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000), ?1), ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12) RETURNING id`,
		firstID(l.Start), track, origin, offset/60, l.Counted, heard, seconds(l.From), to, seconds(l.Duration), code(beganCodes, l.Began), ended, flags).Scan(&id)
	if err != nil {
		return 0, false, err
	}
	return id, moved, tx.Commit()
}

func snapshotOf(t source.Track) ([]byte, error) {
	t.PlayCount, t.LastPlayed = 0, 0
	return json.Marshal(t)
}

// putTrack keeps the newest snapshot of a track and returns its row.
func putTrack(ctx context.Context, tx *sql.Tx, t source.Track) (row int64, moved bool, err error) {
	data, err := snapshotOf(t)
	if err != nil {
		return 0, false, err
	}
	var album string
	var old []byte
	err = tx.QueryRowContext(ctx, "SELECT id, album_id, track FROM tracks WHERE library = ? AND track_id = ?", t.Library, t.ID).Scan(&row, &album, &old)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		err = tx.QueryRowContext(ctx, "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?) RETURNING id",
			t.Library, t.ID, t.AlbumID, data).Scan(&row)
	case err == nil && (album != t.AlbumID || !bytes.Equal(old, data)):
		moved = album != t.AlbumID
		_, err = tx.ExecContext(ctx, "UPDATE tracks SET album_id = ?, track = ? WHERE id = ?", t.AlbumID, data, row)
	}
	return row, moved, err
}

// React stores a favorite or rating the user set, unless it repeats the
// item's current one.
func (s *Store) React(ctx context.Context, r ipc.Reaction) error {
	add := func(what string, value int) error {
		_, err := s.db.ExecContext(ctx, `INSERT INTO reactions (at, library, kind, id, what, value)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6 WHERE ?6 IS NOT (SELECT value FROM reactions
				WHERE library = ?2 AND kind = ?3 AND id = ?4 AND what = ?5 AND imported = 0 ORDER BY rowid DESC LIMIT 1)`,
			s.now().Unix(), r.Library, r.Kind, r.ID, what, value)
		return err
	}
	if r.Favorite != nil {
		value := 0
		if *r.Favorite {
			value = 1
		}
		if err := add("favorite", value); err != nil {
			return err
		}
	}
	if r.Rating != nil {
		return add("rating", *r.Rating)
	}
	return nil
}

// maxSeenReleases bounds one artist's releases.
const maxSeenReleases = 500

// SeenReleases notes the releases found on a followed artist's page. Those
// found the first time the artist is read are the baseline: they were out
// already. The row with no album id says the artist has been read.
func (s *Store) SeenReleases(ctx context.Context, library, artistID string, albumIDs []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := s.now().Unix()
	const add = "INSERT OR IGNORE INTO releases (library, artist_id, album_id, first_seen, baseline) VALUES (?, ?, ?, ?, ?)"
	res, err := tx.ExecContext(ctx, add, library, artistID, "", at, true)
	if err != nil {
		return err
	}
	first, err := res.RowsAffected()
	if err != nil {
		return err
	}
	for _, id := range albumIDs[:min(len(albumIDs), maxSeenReleases)] {
		if _, err := tx.ExecContext(ctx, add, library, artistID, id, at, first > 0); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Imported is a listen from another app; Offset is minutes east of UTC, nil when unknown.
type Imported struct {
	Track     source.Track
	StartedAt int64 // unix s
	Offset    *int
	Heard     float64 // seconds
}

// ImportedMark is a favorite with the time it was set there.
type ImportedMark struct {
	At                int64
	Library, Kind, ID string // Kind: track|album|artist
}

const (
	maxImport = 500_000
	// maxImportedHeard and maxOffset drop values no listen can have.
	maxImportedHeard = 30 * 24 * 3600
	maxOffset        = 18 * 60
)

// counts is the rule for a listen that counts as a play: half the track or 4
// minutes heard, for tracks of 30 seconds or more (player.countPlay).
func counts(heard, duration float64) bool {
	if duration <= 0 {
		return heard >= 240
	}
	return duration >= 30 && heard >= min(duration/2, 240)
}

// Import adds listens and marks that aren't stored yet and says how many
// listens were new. A listen of the same track with the same start, and a mark
// of the same item with the same time, are stored already. Entries without a
// library, id or time, and listens under a second, are left out. The caller
// cleans the tracks' text.
func (s *Store) Import(ctx context.Context, listens []Imported, marks []ImportedMark) (added int, err error) {
	if len(listens) > maxImport || len(marks) > maxImport {
		return 0, fmt.Errorf("an import holds at most %d listens and marks", maxImport)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	have, err := tx.PrepareContext(ctx, "SELECT EXISTS (SELECT 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000 AND track = ?2)")
	if err != nil {
		return 0, err
	}
	defer have.Close()
	insert, err := tx.PrepareContext(ctx, `INSERT INTO listens (id, track, utc_offset, counted, heard, duration, flags)
		VALUES (COALESCE((SELECT MAX(id) + 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000), ?1), ?2, ?3, ?4, ?5, ?6, ?7)`)
	if err != nil {
		return 0, err
	}
	defer insert.Close()

	// Newest first, so a track new to the history gets its newest snapshot;
	// one that is there keeps its own.
	order := make([]int, len(listens))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(listens[b].StartedAt, listens[a].StartedAt) })
	rows := map[string]int64{}
	for _, i := range order {
		l := listens[i]
		t := l.Track
		if t.Library == "" || t.ID == "" || l.StartedAt <= 0 || l.StartedAt >= maxStart || !(l.Heard >= 1 && l.Heard <= maxImportedHeard) {
			continue
		}
		row, ok := rows[key(t.Library, t.ID)]
		if !ok {
			data, err := snapshotOf(t)
			if err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
				t.Library, t.ID, t.AlbumID, data); err != nil {
				return 0, err
			}
			if err := tx.QueryRowContext(ctx, "SELECT id FROM tracks WHERE library = ? AND track_id = ?", t.Library, t.ID).Scan(&row); err != nil {
				return 0, err
			}
			rows[key(t.Library, t.ID)] = row
		}
		var there bool
		if err := have.QueryRowContext(ctx, firstID(l.StartedAt), row).Scan(&there); err != nil {
			return 0, err
		}
		if there {
			continue
		}
		var offset, duration any
		if l.Offset != nil && *l.Offset >= -maxOffset && *l.Offset <= maxOffset {
			offset = *l.Offset
		}
		if t.Duration > 0 {
			duration = seconds(t.Duration)
		}
		if _, err := insert.ExecContext(ctx, firstID(l.StartedAt), row, offset, counts(l.Heard, t.Duration), seconds(l.Heard), duration, flagImported); err != nil {
			return 0, err
		}
		added++
	}
	marked, err := importMarks(ctx, tx, marks)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if added == 0 && marked == 0 {
		return 0, nil
	}
	if err := s.reload(ctx); err != nil {
		return added, err
	}
	if f := s.announce.Load(); f != nil {
		(*f)("")
	}
	return added, nil
}

func importMarks(ctx context.Context, tx *sql.Tx, marks []ImportedMark) (added int64, err error) {
	insert, err := tx.PrepareContext(ctx, `INSERT INTO reactions (at, library, kind, id, what, value, imported)
		SELECT ?1, ?2, ?3, ?4, 'favorite', 1, 1 WHERE NOT EXISTS (SELECT 1 FROM reactions
			WHERE library = ?2 AND kind = ?3 AND id = ?4 AND what = 'favorite' AND at = ?1)`)
	if err != nil {
		return 0, err
	}
	defer insert.Close()
	for _, m := range marks {
		if m.Library == "" || m.ID == "" || m.At <= 0 || !source.ValidItemKind(m.Kind) {
			continue
		}
		res, err := insert.ExecContext(ctx, m.At, m.Library, m.Kind, m.ID)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += n
	}
	return added, nil
}
