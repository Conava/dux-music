// Package history keeps the plays that counted (half the track or 4
// minutes, the player's TopicPlayed) and answers play counts, the history
// list and the "most played" and "recently played" shelves.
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

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-go/log"
)

// The track column is the track as it was played, so the history shows
// even while its library is offline.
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
UPDATE server_refresh SET full_at = 0;`}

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
	// loc is the zone of the statistics' days; nil is time.Local.
	loc *time.Location
	// Server says whether a library is a server; its items keep the play
	// counts the server reports. Set before the first Annotate.
	Server func(lib string) bool
	// Sources are the working libraries; servers among them add their own
	// counts to Top. Set before the first Top.
	Sources func(ctx context.Context) ([]source.Source, error)
	// Moves maps a library's merged album ids to the albums they became
	// (library.Store.AlbumMoves); FollowMoves rewrites plays with them.
	Moves func(ctx context.Context, lib string) (map[string]string, error)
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
	// changed are the libraries whose stored server counts moved since announced.
	changed  map[string]bool
	announce atomic.Pointer[func(library string)]
	// startMu keeps a refresh from starting while Close waits for work.
	startMu sync.Mutex
	work    sync.WaitGroup
	// epochs counts each library's account changes; a read that began under
	// an older count is dropped. forgetMu orders a write against the change.
	forgetMu sync.RWMutex
	epochs   map[string]int
}

func key(lib, id string) string { return lib + "\x00" + id }

func Open(ctx context.Context, path string) (*Store, error) {
	db, err := library.OpenDB(ctx, path, migrations)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: time.Now, fetching: map[string]chan struct{}{}, changed: map[string]bool{}}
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
	tracks, err := s.counts(ctx, "track_id")
	if err != nil {
		return err
	}
	albums, err := s.counts(ctx, "album_id")
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.tracks, s.albums = tracks, albums
	s.mu.Unlock()
	return nil
}

func countsQuery(col string) string {
	return fmt.Sprintf("SELECT library, %[1]s, COUNT(*), MAX(played_at) FROM plays WHERE %[1]s != '' GROUP BY library, %[1]s", col)
}

func (s *Store) counts(ctx context.Context, col string) (map[string]stat, error) {
	rows, err := s.db.QueryContext(ctx, countsQuery(col))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]stat{}
	for rows.Next() {
		var lib, id string
		var st stat
		if err := rows.Scan(&lib, &id, &st.n, &st.last); err != nil {
			return nil, err
		}
		out[key(lib, id)] = st
	}
	return out, rows.Err()
}

func (s *Store) Add(ctx context.Context, t source.Track, at time.Time) error {
	t.PlayCount, t.LastPlayed = 0, 0
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	when := at.Unix()
	if _, err := s.db.ExecContext(ctx, "INSERT INTO plays VALUES (?, ?, ?, ?, ?)", t.Library, t.ID, t.AlbumID, when, data); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	bump := func(m map[string]stat, id string) {
		if id == "" {
			return
		}
		st := m[key(t.Library, id)]
		st.n++
		st.last = max(st.last, when)
		m[key(t.Library, id)] = st
	}
	bump(s.tracks, t.ID)
	bump(s.albums, t.AlbumID)
	return nil
}

// FollowMoves rewrites plays recorded under an album id that has since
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
			res, err := tx.ExecContext(ctx, `UPDATE plays SET album_id = ?3, track = json_set(track, '$.albumId', ?3,
				'$.coverId', CASE WHEN json_extract(track, '$.coverId') = ?2 THEN ?3 ELSE json_extract(track, '$.coverId') END)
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
	rows, err := s.db.QueryContext(ctx, "SELECT library, album_id, track FROM plays WHERE album_id != '' GROUP BY library, album_id LIMIT ?", maxPlayedAlbums)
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

// playedAlbums lists the album ids of the plays, per library.
func (s *Store) playedAlbums(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT library, album_id FROM plays WHERE album_id != ''")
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

// Prune drops plays older than months; 0 keeps everything.
func (s *Store) Prune(ctx context.Context, months int) error {
	if months <= 0 {
		return nil
	}
	cut := s.now().AddDate(0, -months, 0).Unix()
	res, err := s.db.ExecContext(ctx, "DELETE FROM plays WHERE played_at < ?", cut)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	if err := s.db.Compact(ctx); err != nil {
		log.Warnf("shrink history: %v", err)
	}
	return s.reload(ctx)
}

func (s *Store) Clear(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM plays"); err != nil {
		return err
	}
	if err := s.db.Compact(ctx); err != nil {
		log.Warnf("shrink history: %v", err)
	}
	return s.reload(ctx)
}

