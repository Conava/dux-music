// Package metrolist imports a backup of Metrolist, a YouTube Music app for
// Android and the desktop: its playlists, likes, followed artists and
// listening history. The file comes from outside and is read as hostile.
package metrolist

import (
	"archive/zip"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Caps on what a backup may hold; variables so tests can lower them.
var (
	maxEntries        = 100
	maxArchive  int64 = 1 << 30
	maxDatabase int64 = 512 << 20
	maxSettings int64 = 16 << 20
	// maxRows bounds every table read.
	maxRows = 1_000_000
)

const (
	// A larger entry that shrank more than this is a bomb.
	maxRatio  = 200
	ratioFrom = 1 << 20

	databaseEntry = "song.db"
	logEntry      = "song.db-wal"
	settingsEntry = "settings.json"
	// likesKey is the one setting read; the file also holds the account's
	// cookie, which nothing here keeps.
	likesKey = "likedSongsJson"

	maxText     = 1024
	maxID       = 128
	maxSeconds  = 48 * 60 * 60
	readTimeout = 2 * time.Minute
)

var errNotBackup = source.CodeError{Code: "notABackup", Message: "this isn't a Metrolist backup"}

func unreadable(why string) error {
	return source.CodeError{Code: "backupUnreadable", Message: "the backup can't be read: " + why}
}

// Song is what the backup says about a song.
type Song struct {
	ID, Title      string
	Artists        []source.ArtistRef
	AlbumID, Album string
	Duration       float64
	// Picture is the cover's address.
	Picture string
	// LikedAt is in unix seconds, 0 when the backup doesn't say.
	LikedAt int64
}

// Playlist is one playlist with its song ids in order.
type Playlist struct {
	ID, Name string
	// BrowseID is the account's playlist it stands for, "" for a local one,
	// and RemoteCount how many songs the account had.
	BrowseID    string
	RemoteCount int
	Songs       []string
}

// Marked is a followed artist or a saved album, with when, 0 if unknown.
type Marked struct {
	ID            string
	At            int64
	Name, Picture string
	// Year is an album's, 0 if unknown.
	Year int
}

// Play is one listen on the device.
type Play struct {
	Song      string
	StartedAt int64
	// Offset is minutes east of UTC, nil when unknown.
	Offset *int
	Heard  float64
}

// Backup is what a backup holds that the app takes.
type Backup struct {
	Songs     map[string]Song
	Playlists []Playlist
	// Likes are song ids, newest first.
	Likes   []string
	Albums  []Marked
	Artists []Marked
	Plays   []Play
}

// Read reads a backup. The database is copied into a private folder under
// tmp, removed before Read returns. loc is the zone of the phone's clock, for
// times the backup stored without one.
func Read(ctx context.Context, path, tmp string, loc *time.Location) (*Backup, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	f, err := playlists.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxArchive {
		return nil, unreadable("the file is too large")
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, unreadable("the archive is damaged")
	}
	if len(zr.File) > maxEntries {
		return nil, unreadable("the archive holds too many files")
	}
	// Only these names are read, so no name ever becomes a path.
	found := map[string]*zip.File{}
	for _, e := range zr.File {
		switch e.Name {
		case databaseEntry, logEntry, settingsEntry:
			if found[e.Name] != nil {
				return nil, unreadable("a file is in it twice")
			}
			found[e.Name] = e
		}
	}
	if found[databaseEntry] == nil {
		return nil, errNotBackup
	}
	dir, err := os.MkdirTemp(tmp, "backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{databaseEntry, logEntry} {
		if e := found[name]; e != nil {
			if err := extract(e, filepath.Join(dir, name), maxDatabase); err != nil {
				return nil, err
			}
		}
	}
	liked, err := likedSetting(found[settingsEntry])
	if err != nil {
		return nil, err
	}
	b, err := readDatabase(ctx, filepath.Join(dir, databaseEntry), loc)
	if err != nil {
		return nil, err
	}
	if liked != nil {
		b.useLikes(*liked)
	}
	return b, nil
}

// open is an entry's content, after the checks its header allows.
func open(e *zip.File, limit int64) (io.ReadCloser, error) {
	size := e.UncompressedSize64
	if size > uint64(limit) {
		return nil, unreadable(e.Name + " is too large")
	}
	if size > ratioFrom && size/maxRatio > e.CompressedSize64 {
		return nil, unreadable(e.Name + " is compressed too far")
	}
	rc, err := e.Open()
	if err != nil {
		return nil, unreadable("the archive is damaged")
	}
	return rc, nil
}

func extract(e *zip.File, to string, limit int64) error {
	rc, err := open(e, limit)
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	// The zip reader fails on content longer than the header says.
	if _, err := io.Copy(out, rc); err != nil {
		return unreadable("the archive is damaged")
	}
	return out.Close()
}

// likedSetting is the liked songs' JSON from settings.json, nil when the
// backup has none. It is read in memory and nothing else of the file kept.
func likedSetting(e *zip.File) (*string, error) {
	if e == nil {
		return nil, nil
	}
	rc, err := open(e, maxSettings)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	// The decoder's own errors could quote the file.
	bad := unreadable("its settings are damaged")
	dec := json.NewDecoder(rc)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, bad
	}
	var liked *string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, bad
		}
		if key != "entries" {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return nil, bad
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('[') {
			return nil, bad
		}
		for dec.More() {
			var one struct{ Key, Value string }
			if dec.Decode(&one) != nil {
				return nil, bad
			}
			if one.Key == likesKey {
				liked = &one.Value
			}
		}
		if _, err := dec.Token(); err != nil {
			return nil, bad
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, bad
	}
	return liked, nil
}

