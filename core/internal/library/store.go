// Package library keeps the configured libraries and the index of local
// libraries in SQLite. Every row is keyed by library id and item id.
package library

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"modernc.org/sqlite"

	"github.com/Conava/dux-music/core/internal/loudness"
	"github.com/Conava/dux-music/core/internal/source"
)

// Each entry upgrades the schema by one version; never edit a shipped entry.
var migrations = []string{
	`CREATE TABLE libraries (
		id      TEXT PRIMARY KEY,
		kind    TEXT NOT NULL,
		name    TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		config  TEXT NOT NULL DEFAULT '{}'
	);
	-- Artists are album artists; a track's artist_id points at its album artist.
	CREATE TABLE artists (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		id         TEXT NOT NULL,
		name       TEXT NOT NULL,
		PRIMARY KEY (library_id, id)
	);
	CREATE TABLE albums (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		id         TEXT NOT NULL,
		name       TEXT NOT NULL,
		artist     TEXT NOT NULL,
		artist_id  TEXT NOT NULL,
		year       INTEGER NOT NULL DEFAULT 0,
		cover      TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (library_id, id)
	);
	CREATE TABLE tracks (
		library_id   TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		id           TEXT NOT NULL,
		path         TEXT NOT NULL,
		title        TEXT NOT NULL,
		artist       TEXT NOT NULL,
		artist_id    TEXT NOT NULL,
		album        TEXT NOT NULL,
		album_id     TEXT NOT NULL,
		album_artist TEXT NOT NULL,
		track_no     INTEGER NOT NULL DEFAULT 0,
		disc_no      INTEGER NOT NULL DEFAULT 0,
		year         INTEGER NOT NULL DEFAULT 0,
		genre        TEXT NOT NULL DEFAULT '',
		duration     REAL NOT NULL DEFAULT 0,
		size         INTEGER NOT NULL,
		mtime        INTEGER NOT NULL,
		scan_gen     INTEGER NOT NULL,
		PRIMARY KEY (library_id, id)
	);
	CREATE INDEX tracks_album ON tracks (library_id, album_id);
	CREATE INDEX tracks_artist ON tracks (library_id, artist_id);`,

	// ReplayGain tag values (NULL: no tag), the ebur128 measurement for
	// files without them, and favorites/ratings of local items. mtime 0
	// makes the next scan reread every file for its ReplayGain tags.
	`ALTER TABLE tracks ADD COLUMN rg_track_gain REAL;
	UPDATE tracks SET mtime = 0;
	ALTER TABLE tracks ADD COLUMN rg_album_gain REAL;
	ALTER TABLE tracks ADD COLUMN loudness_gain REAL;
	ALTER TABLE tracks ADD COLUMN loudness_state TEXT NOT NULL DEFAULT '';
	CREATE TABLE marks (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL,
		id         TEXT NOT NULL,
		favorite   INTEGER NOT NULL DEFAULT 0,
		rating     INTEGER NOT NULL DEFAULT 0,
		changed_at INTEGER NOT NULL,
		PRIMARY KEY (library_id, kind, id)
	);`,

	// Tracks whose folder vanished (removed, drive unmounted) stay indexed
	// and are marked missing until the folder is back or a rescan drops them.
	// Albums record when they were added (their oldest file's mtime), and
	// libraries when they were last scanned in full (unix seconds).
	`ALTER TABLE tracks ADD COLUMN missing INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX tracks_path ON tracks (library_id, path);
	ALTER TABLE albums ADD COLUMN added INTEGER NOT NULL DEFAULT 0;
	UPDATE albums SET added = coalesce((SELECT min(mtime) / 1000000000 FROM tracks t
		WHERE t.library_id = albums.library_id AND t.album_id = albums.id), 0);
	ALTER TABLE libraries ADD COLUMN last_scan INTEGER NOT NULL DEFAULT 0;`,

	// Every artist of a track (kind track) and every album artist (kind
	// album), in order; each has a row in artists. mtime 0 rereads every
	// file for its artist tags.
	`CREATE TABLE item_artists (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL,
		item_id    TEXT NOT NULL,
		pos        INTEGER NOT NULL,
		artist_id  TEXT NOT NULL,
		PRIMARY KEY (library_id, kind, item_id, pos)
	);
	CREATE INDEX item_artists_artist ON item_artists (library_id, artist_id, kind);
	UPDATE tracks SET mtime = 0;`,

	// Artists come only from tags now, never from splitting a name: reread
	// every file. An "A & B" album artist gets its old id (and favorite)
	// back.
	`UPDATE tracks SET mtime = 0;`,

	// Where a track's music starts and ends, measured with its loudness;
	// NULL is not measured yet, 0 no silence.
	`ALTER TABLE tracks ADD COLUMN silence_start REAL;
	ALTER TABLE tracks ADD COLUMN silence_end REAL;`,

	// Fields for lists and templates. mtime 0 rereads every file for them.
	`ALTER TABLE tracks ADD COLUMN composer TEXT NOT NULL DEFAULT '';
	ALTER TABLE tracks ADD COLUMN format TEXT NOT NULL DEFAULT '';
	ALTER TABLE tracks ADD COLUMN bitrate INTEGER NOT NULL DEFAULT 0;
	UPDATE tracks SET mtime = 0;`,

	// Server catalogs live in the same tables, as rows with an empty path.
	// Servers have their own cover ids and play counts, and catalog_stamp
	// is what CatalogChanged last returned; a library with a stamp and a
	// last_scan has a complete sync.
	`ALTER TABLE tracks ADD COLUMN cover_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE tracks ADD COLUMN play_count INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tracks ADD COLUMN last_played INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE albums ADD COLUMN cover_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE albums ADD COLUMN play_count INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE albums ADD COLUMN last_played INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE artists ADD COLUMN cover_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE libraries ADD COLUMN catalog_stamp TEXT NOT NULL DEFAULT '';
	CREATE INDEX tracks_order ON tracks (library_id, album_artist COLLATE NOCASE, album COLLATE NOCASE, disc_no, track_no, id);`,

	// Which album tags a file had, so a folder's tracks without an album
	// artist can be grouped into one album. regroup_from marks a track whose
	// folder waits for that grouping and holds the album id it had before
	// ('' for a new track). album_moves maps the ids of albums merged that
	// way to the album they became. mtime 0 rereads every local file.
	`ALTER TABLE tracks ADD COLUMN album_artist_tagged INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE tracks ADD COLUMN album_tagged INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE tracks ADD COLUMN compilation INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tracks ADD COLUMN regroup_from TEXT;
	CREATE TABLE album_moves (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		old_id     TEXT NOT NULL,
		new_id     TEXT NOT NULL,
		PRIMARY KEY (library_id, old_id)
	);
	UPDATE tracks SET mtime = 0 WHERE path <> '';`,

	// Whether an album shows in its library's album list. A server walk
	// lists the albums the server lists; an album known only through one of
	// its tracks (a liked song) stays out.
	`ALTER TABLE albums ADD COLUMN listed INTEGER NOT NULL DEFAULT 1;`,

	// The release type a catalog source knows (single or album). A
	// YouTube Music library's stored rows hold only the liked songs of an
	// album, so their count says nothing; last_scan 1 sends it to a new
	// walk at its next check, which fills the type.
	`ALTER TABLE albums ADD COLUMN release_type TEXT NOT NULL DEFAULT '';
	UPDATE libraries SET last_scan = 1 WHERE kind = 'ytmusic' AND last_scan > 0;`,
}

// natural_order is a collation for file names: digit runs compare as numbers, so
// track_2 sorts before track_10.
func init() {
	sqlite.MustRegisterCollationUtf8("natural_order", naturalCompare)
	// has_genre(field, genre) is source.HasGenre.
	sqlite.MustRegisterDeterministicScalarFunction("has_genre", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		field, _ := args[0].(string)
		genre, _ := args[1].(string)
		return source.HasGenre(field, genre), nil
	})
}