const (
	listQuery  = "SELECT track, played_at FROM plays WHERE played_at < ? ORDER BY played_at DESC, rowid DESC LIMIT ?"
	statsQuery = "SELECT track, played_at FROM plays WHERE played_at >= ? ORDER BY played_at, rowid"
)

// List returns plays newest first, before a unix time (0: now).
func (s *Store) List(ctx context.Context, limit int, before int64) ([]Play, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.QueryContext(ctx, listQuery, before, limit)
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
	// play is the row of the newest local play; 0 takes the server's snapshot.
	play int64
	// What grouping by album or artist reads, filled for that kind only.
	album   string
	artists []source.ArtistRef
}

// ranked is one item of a top list: a track, or an album or artist made of
// several; its newest track (from) names it.
type ranked struct {
	from played
	ref  source.ArtistRef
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
		items = group(all, func(p played) []source.ArtistRef {
			if p.album == "" {
				return nil
			}
			return []source.ArtistRef{{ID: p.album}}
		})
	case source.ItemArtist:
		items = group(all, func(p played) []source.ArtistRef { return p.artists })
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
				Year: t.Year, Genre: t.Genre, CoverID: t.CoverID, PlayCount: it.n, LastPlayed: it.last}
		case source.ItemArtist:
			c.Artist = &Artist{Library: t.Library, ID: it.ref.ID, Name: it.ref.Name}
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
	if p.play != 0 {
		query, args = "SELECT track FROM plays WHERE rowid = ?", []any{p.play}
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
// keys, an ID or else a Name. The newest track of a key makes its item.
func group(all []played, keys func(played) []source.ArtistRef) []ranked {
	at := map[string]int{}
	var out []ranked
	for _, p := range all {
		for _, k := range keys(p) {
			kk := refKey(p.library, k)
			i, ok := at[kk]
			if !ok {
				i = len(out)
				at[kk] = i
				out = append(out, ranked{ref: k})
			}
			a := &out[i]
			a.n += p.n
			if p.last >= a.last {
				a.last, a.from = p.last, p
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
// what kind groups by from the newest play's row.
func localQuery(kind string) string {
	extra, join := "", ""
	switch kind {
	case source.ItemAlbum:
		extra, join = ", p.album_id", "JOIN plays p ON p.rowid = g.play"
	case source.ItemArtist:
		extra, join = ", "+artistColumns("p.track"), "JOIN plays p ON p.rowid = g.play"
	}
	return `
		SELECT g.play, g.library, g.track_id, g.n, g.last` + extra + ` FROM (
			SELECT library, track_id, COUNT(*) AS n, MAX(played_at) AS last, (SELECT rowid FROM plays q
				WHERE q.library = o.library AND q.track_id = o.track_id ORDER BY q.played_at DESC, q.rowid DESC LIMIT 1) AS play
			FROM plays o GROUP BY library, track_id) g ` + join + `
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
		dest := []any{&p.play, &p.library, &p.id, &p.n, &p.last}
		switch kind {
		case source.ItemAlbum:
			dest = append(dest, &p.album)
		case source.ItemArtist:
			dest = append(dest, a.targets()...)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if kind == source.ItemArtist {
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

// Stats is this device's plays over the last days, today included.
type Stats struct {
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

	rows, err := s.db.QueryContext(ctx, statsQuery, start.Unix())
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
	for rows.Next() {
		var data []byte
		var at int64
		var t source.Track
		if err := rows.Scan(&data, &at); err != nil {
			return st, err
		}
		if json.Unmarshal(data, &t) != nil {
			continue
		}
		i, ok := index[time.Unix(at, 0).In(loc).Format(dayLayout)]
		if !ok {
			continue
		}
		st.PerDay[i].Plays++
		st.Plays++
		for _, a := range artistRefs(t) {
			k := refKey(t.Library, a)
			acc := artists[k]
			if acc == nil {
				acc = &artistAcc{}
				artists[k] = acc
			}
			acc.n++
			acc.ref, acc.lib, acc.last = a, t.Library, at
		}
		for _, g := range source.Genres(t.Genre) {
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