// useLikes replaces the database's likes, which may be stale, by the
// setting's, newest first. An unreadable setting leaves them, as Metrolist
// itself reads one as no likes.
func (b *Backup) useLikes(data string) {
	var songs []struct {
		ID, Title, Thumbnail string
		Artists              []struct{ ID, Name string }
		Album                *struct{ ID, Name string }
		Duration             float64
	}
	if err := json.Unmarshal([]byte(data), &songs); err != nil || songs == nil || len(songs) > maxRows {
		return
	}
	b.Likes = nil
	for _, s := range songs {
		id := cleanID(s.ID)
		if id == "" {
			continue
		}
		b.Likes = append(b.Likes, id)
		if _, ok := b.Songs[id]; ok {
			continue
		}
		song := Song{ID: id, Title: source.Clean(s.Title), Duration: seconds(s.Duration), Picture: source.Clean(s.Thumbnail)}
		for _, a := range s.Artists {
			if name := source.Clean(a.Name); name != "" {
				song.Artists = append(song.Artists, source.ArtistRef{ID: artistID(a.ID), Name: name})
			}
		}
		if s.Album != nil {
			song.AlbumID, song.Album = albumID(s.Album.ID), source.Clean(s.Album.Name)
		}
		b.Songs[id] = song
	}
}

type reader struct {
	db      *sql.DB
	columns map[string]map[string]bool
}

// The tables a backup must have, with the columns each needs; the others are
// read where they exist.
var required = map[string][]string{
	"song":              {"id", "title"},
	"artist":            {"id", "name"},
	"song_artist_map":   {"songId", "artistId"},
	"playlist":          {"id", "name"},
	"playlist_song_map": {"playlistId", "songId", "position"},
	"event":             {"songId", "timestamp", "playTime"},
}

func readDatabase(ctx context.Context, path string, loc *time.Location) (*Backup, error) {
	dsn := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro&_pragma=trusted_schema(OFF)&_pragma=cell_size_check(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, unreadable("its database doesn't open")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	r := &reader{db: db, columns: map[string]map[string]bool{}}
	for table, cols := range required {
		have, err := r.table(ctx, table)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			if !have[c] {
				return nil, errNotBackup
			}
		}
	}
	if _, err := r.table(ctx, "album"); err != nil && !errors.Is(err, errNotBackup) {
		return nil, err
	}
	b := &Backup{Songs: map[string]Song{}}
	// 14.2 stores real UTC and says each play's offset; earlier ones stored
	// the phone's wall clock as if it were UTC.
	utc := r.columns["event"]["utcOffsetMinutes"]
	at := func(v any) int64 {
		ms := integer(v)
		if ms < firstTime || ms > time.Now().Add(48*time.Hour).UnixMilli() && ms > lastTime {
			return 0
		}
		if !utc {
			ms = wall(ms, loc)
		}
		return ms / 1000
	}
	for _, step := range []func(context.Context) error{
		func(ctx context.Context) error { return r.songs(ctx, b, at) },
		func(ctx context.Context) error { return r.artists(ctx, b, at) },
		func(ctx context.Context) error { return r.albums(ctx, b, at) },
		func(ctx context.Context) error { return r.playlists(ctx, b) },
		func(ctx context.Context) error { return r.events(ctx, b, loc) },
	} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// table is the columns of a real table; a view or a virtual table could run
// anything, so it counts as missing.
func (r *reader) table(ctx context.Context, name string) (map[string]bool, error) {
	var kind, ddl string
	err := r.db.QueryRowContext(ctx, "SELECT type, coalesce(sql, '') FROM sqlite_master WHERE name = ?", name).Scan(&kind, &ddl)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotBackup
	}
	if err != nil {
		return nil, unreadable("its database is damaged")
	}
	if kind != "table" || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE VIRTUAL") {
		return nil, errNotBackup
	}
	rows, err := r.db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", name)
	if err != nil {
		return nil, unreadable("its database is damaged")
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, unreadable("its database is damaged")
		}
		cols[c] = true
	}
	r.columns[name] = cols
	return cols, rows.Err()
}

