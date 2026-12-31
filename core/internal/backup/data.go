package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Dirs are the app's config, data and state folders.
type Dirs struct{ Config, Data, State string }

// plain are the parts' files that are copied whole, as name in the archive to
// path on disk.
func (d Dirs) plain() map[string]string {
	return map[string]string{
		"settings/settings.json":        filepath.Join(d.Config, "settings.json"),
		"settings/ui-settings.json":     filepath.Join(d.Config, "ui-settings.json"),
		"settings/devices.json":         filepath.Join(d.Config, "devices.json"),
		"settings/lyrics.json":          filepath.Join(d.Config, "lyrics.json"),
		"rules/cache.json":              filepath.Join(d.Config, "cache.json"),
		"rules/save-rules.json":         filepath.Join(d.Config, "save-rules.json"),
		"scrobbles/scrobble-queue.json": filepath.Join(d.State, "scrobble-queue.json"),
	}
}

var lyricsDirs = []string{"lyrics-chosen", "lyrics-offset"}

// scrobbleKeys are the parts of scrobble.json that aren't about an account.
var scrobbleKeys = []string{"noServerLibraries", "noAccountsLibraries", "listenbrainzHearts"}

// readJSON reads a file; a missing one is nil.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// present is exists for a database that a backup reads: a link into a drive
// that is away must not count as having no data.
func present(path string) (bool, error) {
	_, err := os.Stat(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return err == nil, err
	}
	if _, err := os.Lstat(path); err == nil {
		return false, fmt.Errorf("%s is a link that leads nowhere", filepath.Base(path))
	}
	return false, nil
}

// snapshot copies a database that may be in use.
func snapshot(ctx context.Context, src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return fmt.Errorf("copy %s: %w", filepath.Base(src), err)
	}
	return os.Chmod(dst, 0o600)
}

// sealDB folds a database's write-ahead log into the file, so the file alone
// can be moved.
func sealDB(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "PRAGMA journal_mode = DELETE")
	return err
}

// openers bring each database to this version's schema, the normal way.
var openers = map[string]func(context.Context, string) error{
	"history/history.db": func(ctx context.Context, path string) error {
		h, err := history.Open(ctx, path)
		if err != nil {
			return err
		}
		return h.Close()
	},
	"playlists/playlists.db": func(ctx context.Context, path string) error {
		s, err := playlists.Open(ctx, path)
		if err != nil {
			return err
		}
		return s.Close()
	},
}

// schema is a database's version and everything it defines.
func schema(ctx context.Context, path string) (version int, objects string, err error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=trusted_schema(OFF)")
	if err != nil {
		return 0, "", err
	}
	defer db.Close()
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, "", err
	}
	var all sql.NullString
	err = db.QueryRowContext(ctx, `SELECT group_concat(type || ' ' || name || ' ' || coalesce(sql, ''), char(10))
		FROM (SELECT * FROM sqlite_schema WHERE NOT (type = 'table' AND name IN ('sqlite_stat1', 'sqlite_stat4')) ORDER BY type, name)`).Scan(&all)
	return version, all.String, err
}

// checkDB migrates an unpacked database and refuses one that isn't ours: any
// table, index, trigger or view this version wouldn't have made.
func checkDB(ctx context.Context, name, path, scratch string) error {
	notOurs := damaged(name + " isn't a Dux Music database")
	fresh := filepath.Join(scratch, "fresh-"+filepath.Base(name))
	if err := openers[name](ctx, fresh); err != nil {
		return err
	}
	want, wantObjects, err := schema(ctx, fresh)
	if err != nil {
		return err
	}
	// A full disk or a locked file says nothing about whose database it is.
	refused := func(err error) error {
		if unavailable(err) {
			return fmt.Errorf("check %s: %w", name, err)
		}
		return notOurs
	}
	version, objects, err := schema(ctx, path)
	switch {
	case err != nil:
		return refused(err)
	case version > want:
		return errNewer
	// Triggers and views would run while migrating.
	case version < 1 || strings.Contains("\n"+objects, "\ntrigger ") || strings.Contains("\n"+objects, "\nview "):
		return notOurs
	}
	if err := openers[name](ctx, path); err != nil {
		return refused(err)
	}
	if _, objects, err = schema(ctx, path); err != nil {
		return refused(err)
	}
	if objects != wantObjects {
		return notOurs
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var ok string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&ok); err != nil {
		return refused(err)
	}
	if ok != "ok" {
		return damaged(name)
	}
	switch wrong, err := wrongRows(ctx, db, name == "playlists/playlists.db"); {
	case err != nil:
		return refused(err)
	case wrong != "":
		return damaged(name + " holds a value the app can't read in " + wrong)
	}
	return nil
}

