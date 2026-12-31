// Package history records what was listened to on this device: every listen,
// the user's favorites and ratings and when a followed artist's releases
// showed up. Its answers (play counts, the history list, the "most played" and
// "recently played" shelves) are about the listens that counted as plays (half
// the track or 4 minutes).
package history

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The track column is a snapshot of the track, so the history shows even while
// its library is offline.
var migrations = []string{`
CREATE TABLE plays (
	library   TEXT NOT NULL,
	track_id  TEXT NOT NULL,
	album_id  TEXT NOT NULL,
	played_at INTEGER NOT NULL,
	track     TEXT NOT NULL
);
CREATE INDEX plays_track ON plays(library, track_id);
CREATE INDEX plays_album ON plays(library, album_id);
CREATE INDEX plays_time ON plays(played_at);`,

	// Each server's own play counts (only played tracks), with when they
	// were read (at, unix s) and by which refresh (gen, unix ns).
	`CREATE TABLE server_counts (
	library  TEXT NOT NULL,
	track_id TEXT NOT NULL,
	count    INTEGER NOT NULL,
	last     INTEGER NOT NULL,
	at       INTEGER NOT NULL,
	gen      INTEGER NOT NULL,
	track    TEXT NOT NULL,
	PRIMARY KEY (library, track_id)
);
CREATE TABLE server_refresh (
	library   TEXT PRIMARY KEY,
	full_at   INTEGER NOT NULL DEFAULT 0,
	recent_at INTEGER NOT NULL DEFAULT 0
);`,

	// Plays are kept for good, so the counts per track and album read their
	// ids and times from an index without touching the track snapshots.
	`DROP INDEX plays_track;
DROP INDEX plays_album;
CREATE INDEX plays_track ON plays(library, track_id, played_at);
CREATE INDEX plays_album ON plays(library, album_id, played_at);`,

	// counted marks a server whose counts were stored from a whole read. The
	// full read is due again, so one read before the mark existed gets it soon.
	`ALTER TABLE server_refresh ADD COLUMN counted INTEGER NOT NULL DEFAULT 0;
UPDATE server_refresh SET full_at = 0;`,

	// One row per listen, counted or not, pointing at its track and at what
	// it was played from. See record.go for id, the codes and the flags (16 is
	// a play whose old snapshot can't be read). The old plays become counted
	// listens with nothing known but their track and time.
	`CREATE TABLE tracks (
	id       INTEGER PRIMARY KEY,
	library  TEXT NOT NULL,
	track_id TEXT NOT NULL,
	album_id TEXT NOT NULL,
	track    TEXT NOT NULL,
	UNIQUE (library, track_id)
);
CREATE TABLE sources (
	id      INTEGER PRIMARY KEY,
	kind    TEXT NOT NULL,
	library TEXT NOT NULL,
	ref     TEXT NOT NULL,
	name    TEXT NOT NULL,
	UNIQUE (kind, library, ref)
);
CREATE TABLE listens (
	id         INTEGER PRIMARY KEY,
	track      INTEGER NOT NULL,
	source     INTEGER,
	utc_offset INTEGER,
	counted    INTEGER NOT NULL,
	heard      INTEGER,
	start_pos  INTEGER,
	end_pos    INTEGER,
	duration   INTEGER,
	began      INTEGER,
	ended      INTEGER,
	flags      INTEGER NOT NULL
);
CREATE TABLE reactions (
	at       INTEGER NOT NULL,
	library  TEXT NOT NULL,
	kind     TEXT NOT NULL,
	id       TEXT NOT NULL,
	what     TEXT NOT NULL,
	value    INTEGER NOT NULL,
	imported INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX reactions_item ON reactions(library, id, kind, what);
CREATE TABLE releases (
	library    TEXT NOT NULL,
	artist_id  TEXT NOT NULL,
	album_id   TEXT NOT NULL,
	first_seen INTEGER NOT NULL,
	baseline   INTEGER NOT NULL,
	PRIMARY KEY (library, artist_id, album_id)
) WITHOUT ROWID;

-- A track takes the album of the newest play that names one and the newest
-- snapshot that reads, one with an album before one without.
INSERT INTO tracks (library, track_id, album_id, track)
SELECT library, track_id, newest, snapshot FROM (
	SELECT library, track_id,
		first_value(album_id) OVER (PARTITION BY library, track_id ORDER BY album_id = '', played_at DESC, rowid DESC) AS newest,
		first_value(track) OVER readable AS snapshot,
		row_number() OVER readable AS n
	FROM plays
	WINDOW readable AS (PARTITION BY library, track_id ORDER BY
		CASE WHEN json_valid(CAST(track AS TEXT)) THEN json_type(CAST(track AS TEXT)) = 'object' ELSE 0 END DESC,
		album_id = '', played_at DESC, rowid DESC)
) WHERE n = 1;

-- A play's id is its time times 1000, or the next one free after the plays
-- before it, also with more than 1000 in one second.
INSERT INTO listens (id, track, counted, flags)
SELECT p.place + max(p.at * 1000 - p.place) OVER (ORDER BY p.place), t.id, 1,
	CASE WHEN json_valid(CAST(p.track AS TEXT)) AND json_type(CAST(p.track AS TEXT)) = 'object' THEN 0 ELSE 16 END
FROM (SELECT *, row_number() OVER (ORDER BY at, n) AS place FROM
	(SELECT rowid AS n, library, track_id, track, min(max(CAST(played_at AS INTEGER), 0), 8589934592) AS at FROM plays)) p
JOIN tracks t ON t.library = p.library AND t.track_id = p.track_id;

CREATE INDEX listens_track ON listens(track) WHERE counted = 1;
DROP TABLE plays;`,

	// sources is rebuilt for its new key, keeping the ids the listens point at.
	`CREATE TABLE sources_new (
	id      INTEGER PRIMARY KEY,
	kind    TEXT NOT NULL,
	library TEXT NOT NULL,
	ref     TEXT NOT NULL,
	name    TEXT NOT NULL,
	shelf   TEXT NOT NULL DEFAULT ''
);
INSERT INTO sources_new (id, kind, library, ref, name) SELECT id, kind, library, ref, name FROM sources;
DROP TABLE sources;
ALTER TABLE sources_new RENAME TO sources;
-- Without an id (a search, loose files) only the name tells two apart.
CREATE UNIQUE INDEX sources_origin ON sources(kind, library, ref, shelf, CASE WHEN ref = '' THEN name ELSE '' END);
-- Why autoplay chose a listen's track; seed is the tracks row of the seed.
CREATE TABLE autoplay (
	listen INTEGER PRIMARY KEY,
	mode   INTEGER NOT NULL,
	seed   INTEGER,
	signal INTEGER,
	-- the ranking that chose, 0 the source's own order
	policy INTEGER NOT NULL DEFAULT 0
);
-- What was suggested and what was done with it, counted per local day.
CREATE TABLE suggestions (
	day       INTEGER NOT NULL,
	shelf     TEXT NOT NULL,
	library   TEXT NOT NULL,
	kind      TEXT NOT NULL,
	id        TEXT NOT NULL,
	artist_id TEXT NOT NULL,
	artist    TEXT NOT NULL,
	shown     INTEGER NOT NULL,
	opened    INTEGER NOT NULL,
	played    INTEGER NOT NULL,
	rejected  INTEGER NOT NULL,
	position  INTEGER,
	-- shown while another item of the shelf was opened or played
	passed    INTEGER NOT NULL,
	-- the row of the page the shelf stood in at the best position
	"row"     INTEGER NOT NULL,
	-- the ranking that ordered it, 0 the service's own order
	policy    INTEGER NOT NULL,
	-- what brought the item, "" when nothing says
	reason    TEXT NOT NULL,
	seed_kind TEXT NOT NULL,
	seed_id   TEXT NOT NULL,
	-- set where seed_id is of a library
	seed_library TEXT NOT NULL,
	PRIMARY KEY (day, shelf, library, kind, id, policy, reason, seed_kind, seed_id, seed_library)
) WITHOUT ROWID;
CREATE INDEX suggestions_artist ON suggestions(library, artist_id, artist, day);
`,

	// The last check of each followed artist and what the page listed then.
	// A row also says that releases holds all of the first page read.
	`CREATE TABLE release_checks (
	library   TEXT NOT NULL,
	artist_id TEXT NOT NULL,
	checked   INTEGER NOT NULL,
	albums    TEXT NOT NULL,
	PRIMARY KEY (library, artist_id)
) WITHOUT ROWID;`,

	// Per library: the followed list as last read, and until when the
	// service is left alone after refusing a check.
	`CREATE TABLE release_libraries (
	library  TEXT PRIMARY KEY,
	followed TEXT,
	resting  INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;`,

	recommendTables,
	blockTables,
	dislikeTables,
}

