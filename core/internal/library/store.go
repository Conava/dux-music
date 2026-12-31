// Package library keeps the configured libraries and the index of local
// libraries in SQLite. Every row is keyed by library id and item id.
package library

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"
	"modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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

	// Whether a server's track is a music video. YouTube Music is read again
	// to fill it.
	`ALTER TABLE tracks ADD COLUMN video INTEGER NOT NULL DEFAULT 0;
	UPDATE libraries SET last_scan = 1 WHERE kind = 'ytmusic' AND last_scan > 0;`,

	// v moves with every change to what a track search reads, so rows it holds in memory are known to be old. Other
	// writes to tracks, such as loudness, leave it.
	`CREATE TABLE search_version (v INTEGER NOT NULL);
	INSERT INTO search_version VALUES (0);
	CREATE TRIGGER search_added AFTER INSERT ON tracks BEGIN UPDATE search_version SET v = v + 1; END;
	CREATE TRIGGER search_removed AFTER DELETE ON tracks BEGIN UPDATE search_version SET v = v + 1; END;
	CREATE TRIGGER search_changed AFTER UPDATE OF library_id, id, title, artist, album, year ON tracks
		WHEN old.title IS NOT new.title OR old.artist IS NOT new.artist OR old.album IS NOT new.album
			OR old.year IS NOT new.year OR old.id IS NOT new.id OR old.library_id IS NOT new.library_id
		BEGIN UPDATE search_version SET v = v + 1; END;`,

	// match_key finds the copies of a song in other libraries; copy_picks
	// remembers which of them a song plays from.
	`ALTER TABLE tracks ADD COLUMN match_key TEXT NOT NULL DEFAULT '';
	UPDATE tracks SET match_key = match_key(title, artist, coalesce((SELECT a.name FROM item_artists ia
		JOIN artists a ON a.library_id = ia.library_id AND a.id = ia.artist_id
		WHERE ia.library_id = tracks.library_id AND ia.kind = 'track' AND ia.item_id = tracks.id AND ia.pos = 0), ''));
	CREATE INDEX tracks_match ON tracks (match_key);
	CREATE TABLE copy_picks (
		library_id   TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		track_id     TEXT NOT NULL,
		pick_library TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		pick_id      TEXT NOT NULL,
		PRIMARY KEY (library_id, track_id)
	);`,
	// Release types, original years and disc titles. mtime 0 rereads the local
	// files that are there (missing ones are read when they are back), and
	// last_scan 1 sends a server to a new walk at its next check.
	`ALTER TABLE tracks ADD COLUMN disc_title TEXT NOT NULL DEFAULT '';
	ALTER TABLE tracks ADD COLUMN release_type TEXT NOT NULL DEFAULT '';
	ALTER TABLE tracks ADD COLUMN original_year INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE albums ADD COLUMN original_year INTEGER NOT NULL DEFAULT 0;
	UPDATE tracks SET mtime = 0 WHERE path <> '' AND missing = 0;
	UPDATE libraries SET last_scan = 1 WHERE kind IN ('subsonic', 'jellyfin') AND last_scan > 0;`,

	// When a heart was set or first seen, the places of hearts and albums in
	// their service's lists, and what was added to playlists of a service
	// that dates nothing (track '' marks a playlist as seen).
	`ALTER TABLE marks ADD COLUMN hearted_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE marks ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
	UPDATE marks SET hearted_at = changed_at WHERE favorite = 1;
	ALTER TABLE albums ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE playlist_added (
		library_id  TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		playlist_id TEXT NOT NULL,
		track_id    TEXT NOT NULL,
		added       INTEGER NOT NULL DEFAULT 0,
		track       TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (library_id, playlist_id, track_id)
	);`,

	// When a song was added, in unix seconds (0: its source gives no date): a
	// file rewritten later keeps it, mtime moves.
	`ALTER TABLE tracks ADD COLUMN added INTEGER NOT NULL DEFAULT 0;
	UPDATE tracks SET added = mtime / 1000000000 WHERE mtime > 0;`,

	// A local file's own picture: its cached copy, its id in cover_id (an
	// album's cover_id is the id of the picture in its cover). mtime 0 rereads
	// the local files that are there for it.
	`ALTER TABLE tracks ADD COLUMN cover TEXT NOT NULL DEFAULT '';
	CREATE INDEX tracks_picture ON tracks (library_id, cover_id) WHERE cover <> '';
	UPDATE tracks SET mtime = 0 WHERE path <> '' AND missing = 0;`,

	// The picture ids tracks no longer have, and whose they were.
	`CREATE TABLE old_pictures (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		id         TEXT NOT NULL,
		track_id   TEXT NOT NULL,
		album_id   TEXT NOT NULL,
		PRIMARY KEY (library_id, id)
	);`,

	// The picture addresses of an online catalog's artists, in the library's own
	// list or not. url '' is an artist whose page has none.
	`CREATE TABLE artist_pictures (
		library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		id         TEXT NOT NULL,
		url        TEXT NOT NULL,
		at         INTEGER NOT NULL,
		PRIMARY KEY (library_id, id)
	);
	CREATE INDEX artist_pictures_at ON artist_pictures (at);`,

	// When the app first saw a track in its library, shown where its source
	// gives no date, and a song in a server playlist. Both are apart from the
	// added columns, which feed Recently added. Rows from before get the
	// earliest date held for them, else now.
	`ALTER TABLE tracks ADD COLUMN first_seen INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX playlist_added_track ON playlist_added (library_id, track_id);
	UPDATE tracks SET first_seen = coalesce((SELECT min(d) FROM (
		SELECT m.hearted_at AS d FROM marks m WHERE m.library_id = tracks.library_id AND m.kind = 'track'
			AND m.id = tracks.id AND m.favorite = 1 AND m.hearted_at > 0
		UNION ALL SELECT p.added FROM playlist_added p WHERE p.library_id = tracks.library_id AND p.track_id = tracks.id AND p.added > 0
		UNION ALL SELECT a.added FROM albums a WHERE a.library_id = tracks.library_id AND a.id = tracks.album_id AND a.added > 0
	)), unixepoch()) WHERE added = 0;
	DROP INDEX playlist_added_track;
	ALTER TABLE playlist_added ADD COLUMN seen INTEGER NOT NULL DEFAULT 0;
	UPDATE playlist_added SET seen = coalesce(nullif(added, 0), unixepoch()) WHERE track_id <> '';`,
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
	cursors  cursors
	index    searchIndex
	// gone remembers the rows of songs the app removed from server playlists,
	// so that an undo keeps their dates. goneMu is never held over the database.
	goneMu sync.Mutex
	gone   map[goneSong]goneRow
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

func (s *Store) Close() error {
	s.index.close()
	return s.db.Close()
}