func naturalCompare(a, b string) int {
	x, y := a, b
	for x != "" && y != "" {
		dx, dy := digits(x), digits(y)
		if dx == 0 || dy == 0 {
			if x[0] != y[0] {
				return cmp.Compare(x[0], y[0])
			}
			x, y = x[1:], y[1:]
			continue
		}
		nx, ny := strings.TrimLeft(x[:dx], "0"), strings.TrimLeft(y[:dy], "0")
		if c := cmp.Or(cmp.Compare(len(nx), len(ny)), strings.Compare(nx, ny)); c != 0 {
			return c
		}
		x, y = x[dx:], y[dy:]
	}
	// Equal up to leading zeros: the plain strings keep the order total.
	return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(a, b))
}

// digits is the length of the run of ASCII digits s starts with.
func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// Loudness states of a measured track; "" is waiting for measuring.
const (
	LoudnessMeasured = "measured"
	LoudnessFailed   = "failed"
)

func markCols(kind, table string) string {
	where := "m.library_id = " + table + ".library_id AND m.kind = '" + kind + "' AND m.id = " + table + ".id"
	return "coalesce((SELECT favorite FROM marks m WHERE " + where + "), 0), coalesce((SELECT rating FROM marks m WHERE " + where + "), 0)"
}

type Store struct {
	db       *DB
	onChange atomic.Pointer[func(libID string, d *Delta)]
	// playable is the file extensions the player plays; nil plays all.
	playable atomic.Pointer[[]string]
}

// SetPlayable limits the file extensions that can play; nil allows all.
func (s *Store) SetPlayable(exts []string) { s.playable.Store(&exts) }

// canPlay says whether the player plays a file of this name. A server row
// has no file: the server transcodes to what the player takes.
func (s *Store) canPlay(path string) bool {
	p := s.playable.Load()
	return path == "" || p == nil || *p == nil || slices.Contains(*p, strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."))
}

// Delta is which tracks an index change touched, by id.
type Delta struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

// OnChange sets what runs after a library's index changed outside a request
// (the folder watcher, a drive coming or going); d is nil when what changed
// isn't known.
func (s *Store) OnChange(f func(libID string, d *Delta)) { s.onChange.Store(&f) }

func (s *Store) changed(libID string, d *Delta) {
	if f := s.onChange.Load(); f != nil {
		(*f)(libID, d)
	}
}

func Open(ctx context.Context, path string) (*Store, error) {
	db, err := OpenDB(ctx, path, migrations)
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// DB is an SQLite database whose Close stops its background compaction and
// waits for it, so nothing writes to the files after Close.
type DB struct {
	*sql.DB
	name   string
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	bg     sync.WaitGroup
	// Holds a token while a whole Compact runs: a second checkpoint at once returns busy.
	compacting chan struct{}
}

// compactLater runs Compact in the background unless the database is closed.
func (d *DB) compactLater() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return
	}
	d.bg.Go(func() {
		if err := d.Compact(d.ctx); err != nil && d.ctx.Err() == nil {
			log.Warnf("shrink %s: %v", d.name, err)
		}
	})
}

func (d *DB) Close() error {
	d.mu.Lock()
	d.cancel()
	d.mu.Unlock()
	d.bg.Wait()
	return d.DB.Close()
}

// OpenDB opens an SQLite database and brings its schema up to date: each
// migration entry upgrades it by one version.
func OpenDB(ctx context.Context, path string, migrations []string) (*DB, error) {
	// Immediate transactions take the write lock up front, where busy_timeout
	// waits for it; WAL lets the other connections read meanwhile.
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_txlock=immediate"
	// SQLite gives the -wal and -shm files the database's mode.
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(p, 0o600)
	}
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := migrate(ctx, sqlDB, migrations); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	db := &DB{DB: sqlDB, name: filepath.Base(path), compacting: make(chan struct{}, 1)}
	db.ctx, db.cancel = context.WithCancel(context.WithoutCancel(ctx))
	// An old database still has auto_vacuum off and needs a one-time VACUUM,
	// which can take seconds on a big one: do it after startup.
	var mode, free int
	if db.QueryRowContext(ctx, autoVacuumQuery).Scan(&mode) == nil &&
		db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free) == nil && (mode == 0 || free > 0) {
		db.compactLater()
	}
	return db, nil
}

// autoVacuumQuery reads the auto_vacuum mode. A bare PRAGMA auto_vacuum
// answers from the connection's cache, which misses a VACUUM run on another
// connection; reading sqlite_schema in the same statement refreshes it.
const autoVacuumQuery = "SELECT auto_vacuum FROM pragma_auto_vacuum WHERE (SELECT count(*) FROM sqlite_schema) >= 0"

// Compact gives pages freed by deletes back to the disk and empties the WAL.
// A database from before auto_vacuum was on is rebuilt once with VACUUM, which
// holds the write lock for the time that takes.
func (d *DB) Compact(ctx context.Context) error {
	select {
	case d.compacting <- struct{}{}:
		defer func() { <-d.compacting }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// One connection throughout: auto_vacuum only applies at the next VACUUM
	// on the same connection, and holding one while waiting for a second can
	// exhaust the pool.
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var mode int
	if err := conn.QueryRowContext(ctx, autoVacuumQuery).Scan(&mode); err != nil {
		return err
	}
	if mode == 0 {
		for _, q := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "VACUUM"} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
		}
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA incremental_vacuum"); err != nil {
		return fmt.Errorf("incremental vacuum: %w", err)
	}
	var busy, frames, done int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	if busy != 0 {
		return errors.New("checkpoint: database busy, the WAL was not emptied")
	}
	return nil
}

func migrate(ctx context.Context, db *sql.DB, migrations []string) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("schema %d is newer than this dmusic (%d)", version, len(migrations))
	}
	for v := version; v < len(migrations); v++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migrate to %d: %w", v+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Libraries(ctx context.Context) ([]source.Library, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, kind, name, enabled, config FROM libraries ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Library{}
	for rows.Next() {
		var lib source.Library
		var cfg string
		if err := rows.Scan(&lib.ID, &lib.Kind, &lib.Name, &lib.Enabled, &cfg); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &lib.Config); err != nil {
			return nil, fmt.Errorf("library %s config: %w", lib.ID, err)
		}
		out = append(out, lib)
	}
	return out, rows.Err()
}

// Library returns one stored library.
func (s *Store) Library(ctx context.Context, id string) (source.Library, error) {
	lib := source.Library{ID: id}
	var cfg string
	err := s.db.QueryRowContext(ctx, "SELECT kind, name, enabled, config FROM libraries WHERE id = ?", id).
		Scan(&lib.Kind, &lib.Name, &lib.Enabled, &cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return source.Library{}, fmt.Errorf("library %s: %w", id, source.ErrNotFound)
	}
	if err != nil {
		return source.Library{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &lib.Config); err != nil {
		return source.Library{}, fmt.Errorf("library %s config: %w", id, err)
	}
	return lib, nil
}

func (s *Store) AddLibrary(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO libraries (id, kind, name, enabled, config) VALUES (?, ?, ?, ?, ?)",
		lib.ID, lib.Kind, lib.Name, lib.Enabled, string(cfg))
	return err
}

// SetScanned records a finished full scan.
func (s *Store) SetScanned(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET last_scan = unixepoch() WHERE id = ?", id)
	return err
}

// ClearScanned marks a library as not scanned since its config last changed.
func (s *Store) ClearScanned(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET last_scan = 0 WHERE id = ?", id)
	return err
}

// UpdateLibraryIndexed is UpdateLibrary for a config the index follows: the
// same statement resets the last scan, so the change can't outlive its mark.
func (s *Store) UpdateLibraryIndexed(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET name = ?, enabled = ?, config = ?, last_scan = 0 WHERE id = ?",
		lib.Name, lib.Enabled, string(cfg), lib.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("library %s: %w", lib.ID, source.ErrNotFound)
	}
	return nil
}

