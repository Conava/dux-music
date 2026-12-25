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

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/similar"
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

// autoplay.mode and autoplay.signal, like the codes below.
var (
	modeCodes   = []string{"", player.ContinueSimilar, player.ContinueRandom}
	signalCodes = []string{"", similar.SignalArtist, similar.SignalCollaborator, similar.SignalGenre, similar.SignalPlaylist, similar.SignalServer}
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
// completes the row, or once at its end when it never counted, and says whether
// it did. An error means nothing was written and the call can be repeated.
func (s *Store) Record(ctx context.Context, l player.Listen) (stored bool, err error) {
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.beforeClear(l.Told) {
		// Like a stored one still running, it doesn't come back at its end.
		if l.End == "" {
			s.running = running{seq: l.Seq}
		}
		return false, nil
	}
	if on, _ := s.recording(); !on {
		// Likewise when recording is back on before it ends.
		s.running = running{seq: l.Seq}
		return false, nil
	}
	if r := s.running; l.End != "" && r.seq == l.Seq {
		flags := 0
		if l.Cast {
			flags = flagCast
		}
		_, err := s.db.ExecContext(ctx, "UPDATE listens SET heard = ?, end_pos = ?, duration = ?, ended = ?, flags = flags | ? WHERE id = ?",
			seconds(l.Heard), seconds(l.To), seconds(l.Duration), code(endCodes, l.End), flags, r.id)
		if err == nil {
			s.running = running{}
		}
		return err == nil && r.id != 0, err
	}
	id, t, moved, err := s.insert(ctx, l)
	if err != nil || id == 0 {
		return false, err
	}
	if l.End == "" {
		s.running = running{l.Seq, id}
	}
	switch {
	// The track's album changed, so its earlier plays count for the new one.
	case moved:
		// The row is stored: a failure here must not have it stored again.
		if err := s.reload(ctx); err != nil {
			log.Warnf("history: %v", err)
		}
	case l.Counted:
		s.bump(t, id/perSecond)
	}
	return true, nil
}

func (s *Store) recording() (listening, suggestions bool) {
	if s.Recording == nil {
		return true, true
	}
	return s.Recording()
}

// beforeClear says that what was told then has been deleted since; writing is
// held.
func (s *Store) beforeClear(told time.Time) bool {
	return !told.IsZero() && told.Before(s.clearedAt)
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

// freeID is the first unused id of the second that begins at ?1, or NULL.
const freeID = `SELECT COALESCE(
	(SELECT ?1 WHERE NOT EXISTS (SELECT 1 FROM listens WHERE id = ?1)),
	(SELECT a.id + 1 FROM listens a WHERE a.id >= ?1 AND a.id < ?1 + 999
		AND NOT EXISTS (SELECT 1 FROM listens b WHERE b.id = a.id + 1) ORDER BY a.id LIMIT 1))`

// insert adds a listen and returns the track as it is kept; moved says that
// is under another album than before. id is 0 when its second is full.
func (s *Store) insert(ctx context.Context, l player.Listen) (id int64, t source.Track, moved bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, t, false, err
	}
	defer tx.Rollback()
	var free sql.NullInt64
	if err := tx.QueryRowContext(ctx, freeID, firstID(l.Start)).Scan(&free); err != nil {
		return 0, t, false, err
	}
	if !free.Valid {
		log.Warnf("history: left out a listen: %d began in one second", perSecond)
		return 0, t, false, nil
	}
	track, t, moved, err := putTrack(ctx, tx, l.Track)
	if err != nil {
		return 0, t, false, err
	}
	var origin any
	if o := l.Origin; o.Kind != "" {
		var row int64
		err := tx.QueryRowContext(ctx, `INSERT INTO sources (kind, library, ref, name, shelf) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (kind, library, ref, shelf, CASE WHEN ref = '' THEN name ELSE '' END)
			DO UPDATE SET name = CASE WHEN excluded.name = '' THEN name ELSE excluded.name END
			RETURNING id`, source.Clean(o.Kind), source.Clean(o.Library), source.Clean(o.ID), source.Clean(o.Name), source.Clean(o.Shelf)).Scan(&row)
		if err != nil {
			return 0, t, false, err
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
	_, err = tx.ExecContext(ctx, `INSERT INTO listens (id, track, source, utc_offset, counted, heard, start_pos, end_pos, duration, began, ended, flags)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		free.Int64, track, origin, offset/60, l.Counted, heard, seconds(l.From), to, seconds(l.Duration), code(beganCodes, l.Began), ended, flags)
	if err != nil {
		return 0, t, false, err
	}
	if l.Auto && l.Why != nil {
		if err := insertWhy(ctx, tx, free.Int64, *l.Why); err != nil {
			return 0, t, false, err
		}
	}
	return free.Int64, t, moved, tx.Commit()
}

// noSnapshot stands for the track of a seed that was never listened to, until
// a listen or an import brings it.
const noSnapshot = "{}"

func insertWhy(ctx context.Context, tx *sql.Tx, listen int64, why player.Why) error {
	mode := code(modeCodes, why.Mode)
	if mode == nil {
		return nil
	}
	var seed any
	if r := why.Seed; r.Library != "" && r.ID != "" {
		if _, err := tx.ExecContext(ctx, "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, '', ?) ON CONFLICT DO NOTHING",
			r.Library, r.ID, []byte(noSnapshot)); err != nil {
			return err
		}
		var row int64
		if err := tx.QueryRowContext(ctx, "SELECT id FROM tracks WHERE library = ? AND track_id = ?", r.Library, r.ID).Scan(&row); err != nil {
			return err
		}
		seed = row
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO autoplay (listen, mode, seed, signal, policy) VALUES (?, ?, ?, ?, ?)", listen, mode, seed, code(signalCodes, why.Signal), why.Policy)
	return err
}

func snapshotOf(t source.Track) ([]byte, error) {
	t.PlayCount, t.LastPlayed = 0, 0
	return json.Marshal(t)
}

// putTrack keeps the newest snapshot of a track, filled from the one before
// where it knows less, and returns its row and what it kept.
func putTrack(ctx context.Context, tx *sql.Tx, t source.Track) (row int64, kept source.Track, moved bool, err error) {
	var album string
	var old []byte
	err = tx.QueryRowContext(ctx, "SELECT id, album_id, track FROM tracks WHERE library = ? AND track_id = ?", t.Library, t.ID).Scan(&row, &album, &old)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, t, false, err
	}
	var before source.Track
	if known && json.Unmarshal(old, &before) == nil {
		keepKnown(&t, before)
	}
	data, err := snapshotOf(t)
	if err != nil {
		return 0, t, false, err
	}
	switch {
	case !known:
		err = tx.QueryRowContext(ctx, "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?) RETURNING id",
			t.Library, t.ID, t.AlbumID, data).Scan(&row)
	case album != t.AlbumID || !bytes.Equal(old, data):
		moved = album != t.AlbumID
		_, err = tx.ExecContext(ctx, "UPDATE tracks SET album_id = ?, track = ? WHERE id = ?", t.AlbumID, data, row)
	}
	return row, t, moved, err
}

// keepKnown fills what t doesn't know from old: the same track arrives with
// and without its album, depending on the list it was played from. What
// belongs to an album stays behind when t names another one.
func keepKnown(t *source.Track, old source.Track) {
	fill := func(dst *string, src string) { *dst = cmp.Or(*dst, src) }
	// Without an id, the name tells albums apart.
	sameAlbum := t.AlbumID != "" && t.AlbumID == old.AlbumID || t.AlbumID == "" && (t.Album == "" || t.Album == old.Album)
	if sameAlbum {
		fill(&t.AlbumID, old.AlbumID)
		fill(&t.Album, old.Album)
		fill(&t.AlbumArtist, old.AlbumArtist)
		fill(&t.CoverID, old.CoverID)
		t.TrackNo = cmp.Or(t.TrackNo, old.TrackNo)
		t.DiscNo = cmp.Or(t.DiscNo, old.DiscNo)
		t.Year = cmp.Or(t.Year, old.Year)
	}
	fill(&t.Title, old.Title)
	if len(t.Artists) == 0 && (t.Artist == "" || t.Artist == old.Artist) {
		t.Artist, t.ArtistID, t.Artists = old.Artist, cmp.Or(t.ArtistID, old.ArtistID), old.Artists
	}
	fill(&t.Genre, old.Genre)
	fill(&t.Composer, old.Composer)
	fill(&t.Format, old.Format)
	t.Duration = cmp.Or(t.Duration, old.Duration)
	t.Bitrate = cmp.Or(t.Bitrate, old.Bitrate)
	t.Added = cmp.Or(t.Added, old.Added)
	t.Plays = cmp.Or(t.Plays, old.Plays)
	t.ReplayGain = cmp.Or(t.ReplayGain, old.ReplayGain)
}

// React stores a favorite or rating the user set, unless it repeats the
// item's current one.
func (s *Store) React(ctx context.Context, r ipc.Reaction) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if on, _ := s.recording(); !on || s.beforeClear(r.Told) {
		return nil
	}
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
	// importChunk is how many entries one transaction holds: listens and
	// reactions recorded meanwhile get their turn between two.
	importChunk = 2000
	// maxImportedSeconds and maxOffset drop values no listen can have.
	maxImportedSeconds = 30 * 24 * 3600
	maxOffset          = 18 * 60
	// markWindow is how far apart two imported times of one mark may be: an
	// app may have written local time once and UTC later.
	markWindow = 24 * 3600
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
// listens were new. A listen of the same track with the same start is stored
// already, and so is a mark of an item imported with a time within a day of it.
// Entries without a library, id or time, and listens under a second, are left
// out, as are listens past the 1000th of one second. It writes in chunks: after
// an error what came before stays, and importing again adds the rest. The
// caller cleans the tracks' text.
func (s *Store) Import(ctx context.Context, listens []Imported, marks []ImportedMark) (added int, err error) {
	if len(listens) > maxImport || len(marks) > maxImport {
		return 0, fmt.Errorf("an import holds at most %d listens and marks", maxImport)
	}
	s.writing.Lock()
	cleared := s.cleared
	s.writing.Unlock()

	// Newest first, so a track new to the history gets its newest snapshot;
	// one that is there keeps its own.
	order := make([]int, len(listens))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(listens[b].StartedAt, listens[a].StartedAt) })

	rows := map[string]int64{}
	marked, full := 0, 0
	for err == nil && len(order) > 0 {
		n := min(len(order), importChunk)
		err = s.importTx(ctx, cleared, func(tx *sql.Tx) (func(), error) {
			stored, left, err := importListens(ctx, tx, listens, order[:n], rows)
			return func() { added, full = added+stored, full+left }, err
		})
		order = order[n:]
	}
	for err == nil && len(marks) > 0 {
		n := min(len(marks), importChunk)
		err = s.importTx(ctx, cleared, func(tx *sql.Tx) (func(), error) {
			stored, err := importMarks(ctx, tx, marks[:n])
			return func() { marked += stored }, err
		})
		marks = marks[n:]
	}
	if full > 0 {
		log.Warnf("history: import left out %d listens: more than %d began in one second", full, perSecond)
	}
	if added == 0 && marked == 0 {
		return 0, err
	}
	s.writing.Lock()
	err = errors.Join(err, s.reload(ctx))
	s.writing.Unlock()
	if f := s.announce.Load(); f != nil {
		(*f)(map[string]any{"type": "imported"})
	}
	return added, err
}

// importTx runs one chunk in its own transaction; done counts it once it is
// stored.
func (s *Store) importTx(ctx context.Context, cleared int, chunk func(tx *sql.Tx) (done func(), err error)) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.cleared != cleared {
		return errors.New("the history was deleted during the import")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	done, err := chunk(tx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	done()
	return nil
}

// importListens stores listens[order...]; rows caches the tracks' rows, and
// full counts those left out because their second was.
func importListens(ctx context.Context, tx *sql.Tx, listens []Imported, order []int, rows map[string]int64) (added, full int, err error) {
	have, err := tx.PrepareContext(ctx, "SELECT EXISTS (SELECT 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000 AND track = ?2)")
	if err != nil {
		return 0, 0, err
	}
	defer have.Close()
	free, err := tx.PrepareContext(ctx, freeID)
	if err != nil {
		return 0, 0, err
	}
	defer free.Close()
	insert, err := tx.PrepareContext(ctx, "INSERT INTO listens (id, track, utc_offset, counted, heard, duration, flags) VALUES (?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return 0, 0, err
	}
	defer insert.Close()
	for _, i := range order {
		l := listens[i]
		t := l.Track
		if t.Library == "" || t.ID == "" || l.StartedAt <= 0 || l.StartedAt >= maxStart || !(l.Heard >= 1 && l.Heard <= maxImportedSeconds) {
			continue
		}
		if !(t.Duration > 0 && t.Duration <= maxImportedSeconds) {
			t.Duration = 0
		}
		row, ok := rows[key(t.Library, t.ID)]
		if !ok {
			data, err := snapshotOf(t)
			if err != nil {
				// A number JSON has no word for: this entry only.
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?)
				ON CONFLICT (library, track_id) DO UPDATE SET album_id = excluded.album_id, track = excluded.track
				WHERE CAST(tracks.track AS TEXT) = ?`, t.Library, t.ID, t.AlbumID, data, noSnapshot); err != nil {
				return 0, 0, err
			}
			if err := tx.QueryRowContext(ctx, "SELECT id FROM tracks WHERE library = ? AND track_id = ?", t.Library, t.ID).Scan(&row); err != nil {
				return 0, 0, err
			}
			rows[key(t.Library, t.ID)] = row
		}
		var there bool
		if err := have.QueryRowContext(ctx, firstID(l.StartedAt), row).Scan(&there); err != nil {
			return 0, 0, err
		}
		if there {
			continue
		}
		var id sql.NullInt64
		if err := free.QueryRowContext(ctx, firstID(l.StartedAt)).Scan(&id); err != nil {
			return 0, 0, err
		}
		if !id.Valid {
			full++
			continue
		}
		var offset, duration any
		if l.Offset != nil && *l.Offset >= -maxOffset && *l.Offset <= maxOffset {
			offset = *l.Offset
		}
		if t.Duration > 0 {
			duration = seconds(t.Duration)
		}
		if _, err := insert.ExecContext(ctx, id.Int64, row, offset, counts(l.Heard, t.Duration), seconds(l.Heard), duration, flagImported); err != nil {
			return 0, 0, err
		}
		added++
	}
	return added, full, nil
}

func importMarks(ctx context.Context, tx *sql.Tx, marks []ImportedMark) (added int, err error) {
	insert, err := tx.PrepareContext(ctx, `INSERT INTO reactions (at, library, kind, id, what, value, imported)
		SELECT ?1, ?2, ?3, ?4, 'favorite', 1, 1 WHERE NOT EXISTS (SELECT 1 FROM reactions
			WHERE library = ?2 AND id = ?4 AND kind = ?3 AND what = 'favorite' AND imported = 1 AND at BETWEEN ?1 - ?5 AND ?1 + ?5)`)
	if err != nil {
		return 0, err
	}
	defer insert.Close()
	for _, m := range marks {
		if m.Library == "" || m.ID == "" || m.At <= 0 || m.At >= maxStart || !source.ValidItemKind(m.Kind) {
			continue
		}
		res, err := insert.ExecContext(ctx, m.At, m.Library, m.Kind, m.ID, markWindow)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(n)
	}
	return added, nil
}