// Play is one counted play; PlayedAt is unix seconds.
type Play struct {
	Track    source.Track `json:"track"`
	PlayedAt int64        `json:"playedAt"`
}

// Count is a track or album with how often and when it was last played.
type Count struct {
	Track      *source.Track `json:"track,omitempty"`
	Album      *source.Album `json:"album,omitempty"`
	Artist     *Artist       `json:"artist,omitempty"`
	Count      int           `json:"count"`
	LastPlayed int64         `json:"lastPlayed"`
}

// Artist is an artist of a library; ID is empty when the library doesn't
// know the name as an artist.
type Artist struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	Name    string `json:"name"`
}

type stat struct {
	n    int
	last int64
}

type Store struct {
	db  *library.DB
	now func() time.Time
	// loc is the zone of the statistics' days and of new listens; nil is the
	// system's.
	loc *time.Location
	// Server says whether a library is a server; its items keep the play
	// counts the server reports. Set before the first Annotate.
	Server func(lib string) bool
	// Sources are the working libraries; servers among them add their own
	// counts to Top. Set before the first Top.
	Sources func(ctx context.Context) ([]source.Source, error)
	// Local are the follows and unfollows of a library that its account
	// doesn't hear of; nil is none. Set before the first SetFollowed.
	Local func(ctx context.Context, library string) (followed, unfollowed []string, err error)
	// Recording says whether listening (listens, favorites, ratings, playlist
	// edits) and what became of suggestions are to be stored; nil stores both.
	// Set before the first write.
	Recording func() (listening, suggestions bool)
	// Moves maps a library's merged album ids to the albums they became
	// (library.Store.AlbumMoves); FollowMoves rewrites tracks with them.
	Moves func(ctx context.Context, lib string) (map[string]string, error)
	// Released hears of releases listed for the first time. It must not call
	// the store or wait. Set before the first check.
	Released func()
	// bg is the store's lifetime, for the background full reads.
	bg     context.Context
	cancel context.CancelFunc

	// Counts per track and album key, so browse replies get their play
	// counts without a query per item.
	mu     sync.Mutex
	tracks map[string]stat
	albums map[string]stat
	// fetching has a channel per running refresh (library and kind).
	fetching map[string]chan struct{}
	// writing orders what writes listens, so that an import's chunks let others
	// in and a reload sees no row whose count isn't added yet. It guards
	// running and cleared.
	writing sync.Mutex
	// unstored counts, under writing, what was switched off when it happened,
	// so that its Undo takes nothing older away.
	unstored map[undoable]int
	// prunedOn is the day old suggestions were last dropped.
	prunedOn int
	// running is the listen Record has yet to complete.
	running running
	// cleared counts Clear and Prune, which stop an import under way, and
	// clearedAt is when the last Clear was done.
	cleared   int
	clearedAt time.Time
	// changed are the libraries whose stored server counts moved since announced.
	changed  map[string]bool
	announce atomic.Pointer[func(data map[string]any)]
	// startMu keeps a refresh from starting while Close waits for work.
	startMu sync.Mutex
	work    sync.WaitGroup
	// epochs counts each library's account changes; a read that began under
	// an older count is dropped. forgetMu orders a write against the change.
	forgetMu sync.RWMutex
	epochs   map[string]int
}