// Unscanned lists the turned-on libraries with no finished scan.
func (s *Store) Unscanned(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM libraries WHERE enabled = 1 AND last_scan = 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LastScans returns library id → unix time of the last full scan.
func (s *Store) LastScans(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, last_scan FROM libraries WHERE last_scan > 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var t int64
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// UpdateLibrary stores a library's name, enabled flag and config.
func (s *Store) UpdateLibrary(ctx context.Context, lib source.Library) error {
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET name = ?, enabled = ?, config = ? WHERE id = ?",
		lib.Name, lib.Enabled, string(cfg), lib.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("library %s: %w", lib.ID, source.ErrNotFound)
	}
	return nil
}

func (s *Store) SetEnabled(ctx context.Context, id string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, "UPDATE libraries SET enabled = ? WHERE id = ?", enabled, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("library %s: %w", id, source.ErrNotFound)
	}
	return nil
}

func (s *Store) RemoveLibrary(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM libraries WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("library %s: %w", id, source.ErrNotFound)
	}
	return nil
}

// IndexedTrack is a track row with what the scanner needs to skip unchanged
// files.
type IndexedTrack struct {
	source.Track
	Path  string
	Size  int64
	MTime int64
	// ReplayGain tag values in dB; nil when the file has no such tag.
	RGTrack *float64
	RGAlbum *float64
	// AlbumArtists are the album's artists; Track.Artists the track's.
	AlbumArtists []source.ArtistRef
	// Which album tags the file has; Compilation is COMPILATION (iTunes TCMP) set.
	AlbumArtistTagged bool
	AlbumTagged       bool
	Compilation       bool
}

// FileStamps returns path → (size, mtime) for a library, to skip unchanged
// files on rescan. Missing tracks get a zero stamp, so they are reread and
// lose the mark once their file is back.
func (s *Store) FileStamps(ctx context.Context, libID string) (map[string][2]int64, error) {
	return s.fileStamps(ctx, "library_id = ?2", "", libID)
}

// FileStampsUnder is FileStamps for the tracks at or below dir.
func (s *Store) FileStampsUnder(ctx context.Context, libID, dir string) (map[string][2]int64, error) {
	return s.fileStamps(ctx, under+" AND library_id = ?2", dir, libID)
}

func (s *Store) fileStamps(ctx context.Context, where, dir, libID string) (map[string][2]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT path, CASE missing WHEN 0 THEN size ELSE -1 END, mtime FROM tracks WHERE "+where, dir, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][2]int64)
	for rows.Next() {
		var p string
		var size, mtime int64
		if err := rows.Scan(&p, &size, &mtime); err != nil {
			return nil, err
		}
		out[p] = [2]int64{size, mtime}
	}
	return out, rows.Err()
}

// under matches a path that is dir itself or lies below it. The range, up to
// the byte after '/', lets the (library_id, path) index find them.
const under = "(path >= ?1 AND path < ?1 || '0' AND (path = ?1 OR path >= ?1 || '/'))"

// HasTracksUnder says whether the index has tracks at or below dir.
func (s *Store) HasTracksUnder(ctx context.Context, libID, dir string) bool {
	var n int
	_ = s.db.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM tracks WHERE "+under+" AND library_id = ?2 LIMIT 1)",
		dir, libID).Scan(&n)
	return n > 0
}

// MarkMissing flags the tracks at or below dir as missing, keeping them in
// the index. It reports whether any track changed.
func (s *Store) MarkMissing(ctx context.Context, libID, dir string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "UPDATE tracks SET missing = 1 WHERE "+under+" AND library_id = ?2 AND missing = 0", dir, libID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.changed(libID, nil)
	}
	return n > 0, nil
}

// TrackReason says why an indexed track can't play: its file is known to
// be gone, or the player doesn't play its format.
func (s *Store) TrackReason(ctx context.Context, libID, id string) Reason {
	var missing bool
	var path string
	err := s.db.QueryRowContext(ctx, "SELECT missing, path FROM tracks WHERE library_id = ? AND id = ?", libID, id).Scan(&missing, &path)
	switch {
	case err != nil:
		return Reason{}
	case missing:
		return TrackMissing
	case !s.canPlay(path):
		return NeedsMPV
	}
	return Reason{}
}

// TrackByPath finds the indexed track of a file in any enabled library.
// CROSS JOIN keeps libraries the outer loop, so each lookup uses the
// (library_id, path) index instead of scanning every track.
func (s *Store) TrackByPath(ctx context.Context, path string) (source.Ref, bool) {
	var ref source.Ref
	if path == "" {
		return ref, false
	}
	err := s.db.QueryRowContext(ctx, `SELECT t.library_id, t.id FROM libraries l CROSS JOIN tracks t
		ON t.library_id = l.id AND t.path = ? WHERE l.enabled = 1 LIMIT 1`, path).Scan(&ref.Library, &ref.ID)
	return ref, err == nil
}

// Path returns the file of an indexed track.
func (s *Store) Path(ctx context.Context, libID, id string) (string, bool) {
	var p string
	err := s.db.QueryRowContext(ctx, "SELECT path FROM tracks WHERE library_id = ? AND id = ?", libID, id).Scan(&p)
	return p, err == nil
}

// Batch writes one scan generation. Rows not touched in gen are removed by
// Finish. It commits every batchFor, so a long scan never holds the write
// lock for long; the generation keeps the partial commits consistent.
type Batch struct {
	db     *DB
	tx     *sql.Tx
	opened time.Time
	libID  string
	gen    int64
	// since guards marks during a sync; see BeginCatalog.
	since int64
	// hold keeps the open transaction from committing in the middle of
	// writes that belong together; listing does the same from UnlistAlbums
	// to the next Commit.
	hold    bool
	listing bool
	// catalog is a server sync (BeginCatalog), leaveFavorites one that
	// writes ratings only.
	catalog        bool
	leaveFavorites bool
	// swept is set once Sweep has dropped the unseen tracks, removed counts them.
	swept   bool
	removed int
	// replaced are covers putGroupAlbum took off an album.
	replaced []string
	// The albums and artists a local file batch wrote or took a track from,
	// and the tracks it removed: all a partial scan can have orphaned.
	albums, artists idSet
	gone            []string
}

type idSet map[string]bool

func (s *idSet) add(ids ...string) {
	if *s == nil {
		*s = idSet{}
	}
	for _, id := range ids {
		(*s)[id] = true
	}
}

// jsonIDs passes any number of ids as one parameter, for json_each.
func jsonIDs(ids []string) string {
	data, _ := json.Marshal(ids)
	return string(data)
}

// each runs a query inside the batch and calls f for every row.
func (b *Batch) each(ctx context.Context, f func(*sql.Rows) error, q string, args ...any) error {
	rows, err := b.query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

const batchFor = 250 * time.Millisecond

func (s *Store) Begin(_ context.Context, libID string, gen int64) (*Batch, error) {
	return &Batch{db: s.db, libID: libID, gen: gen}, nil
}

// open commits the transaction once it has been open for batchFor, unless
// held, and begins the next one.
func (b *Batch) open(ctx context.Context) error {
	if b.tx != nil && !b.hold && !b.listing && time.Since(b.opened) > batchFor {
		err := b.tx.Commit()
		b.tx = nil
		if err != nil {
			return err
		}
	}
	if b.tx == nil {
		tx, err := b.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		b.tx, b.opened = tx, time.Now()
	}
	return nil
}

func (b *Batch) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if err := b.open(ctx); err != nil {
		return nil, err
	}
	return b.tx.ExecContext(ctx, q, args...)
}

// query reads inside the batch, so it sees the batch's own writes.
func (b *Batch) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if err := b.open(ctx); err != nil {
		return nil, err
	}
	return b.tx.QueryContext(ctx, q, args...)
}

// atomically runs f in one transaction: nothing f writes is committed
// without the rest.
func (b *Batch) atomically(ctx context.Context, f func() error) error {
	if err := b.open(ctx); err != nil {
		return err
	}
	b.hold = true
	defer func() { b.hold = false }()
	return f()
}

// Commit ends the open transaction, so nothing holds the write lock while
// the next page comes over the network.
func (b *Batch) Commit() error {
	b.listing = false
	if b.tx == nil {
		return nil
	}
	err := b.tx.Commit()
	b.tx = nil
	return err
}

