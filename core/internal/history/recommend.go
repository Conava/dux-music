package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// recommendTables are what the app's own recommendations keep. Days are
// numbered like those of suggestions.
const recommendTables = `
-- What the user said about an artist, by the name every library knows it by.
-- A time of 0 says it isn't so.
CREATE TABLE artist_choices (
	key       TEXT PRIMARY KEY,
	library   TEXT NOT NULL,
	artist_id TEXT NOT NULL,
	artist    TEXT NOT NULL,
	less_at   INTEGER NOT NULL,
	hidden_at INTEGER NOT NULL,
	-- the two before the last choice, for undo
	less_before   INTEGER NOT NULL,
	hidden_before INTEGER NOT NULL
) WITHOUT ROWID;
-- How many requests recommendations made on a day and which services failed.
-- It says nothing of what was asked, so it is kept whatever else is recorded.
CREATE TABLE recommend_requests (
	day      INTEGER PRIMARY KEY,
	requests INTEGER NOT NULL,
	failed   TEXT NOT NULL
);
-- The shelves as they were put together for a day.
CREATE TABLE recommended (
	day   INTEGER NOT NULL,
	shelf TEXT NOT NULL,
	items TEXT NOT NULL,
	PRIMARY KEY (day, shelf)
) WITHOUT ROWID;
-- What a service answered about a seed, so it isn't asked again.
CREATE TABLE similar_lists (
	source  TEXT NOT NULL,
	library TEXT NOT NULL,
	seed    TEXT NOT NULL,
	at      INTEGER NOT NULL,
	items   TEXT NOT NULL,
	PRIMARY KEY (source, library, seed)
) WITHOUT ROWID;`

// Heard is one listen as a ranking reads it.
type Heard struct {
	// Track and Origin are keys of HeardTracks and HeardOrigins; Origin is 0
	// when nothing said.
	Track, Origin int64
	// At is the start in unix seconds, Local the same moment on the local clock.
	At, Local int64
	// Seconds is -1 for a listen whose length wasn't kept or that still runs.
	Seconds, Duration                       float64
	Counted, Auto, Added, Shuffle, Imported bool
	// Began and End are the words of player, "" for unknown.
	Began, End string
}

func word(words []string, code sql.NullInt64) string {
	if code.Int64 <= 0 || code.Int64 >= int64(len(words)) {
		return ""
	}
	return words[code.Int64]
}

// EachHeard calls fn with every listen, oldest first.
func (s *Store) EachHeard(ctx context.Context, fn func(Heard)) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id, track, source, utc_offset, counted, heard, duration, began, ended, flags FROM listens ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	loc := s.zone()
	for rows.Next() {
		var h Heard
		var id int64
		var origin, offset, heard, duration, began, ended sql.NullInt64
		var flags int
		if err := rows.Scan(&id, &h.Track, &origin, &offset, &h.Counted, &heard, &duration, &began, &ended, &flags); err != nil {
			return err
		}
		h.At, h.Origin, h.Seconds, h.Duration = id/perSecond, origin.Int64, -1, float64(duration.Int64)
		if heard.Valid {
			h.Seconds = float64(heard.Int64)
		}
		east := offset.Int64 * 60
		if !offset.Valid {
			_, zone := time.Unix(h.At, 0).In(loc).Zone()
			east = int64(zone)
		}
		h.Local = h.At + east
		h.Auto, h.Added, h.Shuffle, h.Imported = flags&flagAuto != 0, flags&flagAdded != 0, flags&flagShuffle != 0, flags&flagImported != 0
		h.Began, h.End = word(beganCodes, began), word(endCodes, ended)
		fn(h)
	}
	return rows.Err()
}

// HeardTracks are the tracks listened to, by the key a Heard names.
func (s *Store) HeardTracks(ctx context.Context) (map[int64]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, library, track_id, album_id, track FROM tracks")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]source.Track{}
	for rows.Next() {
		var key int64
		var lib, id, album string
		var data []byte
		if err := rows.Scan(&key, &lib, &id, &album, &data); err != nil {
			return nil, err
		}
		var t source.Track
		if json.Unmarshal(data, &t) != nil || t.Title == "" {
			continue
		}
		t.Library, t.ID, t.AlbumID = lib, id, album
		out[key] = t
	}
	return out, rows.Err()
}

