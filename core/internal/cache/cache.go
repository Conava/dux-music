// Package cache keeps copies of server tracks on disk, so they play while the
// server is unreachable. Offline rules cover one server library or all of
// them; a copy stays while a rule holds it. The size limit evicts only what
// the dynamic rules (played, mostPlayed) hold, least recently played first.
package cache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

const (
	Topic = "cache"
	// TopicState carries a transfer.Event: the kept items and tracks that
	// changed, at most twice a second.
	TopicState = "cacheState"
	// TopicStored carries each source.Track that was just kept on this device.
	TopicStored = "cacheStored"
	// TopicBuffered carries each source.Track whose prefetched copy is complete.
	TopicBuffered = "cacheBuffered"

	// configKey held a library's offline rules in its library config, before
	// they moved to cache.json.
	configKey = "cache"

	DefaultLimit = 10e9
	minLimit     = 100e6

	maxFileBytes = transfer.MaxFileBytes
	// A probe reads about the first minute or two of a lossy file, or 30
	// seconds of FLAC; that is enough for its loudness.
	probeBytes   = 4 << 20
	probeTimeout = time.Minute
	// coverSize matches the size the UI asks browse.cover for, so the
	// prefetched cover is the file it loads offline.
	coverSize = 600
)

var migrations = []string{
	`CREATE TABLE entries (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		file       TEXT NOT NULL,
		size       INTEGER NOT NULL,
		added      INTEGER NOT NULL,
		used       INTEGER NOT NULL,
		track      TEXT NOT NULL,
		gain       REAL,
		PRIMARY KEY (library_id, id)
	);
	CREATE INDEX entries_used ON entries (used);`,
	// Copies cached before rules count as played when they were last used.
	`ALTER TABLE entries ADD COLUMN played INTEGER NOT NULL DEFAULT 0;
	UPDATE entries SET played = used;
	CREATE TABLE covers (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		rule       TEXT NOT NULL,
		static     INTEGER NOT NULL,
		PRIMARY KEY (library_id, rule, id)
	);
	CREATE INDEX covers_track ON covers (library_id, id);`,
	// Where a copy's music starts and ends; NULL is not measured yet.
	// probes holds the gain measured from the start of server tracks that
	// aren't cached and have no ReplayGain values.
	`ALTER TABLE entries ADD COLUMN silence_start REAL;
	ALTER TABLE entries ADD COLUMN silence_end REAL;
	CREATE TABLE probes (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		gain       REAL NOT NULL,
		PRIMARY KEY (library_id, id)
	);`,
	// Tracks no rule or prefetch downloads; track is the last copy's snapshot.
	`CREATE TABLE excluded (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		track      TEXT NOT NULL,
		PRIMARY KEY (library_id, id)
	);`,
	// A server playlist's name as its rule last read it, for when its
	// library is off: the library index holds no server playlists.
	`CREATE TABLE names (
		library_id TEXT NOT NULL,
		rule       TEXT NOT NULL,
		name       TEXT NOT NULL,
		PRIMARY KEY (library_id, rule)
	);`,
	// Tracks rules leave alone; see source.AgeBlocked.
	`CREATE TABLE given_up (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		PRIMARY KEY (library_id, id)
	);`,
	// Why a track has no copy although a rule wants one, as a code.
	`CREATE TABLE skipped (
		library_id TEXT NOT NULL,
		id         TEXT NOT NULL,
		code       TEXT NOT NULL,
		PRIMARY KEY (library_id, id)
	);
	INSERT INTO skipped (library_id, id, code) SELECT library_id, id, '` + codeFailed + `' FROM given_up;`,
	// When a server first listed far less than a rule holds.
	`CREATE TABLE doubts (
		library_id TEXT NOT NULL,
		rule       TEXT NOT NULL,
		since      INTEGER NOT NULL,
		PRIMARY KEY (library_id, rule)
	);`,

	// When a track was given up, so it is tried again later. Two skip codes
	// are no longer produced.
	`ALTER TABLE given_up ADD COLUMN since INTEGER NOT NULL DEFAULT 0;
	UPDATE given_up SET since = unixepoch();
	UPDATE skipped SET code = 'ageRestricted' WHERE code = 'ageNotConfirmed';
	DELETE FROM skipped WHERE code = 'needsJsRuntime';`,
}