func (b *Batch) Touch(ctx context.Context, path string) error {
	_, err := b.exec(ctx, "UPDATE tracks SET scan_gen = ? WHERE library_id = ? AND path = ?", b.gen, b.libID, path)
	return err
}

// KeepMissing keeps the tracks at or below dir through this scan, marked
// missing: their folder is gone, which may only mean an unmounted drive.
func (b *Batch) KeepMissing(ctx context.Context, dir string) error {
	_, err := b.exec(ctx, "UPDATE tracks SET scan_gen = ?3, missing = 1 WHERE "+under+" AND library_id = ?2",
		dir, b.libID, b.gen)
	return err
}

// sameAudio is a reread file whose audio is still the one measured: a tag
// write (ratings, a cover) moves the mtime but keeps the duration and
// changes the size by little. A re-encode to the same length within 64 KiB
// keeps its old measurement too.
const sameAudio = "tracks.duration = excluded.duration AND abs(tracks.size - excluded.size) <= 65536"

func (b *Batch) PutTrack(ctx context.Context, t IndexedTrack, cover string) error {
	err := b.each(ctx, func(rows *sql.Rows) error {
		var album, artist string
		err := rows.Scan(&album, &artist)
		b.albums.add(album)
		b.artists.add(artist)
		return err
	}, "SELECT album_id, artist_id FROM tracks WHERE library_id = ? AND id = ?", b.libID, t.ID)
	if err != nil {
		return err
	}
	b.albums.add(t.AlbumID)
	b.artists.add(t.ArtistID)
	_, err = b.exec(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id,
			album_artist, track_no, disc_no, year, genre, duration, size, mtime, scan_gen, rg_track_gain, rg_album_gain,
			composer, format, bitrate, album_artist_tagged, album_tagged, compilation, regroup_from)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')
		ON CONFLICT (library_id, id) DO UPDATE SET path = excluded.path, title = excluded.title,
			artist = excluded.artist, artist_id = excluded.artist_id, album = excluded.album,
			album_id = excluded.album_id, album_artist = excluded.album_artist, track_no = excluded.track_no,
			disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
			duration = excluded.duration, size = excluded.size, mtime = excluded.mtime, scan_gen = excluded.scan_gen, missing = 0,
			rg_track_gain = excluded.rg_track_gain, rg_album_gain = excluded.rg_album_gain,
			composer = excluded.composer, format = excluded.format, bitrate = excluded.bitrate,
			album_artist_tagged = excluded.album_artist_tagged, album_tagged = excluded.album_tagged,
			compilation = excluded.compilation, regroup_from = coalesce(tracks.regroup_from, tracks.album_id),
			loudness_gain = CASE WHEN `+sameAudio+` THEN tracks.loudness_gain END,
			loudness_state = CASE WHEN `+sameAudio+` THEN tracks.loudness_state ELSE '' END,
			silence_start = CASE WHEN `+sameAudio+` THEN tracks.silence_start END,
			silence_end = CASE WHEN `+sameAudio+` THEN tracks.silence_end END`,
		b.libID, t.ID, t.Path, t.Title, t.Artist, t.ArtistID, t.Album, t.AlbumID, t.AlbumArtist,
		t.TrackNo, t.DiscNo, t.Year, t.Genre, t.Duration, t.Size, t.MTime, b.gen, t.RGTrack, t.RGAlbum,
		t.Composer, t.Format, t.Bitrate, t.AlbumArtistTagged, t.AlbumTagged, t.Compilation)
	if err != nil {
		return fmt.Errorf("index %s: %w", t.Path, err)
	}
	if len(t.AlbumArtists) == 0 {
		if _, err := b.exec(ctx, `INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?)
			ON CONFLICT DO NOTHING`, b.libID, t.ArtistID, t.AlbumArtist); err != nil {
			return err
		}
	}
	if err := b.putArtists(ctx, source.ItemTrack, t.ID, t.Artists); err != nil {
		return err
	}
	if err := b.putArtists(ctx, source.ItemAlbum, t.AlbumID, t.AlbumArtists); err != nil {
		return err
	}
	_, err = b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover, added)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (library_id, id) DO UPDATE SET year = max(albums.year, excluded.year),
			cover = CASE WHEN albums.cover = '' THEN excluded.cover ELSE albums.cover END,
			added = CASE WHEN albums.added = 0 THEN excluded.added ELSE min(albums.added, excluded.added) END`,
		b.libID, t.AlbumID, t.Album, t.AlbumArtist, t.ArtistID, t.Year, cover, t.MTime/1e9)
	return err
}

func (b *Batch) putArtists(ctx context.Context, kind, id string, refs []source.ArtistRef) error {
	if err := b.dropArtists(ctx, "item_id = ?3", kind, id); err != nil {
		return err
	}
	for i, a := range refs {
		b.artists.add(a.ID)
		if _, err := b.exec(ctx, "INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", b.libID, a.ID, a.Name); err != nil {
			return err
		}
		if _, err := b.exec(ctx, "INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)", b.libID, kind, id, i, a.ID); err != nil {
			return err
		}
	}
	return nil
}

// dropArtists deletes item_artists rows of one kind and notes their artists.
func (b *Batch) dropArtists(ctx context.Context, where, kind, arg string) error {
	return b.each(ctx, func(rows *sql.Rows) error {
		var artist string
		err := rows.Scan(&artist)
		b.artists.add(artist)
		return err
	}, "DELETE FROM item_artists WHERE library_id = ?1 AND kind = ?2 AND "+where+" RETURNING artist_id", b.libID, kind, arg)
}