// sqliteCode is the primary result code of a database error, 0 for another.
func sqliteCode(err error) int {
	var e *sqlite.Error
	if errors.As(err, &e) {
		return e.Code() & 0xff
	}
	return 0
}

// Corrupt says a database file itself is damaged, so no copy of it can be had.
func Corrupt(err error) bool {
	c := sqliteCode(err)
	return c == sqlite3.SQLITE_CORRUPT || c == sqlite3.SQLITE_NOTADB
}

func unavailable(err error) bool {
	switch sqliteCode(err) {
	case sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_NOMEM, sqlite3.SQLITE_CANTOPEN,
		sqlite3.SQLITE_PERM, sqlite3.SQLITE_READONLY, sqlite3.SQLITE_BUSY, sqlite3.SQLITE_INTERRUPT:
		return true
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// wrongRows names the first column holding what the app can't read back: text
// where it scans a number, or with jsonTracks a track that isn't JSON. The
// history keeps old tracks it can't decode and passes over them.
func wrongRows(ctx context.Context, db *sql.DB, jsonTracks bool) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.name, c.name, upper(c.type) FROM sqlite_schema m, pragma_table_info(m.name) c
		WHERE m.type = 'table'`)
	if err != nil {
		return "", err
	}
	type column struct{ table, name, kind string }
	var columns []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.table, &c.name, &c.kind); err != nil {
			rows.Close()
			return "", err
		}
		columns = append(columns, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return "", err
	}
	for _, c := range columns {
		col, bad := `"`+c.name+`"`, ""
		switch {
		case c.kind == "INTEGER" || c.kind == "REAL":
			bad = "typeof(" + col + ") IN ('text', 'blob')"
		case c.name == "track" && !jsonTracks:
			bad = "typeof(" + col + ") IN ('integer', 'real')"
		case c.name == "track":
			bad = col + " IS NOT NULL AND NOT json_valid(CAST(" + col + " AS TEXT))"
		default:
			continue
		}
		var found bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM "`+c.table+`" WHERE `+bad+")").Scan(&found); err != nil {
			return "", err
		}
		if found {
			return c.table + "." + c.name, nil
		}
	}
	return "", nil
}