type Config struct {
	// Dir holds the copies and their index; ConfigDir the size limit.
	Dir       string
	ConfigDir string
	Libraries *library.Manager
	Meter     *loudness.Meter
	Publish   func(topic string, data any)
	// HasSubscriber says whether anyone listens to a topic; nil is someone.
	HasSubscriber func(topic string) bool
	// LocalPlaylist returns a local playlist's tracks; the server tracks of
	// one kept on this device are cached.
	LocalPlaylist func(ctx context.Context, id string) ([]source.Track, error)
	// MostPlayed lists the tracks of every library by all-time play count.
	MostPlayed func(ctx context.Context) ([]source.Track, error)
	// CountsComplete says whether MostPlayed holds a server library's own play
	// counts yet; nil is always. Call it before MostPlayed.
	CountsComplete func(ctx context.Context, library string) bool
	// Prefetched is told that the copy of a track ahead is ready, or that a
	// held track's file is gone.
	Prefetched func(ref source.Ref)
	// CopyLoaded has the player write the playing track, once it has loaded all
	// of it, to a file named base plus an extension; nil if nothing plays here.
	CopyLoaded func(ctx context.Context, ref source.Ref, base string) (string, error)
	// WatchMetered says whether the connection is metered and calls
	// onChange on every change after; nil is never metered.
	WatchMetered func(ctx context.Context, onChange func(bool)) bool
}

type job struct {
	track source.Track
	// sync jobs come from rules other than played; they never evict each
	// other.
	sync bool
	// from is a prefetched copy that left the buffer.
	from *buffered
}

type Cache struct {
	cfg    Config
	db     *library.DB
	client *http.Client
	stall  time.Duration

	mu     sync.Mutex
	limit  int64
	queue  []job
	queued map[source.Ref]bool
	wanted map[source.Ref]bool
	// excluded mirrors the excluded table.
	excluded map[source.Ref]bool
	// givenUp mirrors the given_up table.
	givenUp map[source.Ref]time.Time
	current *job
	// stopped is set when the current download was cancelled to wait for a
	// connection that isn't metered.
	stopped bool
	// top is each library's tracks by play count, for mostPlayed rules; ""
	// holds those of every server library.
	top map[string][]source.Track
	// topOver are the libraries top[""] was read over, partial those whose
	// server counts the lists lack.
	topOver []string
	partial map[string]bool
	// topFailed is when reading the play counts last failed; zero after a
	// success.
	topFailed time.Time
	// listSeq numbers the listings; written and topAt are the numbers of those
	// last written, per rule and per list of top.
	listSeq uint64
	written map[listKey]uint64
	topAt   map[string]uint64
	// ruleList holds the offline rules, as saved in cache.json;
	// unknownRules the saved entries this version can't read.
	ruleList     []Rule
	unknownRules []any
	// rulesUnread is set while cache.json couldn't be read at the start:
	// the rules are unknown, not gone, so nothing is dropped for them.
	rulesUnread bool
	// cancel stops the current download.
	cancel context.CancelFunc
	full   bool
	// online remembers which libraries were available, so a library that
	// comes back is synced once instead of on every status change.
	online map[string]bool
	wake   chan struct{}
	// probing holds one probe at a time.
	probing chan struct{}
	// fileMu orders the read-modify-writes of cache.json; rulesMu the rule
	// edits; exMu the exclusion edits against setCover and store, so no rule
	// covers and no copy is stored of a track that was just excluded, and what
	// is worked out from the index (rank, recompute) against newer results.
	// rulesMu goes before exMu, exMu before mu.
	fileMu  sync.Mutex
	rulesMu sync.Mutex
	exMu    sync.Mutex
	pre     prefetch
	board   *holdoff.Board
	poll    time.Duration
	// pause spaces out the downloads from a service that can refuse them.
	pause time.Duration
	// changes counts the copies that came or went.
	changes atomic.Uint64
	// lists are the last reads of what the rules for one item cover. syncs
	// counts the syncs of each library under way, and synced has those that had
	// one. waiting is the code downloads waited for at the last look.
	lists map[listKey]listing
	// albums are those read for a rule, as long as they are of use to it.
	albums  map[listKey]map[string]albumRead
	syncs   map[string]int
	synced  map[string]bool
	waiting string
	// misses are the tracks of rules whose download failed.
	misses      map[source.Ref]miss
	tally       holdoff.Tally
	recheckTick time.Duration
	notify      transfer.Notifier
	// status coalesces the "changed" events.
	status transfer.Notifier
	// includes coalesces the syncs Include starts per library.
	includes Burst

	// ctx is the context of work, which holds the goroutines Close waits for.
	ctx  context.Context
	work *lifecycle.Group
}