// Stale lists the libraries with files the next scan must reread (after a
// migration) or folders it must group (after a scan that stopped first). A
// server row has no file, and may have no date either.
func (s *Store) Stale(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT library_id FROM tracks WHERE (mtime = 0 OR regroup_from IS NOT NULL) AND path <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Finish drops rows the scan didn't see (unless Sweep already did), then
// albums and artists left without tracks, and commits. A sync keeps
// favorite artists without tracks (followed ones). It returns how many
// tracks were removed. With scope, only rows at or below those paths count
// as seen or unseen (a partial scan); without, the whole library does.
func (b *Batch) Finish(ctx context.Context, scope ...string) (int, error) {
	if !b.swept {
		if err := b.Sweep(ctx, scope...); err != nil {
			b.Abort()
			return 0, err
		}
	}
	removed := b.removed
	clean := b.clean
	if !b.catalog && len(scope) > 0 {
		clean = b.cleanTouched
	}
	if err := clean(ctx); err != nil {
		b.Abort()
		return 0, err
	}
	if err := b.tx.Commit(); err != nil {
		return 0, err
	}
	if removed > 0 {
		b.db.compactLater()
	}
	return removed, nil
}

// clean drops whatever in the library is left without a track.
func (b *Batch) clean(ctx context.Context) error {
	artists := `DELETE FROM artists WHERE library_id = ?1 AND id NOT IN (SELECT artist_id FROM tracks WHERE library_id = ?1)
		AND id NOT IN (SELECT artist_id FROM item_artists WHERE library_id = ?1)`
	if b.catalog {
		artists += " AND id NOT IN (SELECT id FROM marks WHERE library_id = ?1 AND kind = 'artist' AND favorite = 1)"
	}
	albums := "DELETE FROM albums WHERE library_id = ?1 AND id NOT IN (SELECT album_id FROM tracks WHERE library_id = ?1)"
	if b.leaveFavorites {
		albums += " AND id NOT IN (SELECT id FROM marks WHERE library_id = ?1 AND kind = 'album' AND favorite = 1)"
	}
	for _, q := range []string{
		albums,
		"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'track' AND item_id NOT IN (SELECT id FROM tracks WHERE library_id = ?1)",
		"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'album' AND item_id NOT IN (SELECT id FROM albums WHERE library_id = ?1)",
		artists,
	} {
		if _, err := b.exec(ctx, q, b.libID); err != nil {
			return err
		}
	}
	return nil
}

// cleanTouched is clean for a partial scan of files: it looks only at what
// the batch touched, so one changed file doesn't cost a pass over the library.
func (b *Batch) cleanTouched(ctx context.Context) error {
	if err := b.dropArtists(ctx, "item_id IN (SELECT value FROM json_each(?3))", source.ItemTrack, jsonIDs(b.gone)); err != nil {
		return err
	}
	var albums []string
	err := b.each(ctx, func(rows *sql.Rows) error {
		var id, artist string
		err := rows.Scan(&id, &artist)
		albums = append(albums, id)
		b.artists.add(artist)
		return err
	}, `DELETE FROM albums WHERE library_id = ?1 AND id IN (SELECT value FROM json_each(?2))
		AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = ?1 AND t.album_id = albums.id) RETURNING id, artist_id`,
		b.libID, jsonIDs(slices.Collect(maps.Keys(b.albums))))
	if err != nil {
		return err
	}
	if err := b.dropArtists(ctx, "item_id IN (SELECT value FROM json_each(?3))", source.ItemAlbum, jsonIDs(albums)); err != nil {
		return err
	}
	_, err = b.exec(ctx, `DELETE FROM artists WHERE library_id = ?1 AND id IN (SELECT value FROM json_each(?2))
		AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = ?1 AND t.artist_id = artists.id)
		AND NOT EXISTS (SELECT 1 FROM item_artists ia WHERE ia.library_id = ?1 AND ia.artist_id = artists.id)`,
		b.libID, jsonIDs(slices.Collect(maps.Keys(b.artists))))
	return err
}

// spared is the condition that keeps a sweep from tracks the app holds the
// only record of: with favorites left to the app, a heart is the only record
// of an item the service doesn't hold, such as a search result.
func (b *Batch) spared() string {
	if !b.leaveFavorites {
		return ""
	}
	return ` AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.library_id = tracks.library_id AND m.kind = 'track'
			AND m.id = tracks.id AND m.favorite = 1)
		AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.library_id = tracks.library_id AND m.kind = 'album'
			AND m.id = tracks.album_id AND m.favorite = 1)`
}

// Unseen counts the tracks a Sweep of the whole library would drop.
func (b *Batch) Unseen(ctx context.Context) (n int, err error) {
	rows, err := b.query(ctx, "SELECT count(*) FROM tracks WHERE library_id = ? AND scan_gen <> ?"+b.spared(), b.libID, b.gen)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if rows.Next() {
		err = rows.Scan(&n)
	}
	return n, err
}

// Sweep drops the tracks the scan didn't see, scoped as in Finish, and
// marks the folders they leave for RegroupFolder.
func (b *Batch) Sweep(ctx context.Context, scope ...string) error {
	b.swept = true
	var paths []string
	del := func(where string, args ...any) error {
		return b.each(ctx, func(rows *sql.Rows) error {
			var p, id, album, artist string
			err := rows.Scan(&p, &id, &album, &artist)
			paths = append(paths, p)
			b.gone = append(b.gone, id)
			b.albums.add(album)
			b.artists.add(artist)
			return err
		}, "DELETE FROM tracks WHERE "+where+" RETURNING path, id, album_id, artist_id", args...)
	}
	spare := b.spared()
	return b.atomically(ctx, func() error {
		if len(scope) == 0 {
			if err := del("library_id = ? AND scan_gen <> ?"+spare, b.libID, b.gen); err != nil {
				return err
			}
		}
		for _, p := range scope {
			if err := del(under+" AND library_id = ?2 AND scan_gen <> ?3"+spare, p, b.libID, b.gen); err != nil {
				return err
			}
		}
		b.removed += len(paths)
		for _, dir := range folders(paths) {
			if _, err := b.exec(ctx, "UPDATE tracks SET regroup_from = coalesce(regroup_from, album_id) WHERE "+inFolder,
				folderKey(dir), b.libID); err != nil {
				return err
			}
		}
		return nil
	})
}

// inFolder matches the files directly in a folder (?1, from folderKey) of a
// library (?2), through the (library_id, path) index.
const inFolder = "library_id = ?2 AND path > ?1 || '/' AND path < ?1 || '0' AND instr(substr(path, length(?1) + 2), '/') = 0"

// folderKey is a folder as inFolder takes it: "/" becomes "".
func folderKey(dir string) string { return strings.TrimSuffix(dir, "/") }

// folders lists the distinct folders of local files, sorted.
func folders(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if d := filepath.Dir(p); !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// PendingFolders lists the folders whose albums wait for RegroupFolder: a
// file in them was added, changed or removed, maybe by a scan that stopped
// before grouping them.
func (b *Batch) PendingFolders(ctx context.Context) ([]string, error) {
	rows, err := b.query(ctx, "SELECT path FROM tracks WHERE library_id = ? AND regroup_from IS NOT NULL AND path <> ''", b.libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return folders(paths), rows.Err()
}

// FolderTrack is a track as the album grouping of its folder sees it.
type FolderTrack struct {
	ID, Path, Artist, Album, AlbumID, AlbumArtist, ArtistID string
	Artists                                                 []source.ArtistRef
	AlbumArtistTagged, AlbumTagged, Compilation             bool
	// From is the album id the track had before the pending regroup; "" for a new track.
	From string
}

// FolderTracks lists the tracks directly in dir, by path.
func (b *Batch) FolderTracks(ctx context.Context, dir string) ([]FolderTrack, error) {
	rows, err := b.query(ctx, `SELECT t.id, t.path, t.artist, t.album, t.album_id, t.album_artist, t.artist_id, `+
		artistsCol(source.ItemTrack, "t")+`, t.album_artist_tagged, t.album_tagged, t.compilation,
		coalesce(t.regroup_from, t.album_id) FROM tracks t WHERE `+inFolder+` ORDER BY t.path`, folderKey(dir), b.libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FolderTrack
	for rows.Next() {
		var t FolderTrack
		var artists []byte
		if err := rows.Scan(&t.ID, &t.Path, &t.Artist, &t.Album, &t.AlbumID, &t.AlbumArtist, &t.ArtistID, &artists,
			&t.AlbumArtistTagged, &t.AlbumTagged, &t.Compilation, &t.From); err != nil {
			return nil, err
		}
		t.Artists = artistRefs(artists, t.Artist, "")
		out = append(out, t)
	}
	return out, rows.Err()
}

// AlbumGroup is one album of a folder and the tracks that belong to it.
type AlbumGroup struct {
	ID, Name, Artist string
	// Artists are the album artists; the first is the album's artist id.
	Artists []source.ArtistRef
	Tracks  []FolderTrack
}

// RegroupFolder puts the tracks of dir into groups, all in one transaction:
// their album ids, album artists, the albums' rows and artists. An album id
// no track has any more moves to the group most of its tracks went to,
// with its favorite and rating (see AlbumMoves). It clears the folder's
// pending mark and returns the ids of the tracks that changed album.
func (b *Batch) RegroupFolder(ctx context.Context, dir string, groups []AlbumGroup) ([]string, error) {
	var changed []string
	err := b.atomically(ctx, func() error {
		went := map[string]map[string]int{}
		for _, g := range groups {
			if len(g.Tracks) == 0 || len(g.Artists) == 0 {
				continue
			}
			var from, fresh []string
			for _, t := range g.Tracks {
				b.albums.add(t.AlbumID, t.From, g.ID)
				b.artists.add(t.ArtistID, g.Artists[0].ID)
				if t.AlbumID != g.ID || t.AlbumArtist != g.Artist || t.ArtistID != g.Artists[0].ID {
					if _, err := b.exec(ctx, "UPDATE tracks SET album_id = ?, album_artist = ?, artist_id = ? WHERE library_id = ? AND id = ?",
						g.ID, g.Artist, g.Artists[0].ID, b.libID, t.ID); err != nil {
						return err
					}
				}
				if t.AlbumID != g.ID {
					changed = append(changed, t.ID)
				}
				from = append(from, t.AlbumID, t.From)
				if t.AlbumID != t.From && t.AlbumID != g.ID {
					fresh = append(fresh, t.AlbumID)
				}
				if t.From != "" && t.From != g.ID {
					if went[t.From] == nil {
						went[t.From] = map[string]int{}
					}
					went[t.From][g.ID]++
				}
			}
			if err := b.putGroupAlbum(ctx, g, from, fresh); err != nil {
				return err
			}
		}
		if _, err := b.exec(ctx, "UPDATE tracks SET regroup_from = NULL WHERE "+inFolder, folderKey(dir), b.libID); err != nil {
			return err
		}
		for _, old := range slices.Sorted(maps.Keys(went)) {
			if err := b.moveAlbum(ctx, old, mostOf(went[old])); err != nil {
				return err
			}
		}
		return nil
	})
	return changed, err
}

// putGroupAlbum writes a group's album row. Its cover is one this scan
// found (on fresh, the albums of reread tracks before grouping), else its
// own, else one of the albums its tracks came from (from). A cover it
// replaces goes to ReplacedCovers.
func (b *Batch) putGroupAlbum(ctx context.Context, g AlbumGroup, from, fresh []string) error {
	before, err := b.albumCover(ctx, g.ID)
	if err != nil {
		return err
	}
	args := []any{b.libID, g.ID, g.Name, g.Artist, g.Artists[0].ID}
	for _, id := range slices.Concat(from, fresh) {
		args = append(args, id)
	}
	marks := func(n int) string { return strings.Repeat(", ?", n) }
	_, err = b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover, added)
		SELECT ?1, ?2, ?3, ?4, ?5, coalesce(max(year), 0),
			coalesce((SELECT cover FROM albums WHERE library_id = ?1 AND id IN (?2`+marks(len(from))+`) AND cover <> ''
				ORDER BY id IN (''`+marks(len(fresh))+`) DESC, id = ?2 DESC LIMIT 1), ''),
			coalesce(min(CASE WHEN mtime > 0 THEN mtime END) / 1000000000, 0)
		FROM tracks WHERE library_id = ?1 AND album_id = ?2
		ON CONFLICT (library_id, id) DO UPDATE SET name = excluded.name, artist = excluded.artist,
			artist_id = excluded.artist_id, year = excluded.year,
			cover = CASE WHEN excluded.cover <> '' THEN excluded.cover ELSE albums.cover END,
			added = CASE WHEN albums.added = 0 THEN excluded.added ELSE min(albums.added, excluded.added) END`, args...)
	if err != nil {
		return err
	}
	after, err := b.albumCover(ctx, g.ID)
	if err != nil {
		return err
	}
	if before != "" && before != after {
		b.replaced = append(b.replaced, before)
	}
	// The album is real again: a move away from it is over.
	if _, err := b.exec(ctx, "DELETE FROM album_moves WHERE library_id = ? AND old_id = ?", b.libID, g.ID); err != nil {
		return err
	}
	return b.putArtists(ctx, source.ItemAlbum, g.ID, g.Artists)
}

func (b *Batch) albumCover(ctx context.Context, id string) (string, error) {
	rows, err := b.query(ctx, "SELECT cover FROM albums WHERE library_id = ? AND id = ?", b.libID, id)
	if err != nil {
		return "", err
	}
	var cover string
	if rows.Next() {
		err = rows.Scan(&cover)
	}
	return cover, errors.Join(err, rows.Close())
}

// ReplacedCovers lists the covers the regrouping took off an album, which
// may leave a cached copy no album uses.
func (b *Batch) ReplacedCovers() []string { return b.replaced }

// CoverInUse says whether an album of a library has cover as its cover.
func (s *Store) CoverInUse(ctx context.Context, libID, cover string) (bool, error) {
	var used bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM albums WHERE library_id = ? AND cover = ?)", libID, cover).Scan(&used)
	return used, err
}

// mostOf is the key with the highest count, the smallest key on a tie.
func mostOf(counts map[string]int) string {
	best := ""
	for k, n := range counts {
		if best == "" || n > counts[best] || n == counts[best] && k < best {
			best = k
		}
	}
	return best
}

// moveAlbum records old → new and merges old's favorite and rating into
// new's, unless a track still has old. The placeholder album of untagged
// files (from before they were grouped by folder) moves nowhere: its
// tracks went to many albums.
func (b *Batch) moveAlbum(ctx context.Context, old, new string) error {
	rows, err := b.query(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE library_id = ?1 AND album_id = ?2)
		OR EXISTS (SELECT 1 FROM albums WHERE library_id = ?1 AND id = ?2 AND name = ?3)`, b.libID, old, source.UnknownAlbum)
	if err != nil {
		return err
	}
	var keep bool
	if rows.Next() {
		err = rows.Scan(&keep)
	}
	if err = errors.Join(err, rows.Close()); err != nil || keep {
		return err
	}
	for _, q := range []string{
		`INSERT INTO album_moves (library_id, old_id, new_id) VALUES (?1, ?2, ?3)
			ON CONFLICT (library_id, old_id) DO UPDATE SET new_id = excluded.new_id`,
		`INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at)
			SELECT library_id, kind, ?3, favorite, rating, changed_at FROM marks WHERE library_id = ?1 AND kind = 'album' AND id = ?2
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = max(marks.favorite, excluded.favorite),
				rating = max(marks.rating, excluded.rating), changed_at = max(marks.changed_at, excluded.changed_at)`,
		"DELETE FROM marks WHERE library_id = ?1 AND kind = 'album' AND id = ?2",
	} {
		if _, err := b.exec(ctx, q, b.libID, old, new); err != nil {
			return err
		}
	}
	return nil
}

// AlbumMoves maps the ids of albums that were merged into another to the
// album they are now, following a chain of moves to its end. An id that is
// an album again, or a cycle, is left out.
func (s *Store) AlbumMoves(ctx context.Context, libID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT old_id, new_id FROM album_moves WHERE library_id = ?1
		AND old_id NOT IN (SELECT id FROM albums WHERE library_id = ?1)`, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := map[string]string{}
	for rows.Next() {
		var old, nw string
		if err := rows.Scan(&old, &nw); err != nil {
			return nil, err
		}
		next[old] = nw
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(next))
	for old, to := range next {
		seen := map[string]bool{old: true}
		for !seen[to] {
			seen[to] = true
			after, ok := next[to]
			if !ok {
				out[old] = to
				break
			}
			to = after
		}
	}
	return out, nil
}

// Changed tells listeners that a library's index changed outside a request;
// d is nil when what changed isn't known.
func (s *Store) Changed(libID string, d *Delta) { s.changed(libID, d) }

// Abort drops the writes since the last commit.
func (b *Batch) Abort() {
	b.listing = false
	if b.tx != nil {
		_ = b.tx.Rollback()
	}
}

// artistsCol is the JSON list of an item's artists in order.
func artistsCol(kind, table string) string {
	return `(SELECT json_group_array(json_object('id', id, 'name', name)) FROM (SELECT ia.artist_id AS id, ar.name AS name
		FROM item_artists ia JOIN artists ar ON ar.library_id = ia.library_id AND ar.id = ia.artist_id
		WHERE ia.library_id = ` + table + `.library_id AND ia.kind = '` + kind + `' AND ia.item_id = ` + table + `.id ORDER BY ia.pos))`
}

// artistRefs reads artistsCol; a row from before artists were indexed gets
// its display name.
func artistRefs(data []byte, name, id string) []source.ArtistRef {
	var refs []source.ArtistRef
	if json.Unmarshal(data, &refs) == nil && len(refs) > 0 {
		return refs
	}
	return source.SingleArtist(name, id)
}

var trackCols = `t.library_id, t.id, t.path, t.title, t.artist, t.artist_id, t.album, t.album_id, t.album_artist,
	t.track_no, t.disc_no, t.year, t.genre, t.duration, a.cover, t.missing, ` + markCols(source.ItemTrack, "t") + `, ` +
	artistsCol(source.ItemTrack, "t") + `, t.composer, t.format, t.bitrate, t.mtime / 1000000000, t.cover_id,
	t.play_count, t.last_played, t.rg_track_gain, t.rg_album_gain`

const tracksFrom = ` FROM tracks t
	LEFT JOIN albums a ON a.library_id = t.library_id AND a.id = t.album_id
	`

func (s *Store) scanTrack(rows interface{ Scan(...any) error }) (IndexedTrack, error) {
	var t IndexedTrack
	var cover sql.NullString
	var missing bool
	var artists []byte
	var coverID string
	err := rows.Scan(&t.Library, &t.ID, &t.Path, &t.Title, &t.Artist, &t.ArtistID, &t.Album, &t.AlbumID,
		&t.AlbumArtist, &t.TrackNo, &t.DiscNo, &t.Year, &t.Genre, &t.Duration, &cover, &missing, &t.Favorite, &t.Rating, &artists,
		&t.Composer, &t.Format, &t.Bitrate, &t.Added, &coverID, &t.PlayCount, &t.LastPlayed, &t.RGTrack, &t.RGAlbum)
	mainID := ""
	if t.Artist == t.AlbumArtist {
		mainID = t.ArtistID
	}
	t.Artists = artistRefs(artists, t.Artist, mainID)
	t.CoverID = coverID
	if cover.String != "" {
		t.CoverID = t.AlbumID
	}
	// A local file carries its gain; a server's is lost when it transcodes.
	if t.Path == "" && (t.RGTrack != nil || t.RGAlbum != nil) {
		t.ReplayGain = &source.ReplayGain{Track: t.RGTrack, Album: t.RGAlbum}
	}
	switch {
	case missing:
		t.Unavailable, t.UnavailableCode = TrackMissing.Message, TrackMissing.Code
	case !s.canPlay(t.Path):
		t.Unavailable, t.UnavailableCode = NeedsMPV.Message, NeedsMPV.Code
	}
	return t, err
}

func (s *Store) queryTracks(ctx context.Context, where string, args ...any) ([]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+trackCols+tracksFrom+"WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Track{}
	for rows.Next() {
		t, err := s.scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t.Track)
	}
	return out, rows.Err()
}

// TracksByID returns the indexed tracks among ids, by id, in one query.
func (s *Store) TracksByID(ctx context.Context, libID string, ids []string) (map[string]source.Track, error) {
	list, err := s.queryTracks(ctx, "t.library_id = ?1 AND t.id IN (SELECT value FROM json_each(?2))", libID, jsonIDs(ids))
	if err != nil {
		return nil, err
	}
	out := make(map[string]source.Track, len(list))
	for _, t := range list {
		out[t.ID] = t
	}
	return out, nil
}

// Items returns the named rows as the library's lists show them; one that isn't
// in them, such as an album off the album list, is left out.
func (s *Store) Items(ctx context.Context, libID string, ids source.Items) (out source.SearchResult, err error) {
	if out.Artists, err = s.queryArtists(ctx, libID, "AND ar.id IN (SELECT value FROM json_each(?))", jsonIDs(ids.Artists)); err != nil {
		return out, err
	}
	if out.Albums, err = s.queryAlbums(ctx, libID, "AND al.listed = 1 AND al.id IN (SELECT value FROM json_each(?))", 0, jsonIDs(ids.Albums)); err != nil {
		return out, err
	}
	out.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND t.id IN (SELECT value FROM json_each(?))", libID, jsonIDs(ids.Tracks))
	return out, err
}

// Track returns one indexed track with its file path.
func (s *Store) Track(ctx context.Context, libID, id string) (IndexedTrack, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+trackCols+tracksFrom+"WHERE t.library_id = ? AND t.id = ?", libID, id)
	t, err := s.scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return IndexedTrack{}, fmt.Errorf("track %s: %w", id, source.ErrNotFound)
	}
	return t, err
}

func (s *Store) Artists(ctx context.Context, libID string) ([]source.Artist, error) {
	return s.queryArtists(ctx, libID, "")
}

// albumCount counts the albums an artist is an album artist of.
const albumCount = `(SELECT count(*) FROM item_artists ia WHERE ia.library_id = ar.library_id AND ia.kind = 'album'
	AND ia.artist_id = ar.id)`

var artistCols = "ar.id, ar.name, ar.cover_id, " + albumCount + ", " + markCols(source.ItemArtist, "ar")

func (s *Store) queryArtists(ctx context.Context, libID, having string, args ...any) ([]source.Artist, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+artistCols+` FROM artists ar
		WHERE ar.library_id = ? `+having+` ORDER BY ar.name COLLATE NOCASE`, append([]any{libID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Artist{}
	for rows.Next() {
		a := source.Artist{Library: libID}
		if err := rows.Scan(&a.ID, &a.Name, &a.CoverID, &a.AlbumCount, &a.Favorite, &a.Rating); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

var albumCols = `al.id, al.name, al.artist, al.artist_id, al.year, al.cover, al.cover_id, al.play_count, al.last_played, al.added,
	(SELECT count(*) FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id),
	(SELECT coalesce(sum(duration), 0) FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id),
	coalesce((SELECT t.genre FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id AND t.genre != ''
		GROUP BY t.genre ORDER BY count(*) DESC, t.genre LIMIT 1), ''), ` +
	markCols(source.ItemAlbum, "al") + `, ` + artistsCol(source.ItemAlbum, "al") + `, al.release_type`

func (s *Store) queryAlbums(ctx context.Context, libID, where string, limit int, args ...any) ([]source.Album, error) {
	if limit <= 0 {
		limit = -1
	}
	args = append(append([]any{libID}, args...), limit)
	rows, err := s.db.QueryContext(ctx, "SELECT "+albumCols+" FROM albums al WHERE al.library_id = ? "+where+
		" ORDER BY al.artist COLLATE NOCASE, al.year, al.name COLLATE NOCASE LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Album{}
	for rows.Next() {
		a := source.Album{Library: libID}
		var cover string
		var artists []byte
		if err := rows.Scan(&a.ID, &a.Name, &a.Artist, &a.ArtistID, &a.Year, &cover, &a.CoverID, &a.PlayCount, &a.LastPlayed, &a.Added, &a.TrackCount, &a.Duration, &a.Genre, &a.Favorite, &a.Rating, &artists, &a.ReleaseType); err != nil {
			return nil, err
		}
		a.Artists = artistRefs(artists, a.Artist, a.ArtistID)
		if cover != "" {
			a.CoverID = a.ID
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Albums is a library's album list, or with artistID every album of that
// artist, listed or not.
func (s *Store) Albums(ctx context.Context, libID, artistID string) ([]source.Album, error) {
	if artistID == "" {
		return s.queryAlbums(ctx, libID, "AND al.listed = 1", 0)
	}
	// Albums the artist only appears on (a featured track) count too.
	return s.queryAlbums(ctx, libID, `AND (al.artist_id = ?2 OR al.id IN (SELECT item_id FROM item_artists
		WHERE library_id = ?1 AND kind = 'album' AND artist_id = ?2) OR al.id IN (SELECT t.album_id FROM item_artists ia
		JOIN tracks t ON t.library_id = ia.library_id AND t.id = ia.item_id
		WHERE ia.library_id = ?1 AND ia.kind = 'track' AND ia.artist_id = ?2))`, 0, artistID)
}

// Album returns an album with its tracks; the id of an album that was
// merged into another (see AlbumMoves) returns that one. Tracks with the
// same disc and number keep their file names' order.
func (s *Store) Album(ctx context.Context, libID, id string) (source.Album, error) {
	albums, err := s.queryAlbums(ctx, libID, "AND al.id = ?", 0, id)
	if err != nil {
		return source.Album{}, err
	}
	if len(albums) == 0 {
		moves, err := s.AlbumMoves(ctx, libID)
		if err != nil {
			return source.Album{}, err
		}
		if to, ok := moves[id]; ok {
			albums, err = s.queryAlbums(ctx, libID, "AND al.id = ?", 0, to)
			if err != nil {
				return source.Album{}, err
			}
		}
	}
	if len(albums) == 0 {
		return source.Album{}, fmt.Errorf("album %s: %w", id, source.ErrNotFound)
	}
	a := albums[0]
	a.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND t.album_id = ? ORDER BY t.disc_no, t.track_no, t.path COLLATE natural_order, t.title",
		libID, a.ID)
	return a, err
}

// ItemName is the stored name of an album or artist, whether or not its
// library is on; "" when the index doesn't have it.
func (s *Store) ItemName(ctx context.Context, libID, kind, id string) string {
	table := "artists"
	if kind == source.ItemAlbum {
		table = "albums"
	}
	var name string
	_ = s.db.QueryRowContext(ctx, "SELECT name FROM "+table+" WHERE library_id = ? AND id = ?", libID, id).Scan(&name)
	return name
}

// Cover returns the stored cover file of an album, if any.
func (s *Store) Cover(ctx context.Context, libID, albumID string) (string, error) {
	var cover string
	err := s.db.QueryRowContext(ctx, "SELECT cover FROM albums WHERE library_id = ? AND id = ?", libID, albumID).Scan(&cover)
	if errors.Is(err, sql.ErrNoRows) || err == nil && cover == "" {
		return "", fmt.Errorf("cover %s: %w", albumID, source.ErrNotFound)
	}
	return cover, err
}

// trackOrder is the ORDER BY for each source.Sort* key; ties fall back to
// album artist, album, disc, track, and the id keeps pages stable.
var trackOrder = map[string]string{
	source.SortDefault: "",
	source.SortTitle:   "t.title COLLATE NOCASE, ",
	source.SortAlbum:   "t.album COLLATE NOCASE, ",
	source.SortYear:    "t.year, ",
	source.SortAdded:   "a.added DESC, ",
}

// TrackPage is one page of a library's tracks in the order q.Sort asks for.
func (s *Store) TrackPage(ctx context.Context, libID string, q source.TrackQuery) (source.TrackPage, error) {
	order, ok := trackOrder[q.Sort]
	if !ok {
		return source.TrackPage{}, fmt.Errorf("sort %q is not title, album, year or added", q.Sort)
	}
	page := source.TrackPage{Sort: q.Sort}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks WHERE library_id = ?", libID).Scan(&page.Total); err != nil {
		return page, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = -1
	}
	var err error
	page.Tracks, err = s.queryTracks(ctx, "t.library_id = ? ORDER BY "+order+`t.album_artist COLLATE NOCASE,
		t.album COLLATE NOCASE, t.disc_no, t.track_no, t.id LIMIT ? OFFSET ?`, libID, limit, max(q.Offset, 0))
	return page, err
}

// RandomTracks returns up to limit tracks in random order.
func (s *Store) RandomTracks(ctx context.Context, libID string, limit int) ([]source.Track, error) {
	return s.queryTracks(ctx, "t.library_id = ? AND t.missing = 0 ORDER BY random() LIMIT ?", libID, limit)
}

func (s *Store) TrackCount(ctx context.Context, libID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks WHERE library_id = ? AND missing = 0", libID).Scan(&n)
	return n, err
}

// PendingMeasure lists tracks waiting for measuring: those without a
// ReplayGain tag and, with silence, those without their silence.
func (s *Store) PendingMeasure(ctx context.Context, libID string, silence bool, limit int) ([]IndexedTrack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, path FROM tracks WHERE library_id = ? AND missing = 0
		AND ((rg_track_gain IS NULL AND loudness_state = '') OR (? AND silence_start IS NULL)) LIMIT ?`, libID, silence, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IndexedTrack
	for rows.Next() {
		var t IndexedTrack
		if err := rows.Scan(&t.ID, &t.Path); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetMeasured stores a measurement; nil is a failed one, which plays the
// track uncorrected and untrimmed instead of measuring it again.
func (s *Store) SetMeasured(ctx context.Context, libID, id string, r *loudness.Result) error {
	if r == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE tracks SET silence_start = 0, silence_end = 0,
			loudness_state = CASE loudness_state WHEN '' THEN 'failed' ELSE loudness_state END
			WHERE library_id = ? AND id = ?`, libID, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET loudness_gain = ?, loudness_state = 'measured',
		silence_start = ?, silence_end = ? WHERE library_id = ? AND id = ?`, r.Gain, r.Silence.Start, r.Silence.End, libID, id)
	return err
}

// Silence is a track's measured silence; zero when not measured.
func (s *Store) Silence(ctx context.Context, libID, id string) loudness.Silence {
	var start, end sql.NullFloat64
	_ = s.db.QueryRowContext(ctx, "SELECT silence_start, silence_end FROM tracks WHERE library_id = ? AND id = ?",
		libID, id).Scan(&start, &end)
	return loudness.Silence{Start: start.Float64, End: end.Float64}
}

// LoudnessGain is the measured gain of a track without ReplayGain tags.
func (s *Store) LoudnessGain(ctx context.Context, libID, id string) (float64, bool) {
	var gain sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT loudness_gain FROM tracks WHERE library_id = ? AND id = ?
		AND rg_track_gain IS NULL AND loudness_state = 'measured'`, libID, id).Scan(&gain)
	return gain.Float64, err == nil && gain.Valid
}

// SetMark changes the favorite flag or the rating of an item; nil leaves a
// value as it is.
func (s *Store) SetMark(ctx context.Context, libID, kind, id string, favorite *bool, rating *int) error {
	if !source.ValidItemKind(kind) {
		return fmt.Errorf("%q is not track, album or artist", kind)
	}
	if rating != nil && (*rating < 0 || *rating > 5) {
		return errors.New("rating must be 0 to 5")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at)
		VALUES (?1, ?2, ?3, coalesce(?4, 0), coalesce(?5, 0), unixepoch())
		ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = coalesce(?4, favorite),
			rating = coalesce(?5, rating), changed_at = unixepoch()`, libID, kind, id, favorite, rating)
	return err
}

func (s *Store) Favorites(ctx context.Context, libID string) (source.SearchResult, error) {
	var res source.SearchResult
	var err error
	fav := func(kind, table string) string {
		return "EXISTS (SELECT 1 FROM marks m WHERE m.library_id = " + table + ".library_id AND m.kind = '" + kind +
			"' AND m.id = " + table + ".id AND m.favorite = 1)"
	}
	if res.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND "+fav(source.ItemTrack, "t")+" ORDER BY t.title COLLATE NOCASE", libID); err != nil {
		return res, err
	}
	if res.Albums, err = s.queryAlbums(ctx, libID, "AND "+fav(source.ItemAlbum, "al"), 0); err != nil {
		return res, err
	}
	res.Artists, err = s.queryArtists(ctx, libID, "AND "+fav(source.ItemArtist, "ar"))
	return res, err
}

// artistTracks is the WHERE for the tracks of an artist (?1 library, ?2
// artist): as album artist or as one of the track's artists.
const artistTracks = `t.library_id = ?1 AND (t.artist_id = ?2 OR t.id IN (SELECT item_id FROM item_artists
	WHERE library_id = ?1 AND kind = 'track' AND artist_id = ?2))`

// ArtistInfo is an artist's name, marks and counts.
func (s *Store) ArtistInfo(ctx context.Context, libID, id string) (source.ArtistInfo, error) {
	artists, err := s.queryArtists(ctx, libID, "AND ar.id = ?", id)
	if err != nil {
		return source.ArtistInfo{}, err
	}
	if len(artists) == 0 {
		return source.ArtistInfo{}, fmt.Errorf("artist %s: %w", id, source.ErrNotFound)
	}
	info := source.ArtistInfo{Artist: artists[0], Similar: []source.Artist{}}
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks t WHERE "+artistTracks, libID, id).Scan(&info.TrackCount)
	return info, err
}

// ArtistPaths lists files of an artist's tracks, album by album.
func (s *Store) ArtistPaths(ctx context.Context, libID, id string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT t.path FROM tracks t WHERE "+artistTracks+
		" AND t.missing = 0 ORDER BY t.album_id, t.disc_no, t.track_no, t.path COLLATE natural_order LIMIT ?3", libID, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
