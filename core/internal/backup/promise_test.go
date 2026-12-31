package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Nothing the user had is ever gone without a file that holds it: after every
// step, each value they made is in the live data or in a kept file. The one
// exception is by design: only the last three copies for Undo are kept.
func TestNothingTheUserHadIsEverGone(t *testing.T) {
	testenv.NotUnderRace(t, "a restore starts no goroutine")
	migrateEachNewDatabaseOnce(t)
	other := newDirs(t)
	newUser(other, "theirs").change(t)
	setLibrary(t, other, server("https://second.example"), "theirs")
	theirs := create(t, other)

	start := newDirs(t)
	mine := newUser(start, "mine")
	setLibrary(t, start, server("https://music.example"), "")
	mine.change(t)
	// Older copies are there, for going back several restores.
	restored := newDirs(t)
	again := newUser(restored, "again")
	setLibrary(t, restored, server("https://music.example"), "")
	again.change(t)
	restore(t, restored, theirs, everything(t, theirs, Replace))
	again.change(t)
	restore(t, restored, theirs, everything(t, theirs, Replace))

	steps := []promiseStep{
		{"restore everything", restoreStep(theirs, everything(t, theirs, Replace))},
		{"add everything", restoreStep(theirs, everything(t, theirs, Add))},
		{"restore playlists", restoreStep(theirs, map[string]string{"playlists": Replace})},
		{"add playlists", restoreStep(theirs, map[string]string{"playlists": Add})},
		{"restore libraries", restoreStep(theirs, map[string]string{"libraries": Replace})},
		{"restore favorites", restoreStep(theirs, map[string]string{"favorites": Replace})},
		{"restore history", restoreStep(theirs, map[string]string{"history": Replace})},
		{"restore hidden", restoreStep(theirs, map[string]string{"hidden": Replace})},
		{"add hidden", restoreStep(theirs, map[string]string{"hidden": Add})},
		{"undo", undoStep},
		{"change", func(t *testing.T, u *user) bool { u.change(t); return true }},
		{"damage history", damageStep(Dirs.historyDB, "server_counts")},
		{"damage library", damageStep(Dirs.libraryDB, "tracks")},
		{"damage playlists", damageStep(Dirs.playlistsDB, "item_artists")},
	}
	for name, from := range map[string]*user{"a new device": mine, "after two restores": again} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, first := range steps {
				t.Run(first.name, func(t *testing.T) {
					t.Parallel()
					walk(t, from, first, steps, 1, first.name)
				})
			}
		})
	}
}

// migrateEachNewDatabaseOnce copies the fresh database a check compares with,
// which takes longest to make.
func migrateEachNewDatabaseOnce(t *testing.T) {
	was := maps.Clone(openers)
	t.Cleanup(func() { openers = was })
	for name, open := range was {
		template := filepath.Join(t.TempDir(), "fresh.db")
		require.NoError(t, open(ctx, template))
		require.NoError(t, sealDB(ctx, template))
		data := []byte(read(t, template))
		openers[name] = func(ctx context.Context, path string) error {
			if strings.HasPrefix(filepath.Base(path), "fresh-") {
				return os.WriteFile(path, data, 0o600)
			}
			return open(ctx, path)
		}
	}
}

type promiseStep struct {
	name string
	// run reports whether it changed anything.
	run func(t *testing.T, u *user) bool
}

// walk runs a step on a copy of the data, checks, and goes on with every next
// step up to three. A step that did nothing, or was refused, leads nowhere new
// but must have lost nothing either.
func walk(t *testing.T, from *user, s promiseStep, steps []promiseStep, depth int, trail string) {
	u := from.clone(t)
	changed := s.run(t, u)
	u.check(t, trail)
	if changed && depth < 3 && !t.Failed() {
		for _, next := range steps {
			walk(t, u, next, steps, depth+1, trail+", "+next.name)
		}
	}
}

func everything(t *testing.T, file, mode string) map[string]string {
	modes := replaceAll(t, newDirs(t), file)
	if mode == Add {
		for p := range modes {
			if slices.Contains(addable, p) {
				modes[p] = Add
			}
		}
	}
	return modes
}

func restoreStep(file string, modes map[string]string) func(*testing.T, *user) bool {
	return func(t *testing.T, u *user) bool {
		// A fourth restore drops the oldest copy, as it is meant to.
		if exists(u.d.slot(len(slotNames) - 1)) {
			return false
		}
		require.NoError(t, Stage(ctx, u.d, file, modes))
		res, _ := applyPending(t, u.d)
		return res.Error == ""
	}
}

func undoStep(t *testing.T, u *user) bool {
	if !CanUndo(u.d) {
		return false
	}
	require.NoError(t, StageUndo(ctx, u.d))
	res, _ := applyPending(t, u.d)
	return res.Error == ""
}