func Open(ctx context.Context, cfg Config) (*Cache, error) {
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	db, err := library.OpenDB(ctx, filepath.Join(cfg.Dir, "index.db"), migrations)
	if err != nil {
		return nil, err
	}
	lk := link.New(link.Tuned(func(tr *http.Transport) { tr.ResponseHeaderTimeout = 30 * time.Second }))
	c := &Cache{cfg: cfg, db: db, board: holdoff.New(cfg.Libraries.StreamsWait), poll: holdoff.Poll, pause: holdoff.Pause, client: &http.Client{Transport: lk, CheckRedirect: source.SameOrigin}, stall: transfer.StallTimeout, limit: loadLimit(cfg.ConfigDir),
		queued: map[source.Ref]bool{}, wanted: map[source.Ref]bool{}, excluded: map[source.Ref]bool{}, givenUp: map[source.Ref]time.Time{}, online: map[string]bool{}, top: map[string][]source.Track{}, partial: map[string]bool{},
		lists: map[listKey]listing{}, written: map[listKey]uint64{}, topAt: map[string]uint64{}, albums: map[listKey]map[string]albumRead{}, syncs: map[string]int{}, synced: map[string]bool{}, misses: map[source.Ref]miss{}, recheckTick: holdoff.RecheckTick,
		wake: make(chan struct{}, 1), probing: make(chan struct{}, 1),
		// Nothing plays until a status says so: a queue change before the first
		// status fetches nothing.
		pre: prefetch{buf: map[source.Ref]*buffered{}, copying: map[source.Ref]bool{}, leaving: map[source.Ref]chan struct{}{}, wake: make(chan struct{}, 1), status: player.Status{State: player.StateStopped}}}
	c.work = lifecycle.New()
	c.ctx = c.work.Context()
	c.notify.Every, c.notify.Report = transfer.Every, c.report
	c.status.Every, c.status.Report = statusEvery, c.tellChanged
	c.includes.Run = func(ctx context.Context, lib string) { c.Sync(ctx, lib, all) }
	c.includes.Spawn = c.Spawn
	c.loadRules()
	if err := c.keepEveryCopy(ctx); err != nil {
		c.work.Cancel()
		db.Close()
		return nil, fmt.Errorf("size the cache: %w", err)
	}
	if err := c.loadExcluded(ctx); err != nil {
		c.work.Cancel()
		db.Close()
		return nil, fmt.Errorf("read the excluded tracks: %w", err)
	}
	if err := c.loadGivenUp(ctx); err != nil {
		c.work.Cancel()
		db.Close()
		return nil, fmt.Errorf("read the tracks given up: %w", err)
	}
	if err := c.migrate(ctx); err != nil {
		c.work.Cancel()
		db.Close()
		return nil, fmt.Errorf("move the offline settings to rules: %w", err)
	}
	c.sweep(ctx)
	return c, nil
}

// Spawn runs f in the background for Close to wait on, and reports false
// without running it once the cache has closed.
func (c *Cache) Spawn(f func()) bool { return c.work.Go(f) }

// closeWait bounds Close: a file write or an ffmpeg measurement doesn't stop
// the moment it is cancelled.
const closeWait = 3 * time.Second

// Close stops the downloads, the prefetch and the measuring, waits up to
// closeWait for them and closes the index.
func (c *Cache) Close() error {
	if !c.work.Close(closeWait) {
		log.Infof("cache: stopped waiting for background work after %s", closeWait)
	}
	c.notify.Close()
	c.status.Close()
	if lk, ok := c.client.Transport.(*link.Link); ok {
		lk.Close()
	}
	return c.db.Close()
}

