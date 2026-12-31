// Package playlists keeps the player's own playlists. Each item is a
// library+id ref plus a copy of the track as added, so a playlist still lists
// while its libraries are offline.
package playlists

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Each entry upgrades the schema by one version; never edit a shipped entry.
var migrations = []string{
	`CREATE TABLE playlists (
		id      TEXT PRIMARY KEY,
		name    TEXT NOT NULL,
		cover   TEXT NOT NULL DEFAULT '{"type":"auto"}',
		created INTEGER NOT NULL,
		updated INTEGER NOT NULL
	);
	CREATE TABLE items (
		playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
		pos         INTEGER NOT NULL,
		library_id  TEXT NOT NULL,
		track_id    TEXT NOT NULL,
		duration    REAL NOT NULL DEFAULT 0,
		cover_id    TEXT NOT NULL DEFAULT '',
		track       TEXT NOT NULL,
		PRIMARY KEY (playlist_id, pos)
	);`,
	`CREATE TABLE item_artists (
		playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
		pos         INTEGER NOT NULL,
		library_id  TEXT NOT NULL,
		artist_id   TEXT NOT NULL,
		name        TEXT NOT NULL
	);
	CREATE INDEX item_artists_id ON item_artists (library_id, artist_id);
	CREATE INDEX item_artists_name ON item_artists (name);
	CREATE INDEX item_artists_item ON item_artists (playlist_id, pos);`,
	// A shape cover once took #rrggbb, which the UI never drew; it becomes auto.
	`UPDATE playlists SET cover = '{"type":"auto"}'
		WHERE CASE WHEN json_valid(cover) THEN json_extract(cover, '$.type') = 'shape'
			AND coalesce(json_extract(cover, '$.accent'), '') NOT IN
			('red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink') ELSE 0 END;`,
	// Folders hold playlists of any library; library_id is '' for a local one.
	`CREATE TABLE folders (
		id   TEXT PRIMARY KEY,
		name TEXT NOT NULL
	);
	CREATE TABLE folder_items (
		library_id  TEXT NOT NULL,
		playlist_id TEXT NOT NULL,
		folder_id   TEXT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
		PRIMARY KEY (library_id, playlist_id)
	);`,
	// gone: its library last listed its playlists without this one
	`ALTER TABLE folder_items ADD COLUMN gone INTEGER NOT NULL DEFAULT 0;`,
	// When an item was added; those from before are as old as their playlist.
	`ALTER TABLE items ADD COLUMN added INTEGER NOT NULL DEFAULT 0;
	UPDATE items SET added = coalesce((SELECT created FROM playlists p WHERE p.id = items.playlist_id), 0);`,
}

const (
	// Kind marks local playlists apart from server ones in the shared shape.
	Kind = "local"

	MaxItems = 20000
	mosaic   = 4
)

// Cover is a playlist's picture: "auto" (a mosaic of its first albums),
// "art" (one track's cover) or "shape" (an accent name and a shape name).
type Cover struct {
	Type    string `json:"type"`
	Library string `json:"library,omitempty"`
	ID      string `json:"id,omitempty"`
	Accent  string `json:"accent,omitempty"`
	Shape   string `json:"shape,omitempty"`
}

var (
	// The UI's accent slots, which follow the theme in light and dark; the migration above lists them too.
	accents = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"}
	shapeRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
)

func (c Cover) validate() error {
	switch c.Type {
	case "auto":
		if c != (Cover{Type: "auto"}) {
			return errors.New("an auto cover takes no other fields")
		}
	case "art":
		if c.Library == "" || c.ID == "" || c.Accent != "" || c.Shape != "" ||
			source.Clean(c.Library) != c.Library || source.Clean(c.ID) != c.ID {
			return errors.New("an art cover needs the library and id of a track")
		}
	case "shape":
		if !slices.Contains(accents, c.Accent) || !shapeRe.MatchString(c.Shape) || c.Library != "" || c.ID != "" {
			return fmt.Errorf("a shape cover needs a shape and an accent: %s", strings.Join(accents, ", "))
		}
	default:
		return errors.New("cover type must be auto, art or shape")
	}
	return nil
}

// CoverRef is one tile of an auto cover.
type CoverRef struct {
	Library string `json:"library"`
	CoverID string `json:"coverId"`
}

// Playlist has the fields of a server playlist plus its cover. Library is
// empty: a local playlist belongs to no library.
type Playlist struct {
	Library    string         `json:"library"`
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	TrackCount int            `json:"trackCount"`
	Duration   float64        `json:"duration"`
	ReadOnly   bool           `json:"readOnly"`
	Cover      Cover          `json:"cover"`
	Mosaic     []CoverRef     `json:"mosaic"`
	Created    int64          `json:"created"`
	Updated    int64          `json:"updated"`
	Tracks     []source.Track `json:"tracks,omitempty"`
}