// each reads the wanted columns of a table, NULL for those it lacks, with
// text cut short and blobs left out. A missing table has no rows.
func (r *reader) each(ctx context.Context, table string, wanted []string, tail string, row func(v []any)) error {
	have := r.columns[table]
	if have == nil {
		return nil
	}
	exprs := make([]string, len(wanted))
	for i, c := range wanted {
		exprs[i] = "NULL"
		if have[c] {
			exprs[i] = fmt.Sprintf(`CASE typeof("%[1]s") WHEN 'text' THEN substr("%[1]s", 1, %[2]d) WHEN 'blob' THEN NULL ELSE "%[1]s" END`, c, maxText)
		}
	}
	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM "%s" %s LIMIT %d`, strings.Join(exprs, ", "), table, tail, maxRows+1))
	if err != nil {
		return readError(ctx)
	}
	defer rows.Close()
	v := make([]any, len(wanted))
	dest := make([]any, len(wanted))
	for i := range v {
		dest[i] = &v[i]
	}
	for n := 0; rows.Next(); n++ {
		if n >= maxRows {
			return unreadable("it holds too many rows")
		}
		if err := rows.Scan(dest...); err != nil {
			return readError(ctx)
		}
		row(v)
	}
	if rows.Err() != nil {
		return readError(ctx)
	}
	return nil
}

func readError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return unreadable("its database is damaged")
}

func (r *reader) songs(ctx context.Context, b *Backup, at func(any) int64) error {
	var liked []Song
	err := r.each(ctx, "song", []string{"id", "title", "duration", "thumbnailUrl", "albumId", "albumName", "liked", "likedDate", "isLocal"}, "", func(v []any) {
		id := cleanID(text(v[0]))
		if id == "" || truth(v[8]) {
			return
		}
		s := Song{ID: id, Title: text(v[1]), Duration: seconds(number(v[2])), Picture: text(v[3]),
			AlbumID: albumID(text(v[4])), Album: text(v[5]), LikedAt: at(v[7])}
		b.Songs[id] = s
		if truth(v[6]) {
			liked = append(liked, s)
		}
	})
	slices.SortStableFunc(liked, func(x, y Song) int { return cmp.Compare(y.LikedAt, x.LikedAt) })
	for _, s := range liked {
		b.Likes = append(b.Likes, s.ID)
	}
	return err
}

func (r *reader) artists(ctx context.Context, b *Backup, at func(any) int64) error {
	names := map[string]string{}
	err := r.each(ctx, "artist", []string{"id", "name", "bookmarkedAt", "isLocal", "thumbnailUrl"}, `ORDER BY "id"`, func(v []any) {
		id := text(v[0])
		names[id] = text(v[1])
		if uc := artistID(id); uc != "" && v[2] != nil && !truth(v[3]) {
			b.Artists = append(b.Artists, Marked{ID: uc, At: at(v[2]), Name: text(v[1]), Picture: text(v[4])})
		}
	})
	if err != nil {
		return err
	}
	slices.SortStableFunc(b.Artists, func(x, y Marked) int { return cmp.Compare(x.At, y.At) })
	order := `ORDER BY "songId"`
	if r.columns["song_artist_map"]["position"] {
		order += `, "position"`
	}
	return r.each(ctx, "song_artist_map", []string{"songId", "artistId"}, order, func(v []any) {
		song, ok := b.Songs[text(v[0])]
		id := text(v[1])
		if !ok || names[id] == "" || len(song.Artists) >= 32 {
			return
		}
		song.Artists = append(song.Artists, source.ArtistRef{ID: artistID(id), Name: names[id]})
		b.Songs[song.ID] = song
	})
}

func (r *reader) albums(ctx context.Context, b *Backup, at func(any) int64) error {
	err := r.each(ctx, "album", []string{"id", "bookmarkedAt", "title", "thumbnailUrl", "year"}, `ORDER BY "id"`, func(v []any) {
		if id := albumID(text(v[0])); id != "" && v[1] != nil {
			b.Albums = append(b.Albums, Marked{ID: id, At: at(v[1]), Name: text(v[2]), Picture: text(v[3]), Year: int(max(0, min(integer(v[4]), 9999)))})
		}
	})
	slices.SortStableFunc(b.Albums, func(x, y Marked) int { return cmp.Compare(x.At, y.At) })
	return err
}

func (r *reader) playlists(ctx context.Context, b *Backup) error {
	index := map[string]int{}
	columns := []string{"id", "name", "browseId", "remoteSongCount", "bookmarkedAt", "isLocal"}
	err := r.each(ctx, "playlist", columns, "ORDER BY rowid", func(v []any) {
		id := cleanID(text(v[0]))
		browse := strings.TrimPrefix(cleanID(text(v[2])), "VL")
		local := truth(v[5])
		// An online playlist that was only opened is stored too, unsaved.
		if id == "" || browse != "" && v[4] == nil && !local {
			return
		}
		p := Playlist{ID: id, Name: text(v[1])}
		if !local {
			p.BrowseID, p.RemoteCount = browse, int(max(0, min(integer(v[3]), math.MaxInt32)))
		}
		index[id] = len(b.Playlists)
		b.Playlists = append(b.Playlists, p)
	})
	if err != nil {
		return err
	}
	return r.each(ctx, "playlist_song_map", []string{"playlistId", "songId"}, `ORDER BY "playlistId", "position", rowid`, func(v []any) {
		i, ok := index[text(v[0])]
		if song := cleanID(text(v[1])); ok && song != "" {
			b.Playlists[i].Songs = append(b.Playlists[i].Songs, song)
		}
	})
}

// events reads the plays made on the device; an account's history, which
// 14.2 also keeps, repeats them with less precision.
func (r *reader) events(ctx context.Context, b *Backup, loc *time.Location) error {
	tail := `ORDER BY "timestamp"`
	if r.columns["event"]["source"] {
		tail = `WHERE "source" = 'LOCAL' ` + tail
	}
	latest := max(lastTime, time.Now().Add(48*time.Hour).UnixMilli())
	return r.each(ctx, "event", []string{"songId", "timestamp", "playTime", "utcOffsetMinutes"}, tail, func(v []any) {
		ms := integer(v[1])
		if ms < firstTime || ms > latest {
			return
		}
		heard := min(max(integer(v[2]), 0), maxSeconds*1000)
		p := Play{Song: text(v[0]), Heard: float64(heard) / 1000}
		if m := integer(v[3]); v[3] != nil && m >= -18*60 && m <= 18*60 {
			offset := int(m)
			p.Offset = &offset
		} else {
			ms = wall(ms, loc)
		}
		p.StartedAt = (ms - heard) / 1000
		b.Plays = append(b.Plays, p)
	})
}

// wall is the moment a clock in loc showed what ms says in UTC.
func wall(ms int64, loc *time.Location) int64 {
	t := time.UnixMilli(ms).UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc).UnixMilli()
}

// Times outside these are no times of a listen: before 2000, or past what a
// backup of this century can hold.
const (
	firstTime = 946_684_800_000
	lastTime  = 4_102_444_800_000
)

func text(v any) string {
	s, _ := v.(string)
	return source.Clean(s)
}

func number(v any) float64 {
	switch v := v.(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	case string:
		n, _ := strconv.ParseFloat(v, 64)
		return n
	}
	return 0
}

func integer(v any) int64 {
	if i, ok := v.(int64); ok {
		return i
	}
	n := number(v)
	if math.IsNaN(n) || n < math.MinInt64/2 || n > math.MaxInt64/2 {
		return 0
	}
	return int64(n)
}

// truth reads a boolean, which some files hold as the text "true".
func truth(v any) bool {
	if s, ok := v.(string); ok {
		return strings.EqualFold(s, "true") || s == "1"
	}
	return v == int64(1)
}

func seconds(n float64) float64 {
	if n > 0 && n <= maxSeconds {
		return n
	}
	return 0
}

func cleanID(s string) string {
	if len(s) > maxID || source.Clean(s) != s {
		return ""
	}
	return s
}

// artistID is an artist's browse id as the app uses it, "" for an id
// Metrolist made up.
func artistID(id string) string {
	id = strings.TrimPrefix(cleanID(id), "MPLA")
	if !strings.HasPrefix(id, "UC") {
		return ""
	}
	return id
}

func albumID(id string) string {
	if id = cleanID(id); strings.HasPrefix(id, "MPREb") {
		return id
	}
	return ""
}