func fileName(ref source.Ref) string {
	h := sha256.Sum256([]byte(ref.Library + "\x00" + ref.ID))
	return hex.EncodeToString(h[:12])
}

// sweep removes what an interrupted run left: partial downloads, rows whose
// file is gone and files without a row.
func (c *Cache) sweep(ctx context.Context) {
	files := map[string]bool{}
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id, file FROM entries")
	if err != nil {
		return
	}
	var gone []source.Ref
	for rows.Next() {
		var ref source.Ref
		var f string
		if err := rows.Scan(&ref.Library, &ref.ID, &f); err != nil {
			// Its file would be removed as a stray one.
			rows.Close()
			log.Warnf("cache: read the stored copies: %v", err)
			return
		}
		if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, ref)
			continue
		}
		files[f] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		log.Warnf("cache: read the stored copies: %v", err)
		return
	}
	for _, ref := range gone {
		c.dropEntry(ctx, ref)
	}
	matches, err := filepath.Glob(filepath.Join(c.cfg.Dir, "*", "*"))
	if err != nil {
		log.Warnf("cache: can't list the stored files: %v", err)
	}
	matches = append(matches, filepath.Join(c.cfg.Dir, "probe"), filepath.Join(c.cfg.Dir, "probe.part"))
	for _, m := range matches {
		if !files[m] {
			if err := os.Remove(m); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Warnf("cache: can't remove the stray file %s: %v", m, err)
			}
		}
	}
}

// dropEntry forgets an entry whose file is gone.
func (c *Cache) dropEntry(ctx context.Context, ref source.Ref) {
	defer c.changes.Add(1)
	if _, err := c.db.ExecContext(ctx, "DELETE FROM entries WHERE library_id = ? AND id = ?", ref.Library, ref.ID); err != nil {
		log.Warnf("cache: can't forget the missing copy of %s/%s: %v", ref.Library, ref.ID, err)
	}
}

// Cached implements library.Offline.
func (c *Cache) Cached(ctx context.Context, ref source.Ref) (player.Stream, bool) {
	var f string
	var gain, start, end sql.NullFloat64
	err := c.db.QueryRowContext(ctx, "SELECT file, gain, silence_start, silence_end FROM entries WHERE library_id = ? AND id = ?",
		ref.Library, ref.ID).Scan(&f, &gain, &start, &end)
	if err != nil {
		return player.Stream{}, false
	}
	info, err := os.Stat(f)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			c.dropEntry(ctx, ref)
		}
		return player.Stream{}, false
	}
	if c.noSong(f, info.Size()) {
		c.removeBroken(ctx, ref, f)
		return player.Stream{}, false
	}
	if _, err := c.db.ExecContext(ctx, "UPDATE entries SET used = unixepoch() WHERE library_id = ? AND id = ? AND used < unixepoch() - 60",
		ref.Library, ref.ID); err != nil {
		log.Warnf("cache: can't note the use of %s/%s: %v", ref.Library, ref.ID, err)
	}
	st := player.Stream{URL: f, Silence: loudness.Silence{Start: start.Float64, End: end.Float64}}
	if gain.Valid {
		st.GainDB = &gain.Float64
	}
	return st, true
}

// Changes implements library.Offline.
func (c *Cache) Changes() uint64 { return c.changes.Load() }

func (c *Cache) Has(ctx context.Context, ref source.Ref) (has, known bool) {
	var f string
	err := c.db.QueryRowContext(ctx, "SELECT file FROM entries WHERE library_id = ? AND id = ?", ref.Library, ref.ID).Scan(&f)
	if errors.Is(err, sql.ErrNoRows) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	_, err = os.Stat(f)
	if err == nil {
		return true, true
	}
	return false, errors.Is(err, fs.ErrNotExist)
}

func (c *Cache) Snapshot(ctx context.Context, ref source.Ref) (source.Track, bool) {
	var data string
	if c.db.QueryRowContext(ctx, "SELECT track FROM entries WHERE library_id = ? AND id = ?", ref.Library, ref.ID).Scan(&data) != nil {
		return source.Track{}, false
	}
	var t source.Track
	return t, json.Unmarshal([]byte(data), &t) == nil
}