type Store struct {
	db *library.DB
	// removed remembers the dates of removed items, so that taking a removal
	// back keeps them.
	mu      sync.Mutex
	removed map[string][]removedItem
}

type removedItem struct {
	ref source.Ref
	pos int
	at  int64
}

func Open(ctx context.Context, path string) (*Store, error) {
	db, err := library.OpenDB(ctx, path, migrations)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.indexArtists(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// indexArtists fills item_artists for the items that have no rows yet,
// which after the migration that added the table is all of them.
func (s *Store) indexArtists(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT playlist_id, pos, library_id, track FROM items i WHERE NOT EXISTS
		(SELECT 1 FROM item_artists a WHERE a.playlist_id = i.playlist_id AND a.pos = i.pos)`)
	if err != nil {
		return err
	}
	type item struct {
		playlist string
		pos      int
		t        source.Track
	}
	var todo []item
	for rows.Next() {
		var it item
		var data string
		if err := rows.Scan(&it.playlist, &it.pos, &it.t.Library, &data); err != nil {
			rows.Close()
			return err
		}
		lib := it.t.Library
		_ = json.Unmarshal([]byte(data), &it.t)
		it.t.Library = lib
		todo = append(todo, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(todo) == 0 {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range todo {
		if err := insertArtists(ctx, tx, it.playlist, it.pos, it.t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func insertItem(ctx context.Context, tx *sql.Tx, playlist string, pos int, t source.Track) error {
	t.Unavailable, t.UnavailableCode = "", ""
	added := t.PlaylistAddedAt
	t.PlaylistAddedAt = 0 // the column holds it
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO items (playlist_id, pos, library_id, track_id, duration, cover_id, track, added)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, playlist, pos, t.Library, t.ID, t.Duration, t.CoverID, string(data), added); err != nil {
		return err
	}
	return insertArtists(ctx, tx, playlist, pos, t)
}

// insertArtists indexes one item by every artist it credits. Every item gets
// at least one row, so indexArtists can tell an indexed item from a new one.
func insertArtists(ctx context.Context, tx *sql.Tx, playlist string, pos int, t source.Track) error {
	main := ""
	if len(t.Artists) == 0 {
		main = strings.ToLower(source.Clean(t.Artist))
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)", playlist, pos, t.Library, t.ArtistID, main); err != nil {
		return err
	}
	for _, a := range t.Artists {
		if _, err := tx.ExecContext(ctx, "INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)",
			playlist, pos, t.Library, a.ID, strings.ToLower(source.Clean(a.Name))); err != nil {
			return err
		}
	}
	return nil
}

// ArtistMatches counts, per playlist, the tracks of artist id in library lib
// and, with a name, the tracks of any library credited to that name.
func (s *Store) ArtistMatches(ctx context.Context, lib, id, name string) (map[string]int, error) {
	name = strings.ToLower(source.Clean(name))
	rows, err := s.db.QueryContext(ctx, `SELECT playlist_id, count(DISTINCT pos) FROM item_artists
		WHERE (? <> '' AND library_id = ? AND artist_id = ?) OR (? <> '' AND name = ?) GROUP BY playlist_id`,
		id, lib, id, name, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var pl string
		var n int
		if err := rows.Scan(&pl, &n); err != nil {
			return nil, err
		}
		out[pl] = n
	}
	return out, rows.Err()
}

// Holds says whether any playlist lists the track.
func (s *Store) Holds(ctx context.Context, libID, trackID string) bool {
	var held bool
	_ = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM items WHERE library_id = ? AND track_id = ?)", libID, trackID).Scan(&held)
	return held
}

func (s *Store) Close() error { return s.db.Close() }

func cleanName(name string) (string, error) {
	name = source.Clean(name)
	if name == "" {
		return "", errors.New("a playlist needs a name")
	}
	return name, nil
}

func (s *Store) List(ctx context.Context) ([]Playlist, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, p.cover, p.created, p.updated,
		(SELECT count(*) FROM items i WHERE i.playlist_id = p.id),
		(SELECT coalesce(sum(duration), 0) FROM items i WHERE i.playlist_id = p.id)
		FROM playlists p ORDER BY p.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	out := []Playlist{}
	for rows.Next() {
		p := Playlist{Kind: Kind}
		var cover string
		if err := rows.Scan(&p.ID, &p.Name, &cover, &p.Created, &p.Updated, &p.TrackCount, &p.Duration); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(cover), &p.Cover)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Mosaic, err = s.mosaic(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// mosaic is the covers of the first albums in a playlist, for an auto cover.
func (s *Store) mosaic(ctx context.Context, id string) ([]CoverRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT library_id, cover_id FROM items WHERE playlist_id = ? AND cover_id <> ''
		GROUP BY library_id, cover_id ORDER BY min(pos) LIMIT ?`, id, mosaic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CoverRef{}
	for rows.Next() {
		var c CoverRef
		if err := rows.Scan(&c.Library, &c.CoverID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// coverItems is a playlist's items as far as their covers go, in order.
func (s *Store) coverItems(ctx context.Context, id string) ([]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library_id, track_id, cover_id FROM items WHERE playlist_id = ? ORDER BY pos", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []source.Track
	for rows.Next() {
		var t source.Track
		if err := rows.Scan(&t.Library, &t.ID, &t.CoverID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Get returns a playlist with its tracks as stored.
func (s *Store) Get(ctx context.Context, id string) (Playlist, error) {
	list, err := s.List(ctx)
	if err != nil {
		return Playlist{}, err
	}
	i := slices.IndexFunc(list, func(p Playlist) bool { return p.ID == id })
	if i < 0 {
		return Playlist{}, fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	p := list[i]
	p.Tracks, err = s.tracks(ctx, s.db, id)
	return p, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) tracks(ctx context.Context, q querier, id string) ([]source.Track, error) {
	rows, err := q.QueryContext(ctx, "SELECT library_id, track_id, track, added FROM items WHERE playlist_id = ? ORDER BY pos", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Track{}
	for rows.Next() {
		var lib, tid, data string
		var added int64
		if err := rows.Scan(&lib, &tid, &data, &added); err != nil {
			return nil, err
		}
		var t source.Track
		_ = json.Unmarshal([]byte(data), &t)
		// The ref columns are the truth; the copy is only for display.
		t.Library, t.ID, t.PlaylistAddedAt = lib, tid, added
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, name string, tracks []source.Track) (Playlist, error) {
	return s.CreateWithID(ctx, source.NewID(), name, tracks)
}

// CreateWithID is Create for a playlist whose id is already chosen, as an
// import does so that the same playlist isn't added twice. It fails when the
// id is taken.
func (s *Store) CreateWithID(ctx context.Context, id, name string, tracks []source.Track) (Playlist, error) {
	name, err := cleanName(name)
	if err != nil {
		return Playlist{}, err
	}
	err = s.edit(ctx, id, func(tx *sql.Tx, _ []source.Track) ([]source.Track, error) {
		_, err := tx.ExecContext(ctx, "INSERT INTO playlists (id, name, created, updated) VALUES (?, ?, unixepoch(), unixepoch())", id, name)
		return addedNow(tracks), err
	})
	if err != nil {
		return Playlist{}, err
	}
	return s.Get(ctx, id)
}

// addedNow is a copy of tracks that come into a playlist now.
func addedNow(tracks []source.Track) []source.Track {
	out := slices.Clone(tracks)
	now := time.Now().Unix()
	for i := range out {
		out[i].PlaylistAddedAt = now
	}
	return out
}

func (s *Store) Rename(ctx context.Context, id, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	return s.update(ctx, id, "name = ?", name)
}

func (s *Store) SetCover(ctx context.Context, id string, c Cover) error {
	if err := c.validate(); err != nil {
		return err
	}
	data, _ := json.Marshal(c)
	return s.update(ctx, id, "cover = ?", string(data))
}

func (s *Store) update(ctx context.Context, id, set string, arg any) error {
	res, err := s.db.ExecContext(ctx, "UPDATE playlists SET "+set+", updated = unixepoch() WHERE id = ?", arg, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if err := s.MovePlaylist(ctx, "", id, ""); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.removed, id)
	s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, "DELETE FROM playlists WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	return nil
}

// Add inserts tracks at position at, or appends them when at is negative
// or past the end.
func (s *Store) Add(ctx context.Context, id string, tracks []source.Track, at int) error {
	return s.insert(ctx, id, addedNow(tracks), at)
}

// Restore is Add for tracks of a removal taken back: they keep the dates they
// had, as far as the removal is still remembered.
func (s *Store) Restore(ctx context.Context, id string, tracks []source.Track, at int) error {
	tracks = addedNow(tracks)
	s.mu.Lock()
	for i := range tracks {
		ref, gone := tracks[i].Ref(), s.removed[id]
		// The item from this place, else the one removed last.
		found := -1
		for n, r := range gone {
			if r.ref == ref && (found < 0 || r.pos == at+i || gone[found].pos != at+i) {
				found = n
			}
		}
		if found >= 0 {
			tracks[i].PlaylistAddedAt = gone[found].at
			s.removed[id] = slices.Delete(gone, found, found+1)
		}
	}
	s.mu.Unlock()
	return s.insert(ctx, id, tracks, at)
}

func (s *Store) insert(ctx context.Context, id string, tracks []source.Track, at int) error {
	return s.edit(ctx, id, func(_ *sql.Tx, cur []source.Track) ([]source.Track, error) {
		if at < 0 || at > len(cur) {
			at = len(cur)
		}
		return slices.Insert(cur, at, tracks...), nil
	})
}

// Remove drops the items at the given positions (before the edit) and returns
// the tracks they held.
func (s *Store) Remove(ctx context.Context, id string, positions []int) (gone []source.Track, err error) {
	var removed []removedItem
	err = s.edit(ctx, id, func(_ *sql.Tx, cur []source.Track) ([]source.Track, error) {
		drop := map[int]bool{}
		for _, p := range positions {
			if p < 0 || p >= len(cur) {
				return nil, fmt.Errorf("position %d is not in the playlist", p)
			}
			drop[p] = true
		}
		gone, removed = nil, nil
		out := make([]source.Track, 0, len(cur))
		for i, t := range cur {
			if drop[i] {
				gone = append(gone, t)
				removed = append(removed, removedItem{t.Ref(), i, t.PlaylistAddedAt})
			} else {
				out = append(out, t)
			}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.removed == nil {
		s.removed = map[string][]removedItem{}
	}
	all := append(s.removed[id], removed...)
	s.removed[id] = all[max(0, len(all)-MaxItems):]
	return gone, nil
}

func (s *Store) Move(ctx context.Context, id string, from, to int) error {
	return s.edit(ctx, id, func(_ *sql.Tx, cur []source.Track) ([]source.Track, error) {
		if from < 0 || from >= len(cur) || to < 0 || to >= len(cur) {
			return nil, fmt.Errorf("positions must be 0 to %d", len(cur)-1)
		}
		t := cur[from]
		cur = slices.Delete(cur, from, from+1)
		return slices.Insert(cur, to, t), nil
	})
}

// Fill writes the items fill returns other than they are, and says whether
// there were any. It isn't an edit of the user's: the playlist's time stays.
func (s *Store) Fill(ctx context.Context, id string, fill func(source.Track) (source.Track, bool)) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	cur, err := s.tracks(ctx, tx, id)
	if err != nil {
		return false, err
	}
	changed := false
	for i, t := range cur {
		next, ok := fill(t)
		next.PlaylistAddedAt = t.PlaylistAddedAt
		if !ok || sameItem(t, next) {
			continue
		}
		for _, table := range []string{"items", "item_artists"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE playlist_id = ? AND pos = ?", id, i); err != nil {
				return false, err
			}
		}
		if err := insertItem(ctx, tx, id, i, next); err != nil {
			return false, err
		}
		changed = true
	}
	if changed {
		return true, tx.Commit()
	}
	var there int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM playlists WHERE id = ?", id).Scan(&there)
	if errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	return false, err
}

func sameItem(a, b source.Track) bool {
	x, errx := json.Marshal(a)
	y, erry := json.Marshal(b)
	return errx == nil && erry == nil && bytes.Equal(x, y)
}

var errEdited = errors.New("the playlist changed")

// Replace puts tracks in a playlist's place if it still holds exactly the
// tracks with the ids had, and says whether it did.
func (s *Store) Replace(ctx context.Context, id string, had []string, tracks []source.Track) (bool, error) {
	err := s.edit(ctx, id, func(_ *sql.Tx, cur []source.Track) ([]source.Track, error) {
		if !slices.EqualFunc(cur, had, func(t source.Track, id string) bool { return t.ID == id }) {
			return nil, errEdited
		}
		// What stays keeps its date, each occurrence its own.
		dates := map[source.Ref][]int64{}
		for _, t := range cur {
			dates[t.Ref()] = append(dates[t.Ref()], t.PlaylistAddedAt)
		}
		next := addedNow(tracks)
		for i := range next {
			if d := dates[next[i].Ref()]; len(d) > 0 {
				next[i].PlaylistAddedAt, dates[next[i].Ref()] = d[0], d[1:]
			}
		}
		return next, nil
	})
	if errors.Is(err, errEdited) {
		return false, nil
	}
	return err == nil, err
}

// edit rewrites a playlist's items in one transaction: fn gets the current
// tracks and returns the new list.
func (s *Store) edit(ctx context.Context, id string, fn func(tx *sql.Tx, cur []source.Track) ([]source.Track, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := s.tracks(ctx, tx, id)
	if err != nil {
		return err
	}
	next, err := fn(tx, cur)
	if err != nil {
		return err
	}
	if len(next) > MaxItems {
		return fmt.Errorf("a playlist holds at most %d tracks", MaxItems)
	}
	res, err := tx.ExecContext(ctx, "UPDATE playlists SET updated = unixepoch() WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM items WHERE playlist_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM item_artists WHERE playlist_id = ?", id); err != nil {
		return err
	}
	for i, t := range next {
		if err := insertItem(ctx, tx, id, i, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}