func key(lib, id string) string { return lib + "\x00" + id }

func Open(ctx context.Context, path string) (*Store, error) { return OpenAt(ctx, path, time.Now) }

// OpenAt is Open with a clock of its own.
func OpenAt(ctx context.Context, path string, now func() time.Time) (*Store, error) {
	db, err := library.OpenDB(ctx, path, migrations)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: now, fetching: map[string]chan struct{}{}, changed: map[string]bool{}}
	s.bg, s.cancel = context.WithCancel(context.Background())
	return s, s.reload(ctx)
}

func (s *Store) Close() error {
	s.startMu.Lock()
	s.cancel()
	s.startMu.Unlock()
	s.work.Wait()
	return s.db.Close()
}

func (s *Store) reload(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, countsQuery)
	if err != nil {
		return err
	}
	defer rows.Close()
	tracks, albums := map[string]stat{}, map[string]stat{}
	for rows.Next() {
		var lib, id, album string
		var st stat
		if err := rows.Scan(&lib, &id, &album, &st.n, &st.last); err != nil {
			return err
		}
		if id != "" {
			tracks[key(lib, id)] = st
		}
		if album != "" {
			a := albums[key(lib, album)]
			albums[key(lib, album)] = stat{a.n + st.n, max(a.last, st.last)}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.tracks, s.albums = tracks, albums
	s.mu.Unlock()
	return nil
}

// countsQuery is the plays of each track, from the index.
const countsQuery = `SELECT t.library, t.track_id, t.album_id, g.n, g.last FROM
	(SELECT track, COUNT(*) AS n, MAX(id) / 1000 AS last FROM listens WHERE counted = 1 GROUP BY track) g
	JOIN tracks t ON t.id = g.track`

// FollowMoves rewrites tracks recorded under an album id that has since
// moved to another album (Moves), so they count for the album it became.
func (s *Store) FollowMoves(ctx context.Context) error {
	if s.Moves == nil {
		return nil
	}
	used, err := s.playedAlbums(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rewritten int64
	for _, lib := range slices.Sorted(maps.Keys(used)) {
		moves, err := s.Moves(ctx, lib)
		if err != nil {
			return fmt.Errorf("album moves of %s: %w", lib, err)
		}
		for _, old := range used[lib] {
			to, ok := moves[old]
			if !ok {
				continue
			}
			// The cover id of a local album is its album id.
			res, err := tx.ExecContext(ctx, `UPDATE tracks SET album_id = ?3, track = CASE WHEN json_valid(CAST(track AS TEXT))
				THEN json_set(CAST(track AS TEXT), '$.albumId', ?3, '$.coverId',
					CASE WHEN json_extract(CAST(track AS TEXT), '$.coverId') = ?2 THEN ?3 ELSE json_extract(CAST(track AS TEXT), '$.coverId') END)
				ELSE track END
				WHERE library = ?1 AND album_id = ?2`, lib, old, to)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			rewritten += n
		}
	}
	if err := tx.Commit(); err != nil || rewritten == 0 {
		return err
	}
	return s.reload(ctx)
}

// maxPlayedAlbums bounds what PlayedAlbums returns.
const maxPlayedAlbums = 20000

// PlayedAlbum is an album with a counted play on this device.
type PlayedAlbum struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Artist  string `json:"artist"`
}

// PlayedAlbums lists every album played on this device once, with the name
// and artist it was played under.
func (s *Store) PlayedAlbums(ctx context.Context) ([]PlayedAlbum, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT library, album_id, track FROM tracks t WHERE album_id != '' AND json_valid(CAST(track AS TEXT))
		AND EXISTS (SELECT 1 FROM listens l WHERE l.track = t.id AND l.counted = 1) GROUP BY library, album_id LIMIT ?`, maxPlayedAlbums)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayedAlbum{}
	for rows.Next() {
		var lib, id string
		var data []byte
		if err := rows.Scan(&lib, &id, &data); err != nil {
			return nil, err
		}
		var t source.Track
		if json.Unmarshal(data, &t) != nil {
			continue
		}
		out = append(out, PlayedAlbum{Library: lib, ID: id, Name: t.Album, Artist: cmp.Or(t.AlbumArtist, t.Artist)})
	}
	return out, rows.Err()
}

// playedAlbums lists the album ids of the recorded tracks, per library.
func (s *Store) playedAlbums(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT library, album_id FROM tracks WHERE album_id != ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var lib, id string
		if err := rows.Scan(&lib, &id); err != nil {
			return nil, err
		}
		out[lib] = append(out[lib], id)
	}
	return out, rows.Err()
}

// Prune drops listens older than months, and the tracks and sources only they
// had; 0 keeps everything.
func (s *Store) Prune(ctx context.Context, months int) error {
	if months <= 0 {
		return nil
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	s.cleared++
	cut := firstID(s.now().AddDate(0, -months, 0).Unix())
	res, err := s.db.ExecContext(ctx, "DELETE FROM listens WHERE id < ?", cut)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	for _, q := range []string{
		"DELETE FROM autoplay WHERE listen NOT IN (SELECT id FROM listens)",
		"DELETE FROM tracks WHERE id NOT IN (SELECT track FROM listens) AND id NOT IN (SELECT seed FROM autoplay WHERE seed IS NOT NULL)",
		"DELETE FROM sources WHERE id NOT IN (SELECT source FROM listens WHERE source IS NOT NULL)",
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := s.db.Compact(ctx); err != nil {
		log.Warnf("shrink history: %v", err)
	}
	return s.reload(ctx)
}

// Clear deletes everything recorded here; the servers' own counts stay.
func (s *Store) Clear(ctx context.Context) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.cleared++
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"listens", "autoplay", "tracks", "sources", "reactions", "releases", "release_checks", "release_libraries", "suggestions", "recommended", "similar_lists"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.running.id, s.clearedAt = 0, time.Now()
	if err := s.db.Compact(ctx); err != nil {
		log.Warnf("shrink history: %v", err)
	}
	return s.reload(ctx)
}

const (
	// CROSS JOIN keeps listens outer, so the newest come from the table's own
	// order without sorting.
	listQuery = `SELECT t.track, l.id / 1000 FROM listens l CROSS JOIN tracks t ON t.id = l.track
		WHERE l.id < ? AND l.counted = 1 AND l.flags & 16 = 0 ORDER BY l.id DESC LIMIT ?`
	statsTracksQuery = "SELECT id, library, track FROM tracks WHERE id IN (SELECT track FROM listens WHERE id >= ?)"
	statsQuery       = "SELECT id / 1000, track, counted, heard, began, ended, flags FROM listens WHERE id >= ? ORDER BY id"
)

// List returns plays newest first, before a unix time (0: now).
func (s *Store) List(ctx context.Context, limit int, before int64) ([]Play, error) {
	if before <= 0 {
		before = maxStart + 1
	}
	rows, err := s.db.QueryContext(ctx, listQuery, min(before, maxStart+1)*perSecond, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Play{}
	for rows.Next() {
		var data []byte
		var p Play
		if err := rows.Scan(&data, &p.PlayedAt); err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &p.Track) != nil {
			continue
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// played is one track's merged count. Its snapshot stays in the database
// until it is one of the rows returned.
type played struct {
	library, id string
	n           int
	last        int64
	// row is the track's row when this device has plays of it; 0 takes the
	// server's snapshot. damaged says the newest play's snapshot can't be read.
	row     int64
	damaged bool
	// What grouping by album or artist reads, filled for that kind only.
	album   string
	artists []source.ArtistRef
}

// ranked is one item of a top list: a track, or an album or artist made of
// several; its newest track (from) names it.
type ranked struct {
	from played
	ref  source.ArtistRef
	// lib and seen are the library and last play of the track ref came from.
	lib  string
	seen int64
	n    int
	last int64
}

// Top lists tracks, albums or artists (kind) of all time by play count, or
// by last play when recent is set: this device's plays merged with the
// servers' own counts as last read (see merge). It never waits for a server.
// With errNoServers the list is there, without the servers' counts.
func (s *Store) Top(ctx context.Context, kind string, limit int, recent bool) ([]Count, error) {
	local, err := s.localPlays(ctx, kind)
	if err != nil {
		return nil, err
	}
	all, serversErr := s.merge(ctx, kind, local)
	if serversErr != nil && !errors.Is(serversErr, errNoServers) {
		return nil, serversErr
	}
	var items []ranked
	switch kind {
	case source.ItemAlbum:
		items = group(all, func(p played) ([]source.ArtistRef, []string) {
			if p.album == "" {
				return nil, nil
			}
			ref := source.ArtistRef{ID: p.album}
			return []source.ArtistRef{ref}, []string{refKey(p.library, ref)}
		})
	case source.ItemArtist:
		items = group(all, func(p played) ([]source.ArtistRef, []string) { return perArtist(p.library, p.artists) })
	default:
		items = make([]ranked, len(all))
		for i, p := range all {
			items[i] = ranked{from: p, n: p.n, last: p.last}
		}
	}
	slices.SortStableFunc(items, func(a, b ranked) int {
		if !recent && a.n != b.n {
			return cmp.Compare(b.n, a.n)
		}
		return cmp.Compare(b.last, a.last)
	})
	out := []Count{}
	for _, it := range items {
		if len(out) >= limit {
			break
		}
		t, ok, err := s.snapshot(ctx, it.from)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		c := Count{Count: it.n, LastPlayed: it.last}
		switch kind {
		case source.ItemAlbum:
			c.Album = &source.Album{Library: t.Library, ID: it.ref.ID, Name: t.Album, Artist: t.AlbumArtist,
				Year: t.Year, Genre: t.Genre, CoverID: t.AlbumCoverID(), PlayCount: it.n, LastPlayed: it.last}
		case source.ItemArtist:
			c.Artist = &Artist{Library: it.lib, ID: it.ref.ID, Name: it.ref.Name}
		default:
			t.PlayCount, t.LastPlayed = it.n, it.last
			c.Track = &t
		}
		out = append(out, c)
	}
	return out, serversErr
}

// snapshot is the track a row was last seen as; false when it can't be read.
func (s *Store) snapshot(ctx context.Context, p played) (source.Track, bool, error) {
	var t source.Track
	var data []byte
	query, args := "SELECT track FROM server_counts WHERE library = ? AND track_id = ?", []any{p.library, p.id}
	if p.row != 0 {
		if p.damaged {
			return t, false, nil
		}
		query, args = "SELECT track FROM tracks WHERE id = ?", []any{p.row}
	}
	// A QueryRow holds its connection until it is scanned, so only the one used is made.
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&data); errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	} else if err != nil {
		return t, false, err
	}
	return t, json.Unmarshal(data, &t) == nil, nil
}

// artistRefs are a track's artists: its credits, else its single artist.
func artistRefs(t source.Track) []source.ArtistRef {
	if len(t.Artists) > 0 {
		return t.Artists
	}
	return source.SingleArtist(t.Artist, t.ArtistID)
}

// refKey identifies an artist within its library: by ID, else by name.
func refKey(lib string, a source.ArtistRef) string {
	if a.ID == "" {
		return key(lib, "name:"+strings.ToLower(a.Name))
	}
	return key(lib, "id:"+a.ID)
}

// group adds up tracks per key (an album, an artist); keys gives a track's
// items and their keys. The newest track of a key makes its item, and the
// newest credit with an ID names what it opens.
func group(all []played, keys func(played) ([]source.ArtistRef, []string)) []ranked {
	at := map[string]int{}
	var out []ranked
	for _, p := range all {
		refs, kk := keys(p)
		for n, ref := range refs {
			i, ok := at[kk[n]]
			if !ok {
				i = len(out)
				at[kk[n]] = i
				out = append(out, ranked{})
			}
			a := &out[i]
			a.n += p.n
			if p.last >= a.last {
				a.last, a.from = p.last, p
			}
			if had := a.ref.ID != ""; !ok || (ref.ID != "") && !had || (ref.ID != "") == had && p.last > a.seen {
				a.ref, a.lib, a.seen = ref, p.library, p.last
			}
		}
	}
	return out
}

// jsonOf is a field of a stored snapshot, NULL when the snapshot is damaged.
func jsonOf(column, field string) string {
	return fmt.Sprintf("CASE WHEN json_valid(CAST(%[1]s AS TEXT)) THEN json_extract(CAST(%[1]s AS TEXT), '$.%[2]s') END", column, field)
}

// artistColumns reads what artistRefs looks at.
func artistColumns(column string) string {
	return jsonOf(column, "artists") + ", " + jsonOf(column, "artist") + ", " + jsonOf(column, "artistId")
}

type artistScan struct{ artists, artist, artistID sql.NullString }

func (a *artistScan) targets() []any { return []any{&a.artists, &a.artist, &a.artistID} }

func (a *artistScan) refs() []source.ArtistRef {
	t := source.Track{Artist: a.artist.String, ArtistID: a.artistID.String}
	if a.artists.Valid {
		_ = json.Unmarshal([]byte(a.artists.String), &t.Artists)
	}
	return artistRefs(t)
}

// localQuery reads this device's plays per track from the index alone, plus
// what kind groups by.
func localQuery(kind string) string {
	extra := ""
	switch kind {
	case source.ItemAlbum:
		extra = ", t.album_id"
	case source.ItemArtist:
		extra = ", " + artistColumns("t.track")
	}
	return `
		SELECT t.id, t.library, t.track_id, g.n, g.last / 1000, l.flags & 16 != 0` + extra + `
		FROM (SELECT track, COUNT(*) AS n, MAX(id) AS last FROM listens WHERE counted = 1 GROUP BY track) g
		JOIN tracks t ON t.id = g.track JOIN listens l ON l.id = g.last
		ORDER BY g.last DESC`
}

// localPlays is this device's plays per track.
func (s *Store) localPlays(ctx context.Context, kind string) ([]played, error) {
	rows, err := s.db.QueryContext(ctx, localQuery(kind))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []played
	for rows.Next() {
		var p played
		var a artistScan
		dest := []any{&p.row, &p.library, &p.id, &p.n, &p.last, &p.damaged}
		switch kind {
		case source.ItemAlbum:
			dest = append(dest, &p.album)
		case source.ItemArtist:
			dest = append(dest, a.targets()...)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if kind == source.ItemArtist && !p.damaged {
			p.artists = a.refs()
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Annotate sets PlayCount and LastPlayed on tracks and albums anywhere in
// a browse reply.
func (s *Store) Annotate(v any) {
	// Server may read the library's config, so it is asked before the lock
	// and once per library.
	servers := map[string]bool{}
	note := func(lib string) bool {
		server, ok := servers[lib]
		if !ok {
			server = s.server(lib)
			servers[lib] = server
		}
		return server
	}
	// A server's items keep its counts, and an album's tracks are its own.
	visit(v, func(t *source.Track) { note(t.Library) }, func(a *source.Album) bool { return !note(a.Library) })

	s.mu.Lock()
	defer s.mu.Unlock()
	visit(v, func(t *source.Track) {
		if !servers[t.Library] {
			st := s.tracks[key(t.Library, t.ID)]
			t.PlayCount, t.LastPlayed = st.n, st.last
		}
	}, func(a *source.Album) bool {
		if servers[a.Library] {
			return false
		}
		st := s.albums[key(a.Library, a.ID)]
		a.PlayCount, a.LastPlayed = st.n, st.last
		return true
	})
}

func (s *Store) server(lib string) bool { return s.Server != nil && s.Server(lib) }

// visit calls track and album for every one of them in a browse reply; album
// says whether to go on into its tracks.
func visit(v any, track func(*source.Track), album func(*source.Album) bool) {
	switch x := v.(type) {
	case *source.Track:
		track(x)
	case []source.Track:
		for i := range x {
			track(&x[i])
		}
	case *source.Album:
		if album(x) {
			visit(x.Tracks, track, album)
		}
	case []source.Album:
		for i := range x {
			visit(&x[i], track, album)
		}
	case *[]source.Track:
		visit(*x, track, album)
	case *[]source.Album:
		visit(*x, track, album)
	case *source.SearchResult:
		visit(x.Albums, track, album)
		visit(x.Tracks, track, album)
	case *source.TrackPage:
		visit(x.Tracks, track, album)
	case *source.Playlist:
		visit(x.Tracks, track, album)
	}
}

// Stats is this device's plays over the last days, today included. Listened is
// the seconds heard, also of listens that didn't count, and Skipped the listens
// left with Next or another pick before they counted.
type Stats struct {
	Listened    int64        `json:"listened"`
	Skipped     int          `json:"skipped"`
	Days        int          `json:"days"`
	Plays       int          `json:"plays"`
	Artists     int          `json:"artists"`
	PerDay      []DayCount   `json:"perDay"`
	TopArtists  []Count      `json:"topArtists"`
	Genres      []GenreCount `json:"genres"`
	OtherGenres int          `json:"otherGenres"`
}

// DayCount is the plays of one local day, Date as 2006-01-02.
type DayCount struct {
	Date  string `json:"date"`
	Plays int    `json:"plays"`
}

// GenreCount is how often a genre was played.
type GenreCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

const (
	statsTopArtists = 5
	statsTopGenres  = 3
	dayLayout       = "2006-01-02"
)

// Stats counts the plays since local midnight days-1 days ago.
func (s *Store) Stats(ctx context.Context, days int) (Stats, error) {
	days = max(days, 1)
	loc := s.loc
	if loc == nil {
		loc = time.Local
	}
	y, m, d := s.now().In(loc).Date()
	st := Stats{Days: days, PerDay: make([]DayCount, days), TopArtists: []Count{}, Genres: []GenreCount{}}
	index := make(map[string]int, days)
	for i := range st.PerDay {
		date := time.Date(y, m, d-(days-1)+i, 0, 0, 0, 0, loc).Format(dayLayout)
		st.PerDay[i].Date = date
		index[date] = i
	}
	start := time.Date(y, m, d-(days-1), 0, 0, 0, 0, loc)

	from := firstID(start.Unix())
	tracks, err := s.statTracks(ctx, from)
	if err != nil {
		return st, err
	}
	rows, err := s.db.QueryContext(ctx, statsQuery, from)
	if err != nil {
		return st, err
	}
	defer rows.Close()

	type artistAcc struct {
		ref  source.ArtistRef
		lib  string
		n    int
		last int64
	}
	type genreAcc struct {
		name string
		n    int
	}
	artists := map[string]*artistAcc{}
	genres := map[string]*genreAcc{}
	withGenre := 0
	skips := []int{slices.Index(endCodes, player.EndNext), slices.Index(endCodes, player.EndPick)}
	for rows.Next() {
		var at, row int64
		var counted bool
		var heard, began, ended sql.NullInt64
		var flags int
		if err := rows.Scan(&at, &row, &counted, &heard, &began, &ended, &flags); err != nil {
			return st, err
		}
		i, ok := index[time.Unix(at, 0).In(loc).Format(dayLayout)]
		if !ok {
			continue
		}
		t := tracks[row]
		switch {
		case heard.Valid:
			st.Listened += heard.Int64
		case counted && !began.Valid && t != nil:
			// A play from before listening time was kept.
			st.Listened += seconds(t.duration)
		}
		if !counted {
			// an unknown end is 0, which is no skip
			if slices.Contains(skips, int(ended.Int64)) {
				st.Skipped++
			}
			continue
		}
		if flags&flagDamaged != 0 || t == nil {
			continue
		}
		st.PerDay[i].Plays++
		st.Plays++
		for n, a := range t.artists {
			k := t.keys[n]
			acc := artists[k]
			if acc == nil {
				acc = &artistAcc{}
				artists[k] = acc
			}
			acc.n++
			acc.last = at
			// One credit by name alone would leave nothing to open.
			if a.ID != "" || acc.ref.ID == "" {
				acc.ref, acc.lib = a, t.library
			}
		}
		for _, g := range t.genres {
			k := source.Fold(g)
			acc := genres[k]
			if acc == nil {
				acc = &genreAcc{}
				genres[k] = acc
			}
			acc.n++
			acc.name = g
			withGenre++
		}
	}
	if err := rows.Err(); err != nil {
		return st, err
	}

	st.Artists = len(artists)
	top := make([]*artistAcc, 0, len(artists))
	for _, a := range artists {
		top = append(top, a)
	}
	slices.SortFunc(top, func(a, b *artistAcc) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(b.last, a.last), cmp.Compare(a.ref.Name, b.ref.Name), cmp.Compare(a.lib, b.lib), cmp.Compare(a.ref.ID, b.ref.ID))
	})
	for _, a := range top[:min(len(top), statsTopArtists)] {
		st.TopArtists = append(st.TopArtists, Count{Artist: &Artist{Library: a.lib, ID: a.ref.ID, Name: a.ref.Name}, Count: a.n, LastPlayed: a.last})
	}

	all := make([]*genreAcc, 0, len(genres))
	for _, g := range genres {
		all = append(all, g)
	}
	slices.SortFunc(all, func(a, b *genreAcc) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.name, b.name))
	})
	shown := 0
	for _, g := range all[:min(len(all), statsTopGenres)] {
		st.Genres = append(st.Genres, GenreCount{Name: g.name, Count: g.n})
		shown += g.n
	}
	st.OtherGenres = withGenre - shown
	return st, nil
}

// statKey is one artist in every library: by name, or by ID without one.
func statKey(lib string, a source.ArtistRef) string {
	if name := source.NameKey(a.Name); name != "" {
		return name
	}
	return refKey(lib, a)
}

// perArtist are a track's credits with their keys, one per artist: a second
// spelling of the same one would count its plays twice. The credit with an ID
// stays, so there is something to open.
func perArtist(lib string, refs []source.ArtistRef) ([]source.ArtistRef, []string) {
	var out []source.ArtistRef
	var keys []string
	for _, a := range refs {
		k := statKey(lib, a)
		if i := slices.Index(keys, k); i < 0 {
			out, keys = append(out, a), append(keys, k)
		} else if out[i].ID == "" {
			out[i] = a
		}
	}
	return out, keys
}

// statTrack is what Stats reads of a track, decoded once however often played.
type statTrack struct {
	library      string
	artists      []source.ArtistRef
	keys, genres []string
	duration     float64
}

// statTracks are the readable tracks listened to from the listen id from on.
func (s *Store) statTracks(ctx context.Context, from int64) (map[int64]*statTrack, error) {
	rows, err := s.db.QueryContext(ctx, statsTracksQuery, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*statTrack{}
	for rows.Next() {
		var row int64
		var lib string
		var data []byte
		var t source.Track
		if err := rows.Scan(&row, &lib, &data); err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &t) != nil {
			continue
		}
		st := &statTrack{library: lib, genres: source.Genres(t.Genre), duration: t.Duration}
		st.artists, st.keys = perArtist(lib, artistRefs(t))
		out[row] = st
	}
	return out, rows.Err()
}