// HeardOrigins is what the listens were played from, by the key a Heard names.
func (s *Store) HeardOrigins(ctx context.Context) (map[int64]player.Origin, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, kind, library, ref, name, shelf FROM sources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]player.Origin{}
	for rows.Next() {
		var key int64
		var o player.Origin
		if err := rows.Scan(&key, &o.Kind, &o.Library, &o.ID, &o.Name, &o.Shelf); err != nil {
			return nil, err
		}
		out[key] = o
	}
	return out, rows.Err()
}

// ServerPlays is a server's count of a track without the plays of this device.
type ServerPlays struct {
	Track source.Track
	Count int
	// Last and Read are when it was last played there and when the count was read.
	Last, Read int64
}

// ServerPlays are the plays the servers counted that this device knows nothing of.
func (s *Store) ServerPlays(ctx context.Context) ([]ServerPlays, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.library, c.track_id, c.count - ifnull(g.n, 0), c.last, c.at, c.track FROM server_counts c
		LEFT JOIN tracks t ON t.library = c.library AND t.track_id = c.track_id
		LEFT JOIN (SELECT track, count(*) AS n FROM listens WHERE counted = 1 GROUP BY track) g ON g.track = t.id
		WHERE c.count > ifnull(g.n, 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerPlays
	for rows.Next() {
		var p ServerPlays
		var lib, id string
		var data []byte
		if err := rows.Scan(&lib, &id, &p.Count, &p.Last, &p.Read, &data); err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &p.Track) != nil {
			continue
		}
		p.Track.Library, p.Track.ID = lib, id
		out = append(out, p)
	}
	return out, rows.Err()
}

// Reaction is a favorite, rating or playlist edit as it was stored.
type Reaction struct {
	At                int64
	Library, Kind, ID string
	// What is favorite, rating or playlist.
	What  string
	Value int
}

// Reactions are all of them, oldest first.
func (s *Store) Reactions(ctx context.Context) ([]Reaction, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT at, library, kind, id, what, value FROM reactions ORDER BY at, rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reaction
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.At, &r.Library, &r.Kind, &r.ID, &r.What, &r.Value); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SuggestionDay is what happened to one item on one shelf on a day.
type SuggestionDay struct {
	Day                                     int
	Shelf, Library, Kind, ID                string
	ArtistID, Artist                        string
	Shown, Opened, Played, Rejected, Passed bool
	Row                                     int
}