// damageStep breaks a page of a table that holds nothing of the user's.
func damageStep(db func(Dirs) string, table string) func(*testing.T, *user) bool {
	return func(t *testing.T, u *user) bool {
		path := db(u.d)
		if !exists(path) || sealDB(ctx, path) != nil {
			return false
		}
		if _, err := os.Lstat(path + ".broken"); err == nil {
			return false
		}
		breakPage(t, path, table)
		require.NoError(t, os.WriteFile(path+".broken", nil, 0o600))
		return true
	}
}

// user makes values that can be told apart, and remembers those they have.
type user struct {
	d    Dirs
	name string
	n    int
	had  map[string]bool
	// single maps the values a later change overwrites to their file.
	single map[string]string
}

func newUser(d Dirs, name string) *user {
	return &user{d: d, name: name, had: map[string]bool{}, single: map[string]string{}}
}

func (u *user) clone(t *testing.T) *user {
	t.Helper()
	d := newDirs(t)
	for from, to := range map[string]string{u.d.Config: d.Config, u.d.Data: d.Data, u.d.State: d.State} {
		require.NoError(t, filepath.WalkDir(from, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			out := filepath.Join(to, strings.TrimPrefix(path, from))
			if e.IsDir() {
				return os.MkdirAll(out, 0o700)
			}
			// Rebuilt by whoever opens the database.
			if strings.HasSuffix(path, "-shm") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(out, data, 0o600)
		}))
	}
	c := &user{d: d, name: u.name, n: u.n, had: maps.Clone(u.had), single: map[string]string{}}
	for v, path := range u.single {
		c.single[v] = d.moved(u.d, path)
	}
	return c
}

// moved is path, a file under from, at its place under d.
func (d Dirs) moved(from Dirs, path string) string {
	for old, now := range map[string]string{from.Config: d.Config, from.Data: d.Data, from.State: d.State} {
		if rest, ok := strings.CutPrefix(path, old+string(filepath.Separator)); ok {
			return filepath.Join(now, rest)
		}
	}
	return path
}

// change is the user adding something to every part. What can't be written,
// into a damaged database, isn't theirs.
func (u *user) change(t *testing.T) {
	t.Helper()
	u.n++
	mark := func(part string) string { return fmt.Sprintf("<%s-%d-%s>", u.name, u.n, part) }
	keep := func(value string, err error) {
		if err == nil {
			u.had[value] = true
		}
	}
	for path, format := range map[string]string{
		filepath.Join(u.d.Config, "ui-settings.json"): `{"themeMode":%q}`,
		filepath.Join(u.d.Config, "settings.json"):    `{"marker":%q}`,
		filepath.Join(u.d.Config, "devices.json"):     `{"marker":%q}`,
		filepath.Join(u.d.Config, "lyrics.json"):      `{"marker":%q}`,
		filepath.Join(u.d.Config, "scrobble.json"):    `{"marker":%q}`,
		filepath.Join(u.d.Config, "cache.json"):       `{"marker":%q}`,
		filepath.Join(u.d.Config, "save-rules.json"):  `{"rules":[{"id":%q}]}`,
	} {
		// What is overwritten here was given up; what a restore replaced wasn't.
		for old, at := range u.single {
			if now, err := os.ReadFile(path); err == nil && at == path && strings.Contains(string(now), strings.Trim(old, "<>")) {
				delete(u.had, old)
				delete(u.single, old)
			}
		}
		v := mark(filepath.Base(path))
		write(t, path, fmt.Sprintf(format, v))
		u.had[v] = true
		u.single[v] = path
	}
	// Lists kept in one file grow.
	grow := func(path, key string, item map[string]any) {
		var doc map[string]any
		require.NoError(t, readJSON(path, &doc))
		if doc == nil {
			doc = map[string]any{"version": 1}
		}
		list, _ := doc[key].([]any)
		doc[key] = append(list, item)
		data, err := json.Marshal(doc)
		require.NoError(t, err)
		write(t, path, string(data))
	}
	v := mark("hidden-song")
	grow(u.d.uiState(), "hiddenItems", map[string]any{"library": libID, "id": v})
	u.had[v] = true
	v = mark("scrobble")
	grow(filepath.Join(u.d.State, "scrobble-queue.json"), "items", map[string]any{"target": "lastfm", "library": libID, "id": v, "title": v})
	u.had[v] = true
	for _, dir := range lyricsDirs {
		v = mark(dir)
		write(t, filepath.Join(u.d.Data, dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(v)))), fmt.Sprintf(`{"offset":1,"of":%q}`, v))
		u.had[v] = true
	}

	if s, err := library.Open(ctx, u.d.libraryDB()); err == nil {
		defer s.Close()
		v = mark("library")
		keep(v, s.AddLibrary(ctx, source.Library{ID: fmt.Sprintf("%s-%d", u.name, u.n), Kind: "local", Name: v, Config: map[string]any{"path": "/m"}}))
		if libs, err := s.Libraries(ctx); err == nil && len(libs) > 0 {
			on := true
			v = mark("favorite")
			keep(v, s.SetMark(ctx, libs[0].ID, "track", v, &on, nil))
			v, stars := mark("rated"), 4
			keep(v, s.SetMark(ctx, libs[0].ID, "track", v, nil, &stars))
			v = mark("waiting")
			grow(u.d.pendingPath(), "items", map[string]any{"library": libs[0].ID, "kind": "track", "id": v, "favorite": true})
			u.had[v] = true
			v = mark("pick")
			on1 := source.Ref{Library: libs[0].ID, ID: v}
			keep(v, s.SetPicks(ctx, []source.Ref{on1}, on1))
		}
	}
	if s, err := playlists.Open(ctx, u.d.playlistsDB()); err == nil {
		defer s.Close()
		v = mark("playlist")
		_, err := s.Create(ctx, v, []source.Track{track("a")})
		keep(v, err)
		v = mark("folder")
		_, err = s.CreateFolder(ctx, v)
		keep(v, err)
	}
	if h, err := history.Open(ctx, u.d.historyDB()); err == nil {
		defer h.Close()
		v = mark("artist")
		keep(v, h.ChooseArtist(ctx, history.ArtistChoice{Key: v, Artist: v, HiddenAt: 1_700_000_000}))
		v = mark("blocked")
		keep(v, h.BlockSong(ctx, history.BlockedSong{Library: libID, ID: v}))
		v, stars := mark("reaction"), 3
		keep(v, h.React(ctx, ipc.Reaction{Library: libID, Kind: "track", ID: v, Rating: &stars, Told: time.Now()}))
		v = mark("suggestion")
		keep(v, h.Suggested(ctx, []history.Suggestion{{Shelf: "new", Library: libID, Kind: "track", ID: v, Shown: true}}))
		v = mark("play")
		_, err := h.Import(ctx, []history.Imported{{Track: track(v), StartedAt: 1_700_000_000 + int64(len(u.had))*600, Heard: 100}}, nil)
		keep(v, err)
	}
}