func queryCount(ctx context.Context, path, query string) (int, error) {
	if !exists(path) {
		return 0, nil
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	err = db.QueryRowContext(ctx, query).Scan(&n)
	return n, err
}

var (
	libraryID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	secretKey = regexp.MustCompile(`(?i)password|passwd|token|secret|cookie|api_?key`)
)

// withoutLogin drops anything a library's config could sign in with.
func withoutLogin(config map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range config {
		if secretKey.MatchString(k) {
			continue
		}
		if s, ok := v.(string); ok {
			if u, err := url.Parse(s); err == nil && u.Host != "" && u.User != nil {
				u.User = nil
				v = u.String()
			}
		}
		out[k] = v
	}
	return out
}

// shape says whether a JSON file of the archive holds what a restore reads
// from it. Libraries are checked by readLibraries.
func shape(name string, data []byte) bool {
	switch name {
	case "libraries/libraries.json":
		return json.Valid(data)
	case "libraries/picks.json":
		var v []library.Pick
		return json.Unmarshal(data, &v) == nil
	case "favorites/marks.json":
		var v []library.Mark
		return json.Unmarshal(data, &v) == nil
	case "hidden/blocked.json":
		var v []blockedSong
		if json.Unmarshal(data, &v) != nil {
			return false
		}
		return !slices.ContainsFunc(v, func(s blockedSong) bool {
			return s.Library == "" || s.ID == "" || source.Clean(s.Library) != s.Library || source.Clean(s.ID) != s.ID
		})
	case "hidden/hidden.json":
		var v []hidden
		if json.Unmarshal(data, &v) != nil {
			return false
		}
		return !slices.ContainsFunc(v, func(h hidden) bool { _, ok := hiddenKey(h); return !ok })
	case "hidden/artists.json":
		var v []artistChoice
		if json.Unmarshal(data, &v) != nil {
			return false
		}
		return !slices.ContainsFunc(v, func(c artistChoice) bool { return c.Key == "" })
	case "favorites/pending.json":
		var v pending
		return json.Unmarshal(data, &v) == nil && v.Version == 1
	}
	var v map[string]any
	return json.Unmarshal(data, &v) == nil && v != nil
}

// readLibraries reads an unpacked library list. Ids also name keyring entries,
// so one that could name another feature's entry is refused.
func readLibraries(path string) ([]source.Library, error) {
	var libs []source.Library
	if err := readJSON(path, &libs); err != nil {
		return nil, damaged("libraries")
	}
	for i, l := range libs {
		if !libraryID.MatchString(l.ID) || strings.HasPrefix(l.ID, "scrobble") || l.Kind == "" || l.Config == nil {
			return nil, damaged("libraries")
		}
		libs[i].Name, libs[i].Config = source.Clean(l.Name), withoutLogin(l.Config)
	}
	return libs, nil
}

type pending struct {
	Version int                   `json:"version"`
	Items   []pendingmarks.Change `json:"items"`
}

// asAccounts takes the marks an earlier version backed up of a server that
// syncs favorites as its account's, those still queued for it aside: restored
// with the sync off, they must not count as made in the app and be sent when it
// goes on again.
func asAccounts(marks []library.Mark, libs []source.Library, queued []pendingmarks.Change) {
	synced := map[string]bool{}
	for _, l := range libs {
		on, set := l.Config[source.ConfigSyncFavorites].(bool)
		synced[l.ID] = signsIn(l) && (on || !set)
	}
	waiting := map[[3]string]bool{}
	for _, c := range queued {
		waiting[[3]string{c.Library, c.Kind, c.ID}] = true
	}
	for i, m := range marks {
		if !synced[m.Library] || waiting[[3]string{m.Library, m.Kind, m.ID}] {
			continue
		}
		// hearted_at orders the favorites and was the change time if unset.
		if m.Favorite && m.HeartedAt == 0 {
			marks[i].HeartedAt = m.ChangedAt
		}
		marks[i].ChangedAt = 0
	}
}

// blockedSong is a block in the archive, where the dislike is kept too.
type blockedSong struct {
	history.BlockedSong
	Disliked bool `json:"disliked,omitempty"`
}

func (s blockedSong) stored() history.BlockedSong {
	b := s.BlockedSong
	b.Title, b.Artist, b.Disliked = history.ClipBlockText(b.Title), history.ClipBlockText(b.Artist), s.Disliked
	return b
}

// hidden is one song an earlier version hid, as its window wrote it.
type hidden = map[string]any

func hiddenKey(h hidden) (string, bool) {
	library, _ := h["library"].(string)
	id, _ := h["id"].(string)
	return library + "\x00" + id, library != "" && id != ""
}

// uiStateFile is the part of the window's state a backup carries.
type uiStateFile struct {
	Items []hidden `json:"hiddenItems"`
}

func (s uiStateFile) hidden() []hidden {
	return slices.DeleteFunc(s.Items, func(h hidden) bool { _, ok := hiddenKey(h); return !ok })
}

func blockOf(h hidden) history.BlockedSong {
	text := func(k string) string { v, _ := h[k].(string); return v }
	return history.BlockedSong{Library: text("library"), ID: text("id"),
		Title: history.ClipBlockText(text("name")), Artist: history.ClipBlockText(text("artist"))}
}

// addBlocks appends the songs of more that have doesn't hold.
func addBlocks(have []history.BlockedSong, more ...history.BlockedSong) []history.BlockedSong {
	known := map[source.Ref]bool{}
	for _, b := range have {
		known[source.Ref{Library: b.Library, ID: b.ID}] = true
	}
	for _, b := range more {
		if ref := (source.Ref{Library: b.Library, ID: b.ID}); !known[ref] {
			known[ref] = true
			have = append(have, b)
		}
	}
	return have
}

// artistChoice is an artist the user hid or wants suggested less.
type artistChoice struct {
	Key      string `json:"key"`
	Library  string `json:"library"`
	ArtistID string `json:"artistId"`
	Artist   string `json:"artist"`
	LessAt   int64  `json:"lessAt,omitempty"`
	HiddenAt int64  `json:"hiddenAt,omitempty"`
}

// choicesOf leaves out the rows that only remember an undone choice.
func choicesOf(ctx context.Context, h *history.Store) ([]artistChoice, error) {
	all, err := h.ArtistChoices(ctx)
	var out []artistChoice
	for _, c := range all {
		if c.LessAt != 0 || c.HiddenAt != 0 {
			out = append(out, artistChoice{c.Key, c.Library, c.ArtistID, c.Artist, c.LessAt, c.HiddenAt})
		}
	}
	return out, err
}

// blocks is what history.db holds besides the history.
type blocks struct {
	artists []artistChoice
	songs   []history.BlockedSong
	// told are the dislikes this device set in accounts, to take back on an
	// unblock. They stay on it: no backup holds them.
	told []history.BlockedSong
}

// currentBlocks reads them through a copy, which may be migrated.
func currentBlocks(ctx context.Context, d Dirs, work string) (b blocks, err error) {
	path := d.historyDB()
	if !exists(path) {
		return b, nil
	}
	tmp := filepath.Join(work, "choices.db")
	os.Remove(tmp)
	if err := snapshot(ctx, path, tmp); err != nil {
		return b, err
	}
	h, err := history.Open(ctx, tmp)
	if err != nil {
		return b, err
	}
	defer h.Close()
	var errArtists, errSongs, errTold error
	b.artists, errArtists = choicesOf(ctx, h)
	b.songs, errSongs = h.BlockedSongs(ctx)
	b.told, errTold = h.AccountDislikes(ctx)
	return b, errors.Join(errArtists, errSongs, errTold)
}

func (d Dirs) libraryDB() string   { return filepath.Join(d.Data, "library.db") }
func (d Dirs) playlistsDB() string { return filepath.Join(d.Data, "playlists.db") }
func (d Dirs) historyDB() string   { return filepath.Join(d.Data, "history.db") }
func (d Dirs) pendingPath() string { return filepath.Join(d.State, pendingmarks.FileName) }
func (d Dirs) uiState() string     { return filepath.Join(d.State, "ui-state.json") }
func (d Dirs) scrobbles() string   { return filepath.Join(d.Config, "scrobble.json") }

// leftOut are the history tables a backup doesn't carry: what can be asked for
// or worked out again, what is blocked, which is a part of its own, and what
// this device told accounts.
var leftOut = []string{"recommended", "similar_lists", "recommend_requests", "artist_choices", "blocked_songs", "account_dislikes"}

// snapshotHistory copies the history without the left out tables. The same
// content gives the same bytes, which automatic backups rely on.
func snapshotHistory(ctx context.Context, src, work, dst string) error {
	tmp := filepath.Join(work, "history-copy.db")
	os.Remove(tmp)
	if err := snapshot(ctx, src, tmp); err != nil {
		return err
	}
	if err := autoVacuumOn(ctx, tmp); err != nil {
		return err
	}
	// The copy may be of an older version's database.
	if err := openers["history/history.db"](ctx, tmp); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+tmp+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	for _, table := range leftOut {
		if _, err := db.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	return snapshot(ctx, tmp, dst)
}

// autoVacuumOn turns auto_vacuum on in a copy that has it off. Opening it would
// otherwise rewrite it in the background, and whether that finished would change
// its bytes. Never for a database in use: setting the mode writes to it.
func autoVacuumOn(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	// The mode and the VACUUM that applies it have to share a connection.
	db.SetMaxOpenConns(1)
	var mode int
	if err := db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil || mode != 0 {
		return err
	}
	if _, err := db.ExecContext(ctx, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM")
	return err
}

// LibraryDamage is why library.db can't be read, nil when it can or the
// trouble is another one.
func LibraryDamage(ctx context.Context, d Dirs) error {
	dir, err := scratch(d)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, _, _, err := currentLibraries(ctx, d, dir); Corrupt(err) {
		return err
	}
	return nil
}

// currentLibraries reads the libraries and marks of library.db through a copy,
// which may be migrated.
func currentLibraries(ctx context.Context, d Dirs, scratch string) (libs []source.Library, marks []library.Mark, picks []library.Pick, err error) {
	path := d.libraryDB()
	if there, err := present(path); !there {
		return nil, nil, nil, err
	}
	tmp := filepath.Join(scratch, "library.db")
	os.Remove(tmp)
	if err := snapshot(ctx, path, tmp); err != nil {
		return nil, nil, nil, err
	}
	s, err := library.Open(ctx, tmp)
	if err != nil {
		return nil, nil, nil, err
	}
	defer s.Close()
	if libs, err = s.Libraries(ctx); err != nil {
		return nil, nil, nil, err
	}
	if marks, err = s.Marks(ctx); err != nil {
		return nil, nil, nil, err
	}
	picks, err = s.Picks(ctx)
	return libs, marks, picks, err
}

const playsQuery = "SELECT count(*) FROM listens WHERE counted = 1"