// SuggestionDays are the stored days, oldest first.
func (s *Store) SuggestionDays(ctx context.Context) ([]SuggestionDay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, shelf, library, kind, id, max(artist_id), max(artist),
			max(shown) > 0, max(opened) > 0, max(played) > 0, max(rejected) > 0, max(passed) > 0, min("row")
		FROM suggestions GROUP BY day, shelf, library, kind, id ORDER BY day`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SuggestionDay
	for rows.Next() {
		var d SuggestionDay
		if err := rows.Scan(&d.Day, &d.Shelf, &d.Library, &d.Kind, &d.ID, &d.ArtistID, &d.Artist, &d.Shown, &d.Opened, &d.Played, &d.Rejected, &d.Passed, &d.Row); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ArtistChoice is what the user said about an artist; a time of 0 says it isn't so.
type ArtistChoice struct {
	// Key tells the artist apart in every library.
	Key                       string
	Library, ArtistID, Artist string
	LessAt, HiddenAt          int64
	// The two before the last choice.
	LessBefore, HiddenBefore int64
}

func (s *Store) ArtistChoices(ctx context.Context) ([]ArtistChoice, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key, library, artist_id, artist, less_at, hidden_at, less_before, hidden_before FROM artist_choices ORDER BY key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArtistChoice
	for rows.Next() {
		var c ArtistChoice
		if err := rows.Scan(&c.Key, &c.Library, &c.ArtistID, &c.Artist, &c.LessAt, &c.HiddenAt, &c.LessBefore, &c.HiddenBefore); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChooseArtist replaces what is stored about c's artist, or removes it when
// nothing is left. Clear keeps it: it is a setting, not something recorded.
func (s *Store) ChooseArtist(ctx context.Context, c ArtistChoice) error {
	if c.LessAt == 0 && c.HiddenAt == 0 && c.LessBefore == 0 && c.HiddenBefore == 0 {
		_, err := s.db.ExecContext(ctx, "DELETE FROM artist_choices WHERE key = ?", c.Key)
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO artist_choices VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		c.Key, c.Library, c.ArtistID, c.Artist, c.LessAt, c.HiddenAt, c.LessBefore, c.HiddenBefore)
	return err
}

// Recommended is one shelf of a day; Items is JSON.
type Recommended struct {
	Day   int
	Shelf string
	Items []byte
}

// Recommended are the shelves kept since day, newest first.
func (s *Store) Recommended(ctx context.Context, since int) ([]Recommended, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT day, shelf, items FROM recommended WHERE day >= ? ORDER BY day DESC, shelf", since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recommended
	for rows.Next() {
		var r Recommended
		if err := rows.Scan(&r.Day, &r.Shelf, &r.Items); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ErrCleared refuses what was worked out from a history deleted since.
var ErrCleared = errors.New("the history was deleted meanwhile")

// Generation changes when the history is deleted. Ask before reading what is
// passed to KeepRecommended or KeepSimilarList later.
func (s *Store) Generation() int {
	s.writing.Lock()
	defer s.writing.Unlock()
	return s.cleared
}

// KeepRecommended replaces these shelves and drops the days before since. With
// recording of suggestions off it stores nothing.
func (s *Store) KeepRecommended(ctx context.Context, generation int, shelves []Recommended, since int) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.cleared != generation {
		return ErrCleared
	}
	if _, on := s.recording(); !on {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM recommended WHERE day < ?", since); err != nil {
		return err
	}
	for _, r := range shelves {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO recommended VALUES (?, ?, ?)", r.Day, r.Shelf, r.Items); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SimilarList is what a service said about a seed; Items is JSON.
type SimilarList struct {
	Source, Library, Seed string
	At                    int64
	Items                 []byte
}

// SimilarLists are all lists read since then.
func (s *Store) SimilarLists(ctx context.Context, since time.Time) ([]SimilarList, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT source, library, seed, at, items FROM similar_lists WHERE at >= ?", since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SimilarList
	for rows.Next() {
		var l SimilarList
		if err := rows.Scan(&l.Source, &l.Library, &l.Seed, &l.At, &l.Items); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// maxSimilarLists bounds the lists kept.
const maxSimilarLists = 2000

// KeepSimilarList stores l and drops the oldest beyond maxSimilarLists. A list
// tells what was heard and suggested, so it needs both recorded.
func (s *Store) KeepSimilarList(ctx context.Context, generation int, l SimilarList) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.cleared != generation {
		return ErrCleared
	}
	if _, on := s.recording(); !on {
		return nil
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO similar_lists VALUES (?, ?, ?, ?, ?)", l.Source, l.Library, l.Seed, l.At, l.Items)
	_, old := s.db.ExecContext(ctx, `DELETE FROM similar_lists WHERE (source, library, seed) IN
		(SELECT source, library, seed FROM similar_lists ORDER BY at DESC LIMIT -1 OFFSET ?)`, maxSimilarLists)
	return errors.Join(err, old)
}

// Requests is how many requests recommendations made on a day and the kinds of
// those that failed.
func (s *Store) Requests(ctx context.Context, day int) (n int, failed []string, err error) {
	var kinds string
	err = s.db.QueryRowContext(ctx, "SELECT requests, failed FROM recommend_requests WHERE day = ?", day).Scan(&n, &kinds)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, nil
	}
	return n, strings.Fields(kinds), err
}

// NoteRequests replaces what is stored about a day's requests and drops the
// days before.
func (s *Store) NoteRequests(ctx context.Context, day, n int, failed []string) error {
	if _, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO recommend_requests VALUES (?, ?, ?)", day, n, strings.Join(failed, " ")); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM recommend_requests WHERE day < ?", day)
	return err
}

// Now is the present on the listener's clock, which follows the system's zone.
func (s *Store) Now() time.Time { return s.now().In(s.zone()) }