// check fails for a value that no file holds.
func (u *user) check(t *testing.T, trail string) {
	t.Helper()
	var all strings.Builder
	for _, root := range []string{u.d.Config, u.d.Data, u.d.State} {
		require.NoError(t, filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			// A log is read through its database, and both sidecars go when
			// that closes.
			if err != nil || e.IsDir() || strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal") {
				return err
			}
			all.WriteString(contents(t, path))
			return nil
		}))
	}
	text := all.String()
	var gone []string
	for v := range u.had {
		// JSON writes the angle brackets escaped.
		escaped := strings.NewReplacer("<", `\u003c`, ">", `\u003e`).Replace(v)
		if !strings.Contains(text, v) && !strings.Contains(text, escaped) {
			gone = append(gone, v)
		}
	}
	require.Empty(t, gone, "gone after: %s", trail)
}

// unpacked caches what a backup holds: copies for Undo are moved, not changed.
var unpackedRows sync.Map

// contents is what a file holds: of a database its rows, as deleted ones stay
// in its pages, and of a backup the same for each entry.
func contents(t *testing.T, path string) string {
	if strings.HasSuffix(path, Ext) {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		key := sha256.Sum256(data)
		if v, ok := unpackedRows.Load(key); ok {
			return v.(string)
		}
		z, err := zip.OpenReader(path)
		require.NoError(t, err)
		defer z.Close()
		var out strings.Builder
		for _, f := range z.File {
			r, err := f.Open()
			require.NoError(t, err)
			entry, err := io.ReadAll(r)
			require.NoError(t, errors.Join(err, r.Close()))
			if !strings.HasSuffix(f.Name, ".db") {
				out.Write(entry)
				continue
			}
			db := filepath.Join(t.TempDir(), "x.db")
			require.NoError(t, os.WriteFile(db, entry, 0o600))
			out.WriteString(rows(db))
		}
		unpackedRows.Store(key, out.String())
		return out.String()
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	if strings.HasPrefix(string(data), "SQLite format 3") {
		return rows(path)
	}
	return string(data)
}

// rows is every readable row of a database; a damaged table is passed over.
func rows(path string) string {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return ""
	}
	defer db.Close()
	var tables []string
	names, err := db.Query("SELECT name FROM sqlite_schema WHERE type = 'table'")
	if err != nil {
		return ""
	}
	for names.Next() {
		var name string
		if names.Scan(&name) == nil {
			tables = append(tables, name)
		}
	}
	names.Close()
	var out strings.Builder
	for _, table := range tables {
		r, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			continue
		}
		cols, _ := r.Columns()
		for r.Next() {
			values := make([]any, len(cols))
			into := make([]any, len(cols))
			for i := range values {
				into[i] = &values[i]
			}
			if r.Scan(into...) != nil {
				break
			}
			for _, v := range values {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				fmt.Fprint(&out, v, "\n")
			}
		}
		r.Close()
	}
	return out.String()
}
