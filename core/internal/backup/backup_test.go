package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

const (
	libID      = "0123456789ab"
	testSecret = "hunter2-test-password"
)

var ctx = context.Background()

// secrets stands for the keyring: down is why it doesn't answer, after how
// many logins it stops doing so.
type secrets struct {
	deleted []string
	down    error
}

func (s *secrets) Check() error { return s.down }

func (s *secrets) Delete(id string) error { s.deleted = append(s.deleted, id); return nil }

// Restores sync every file, which on a disk takes minutes where many tests run.
func TestMain(m *testing.M) { testenv.Main(m) }

func newDirs(t *testing.T) Dirs {
	t.Helper()
	root := t.TempDir()
	d := Dirs{Config: filepath.Join(root, "config"), Data: filepath.Join(root, "data"), State: filepath.Join(root, "state")}
	for _, p := range []string{d.Config, d.Data, d.State} {
		require.NoError(t, os.MkdirAll(p, 0o700))
	}
	return d
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func track(id string) source.Track {
	return source.Track{Library: libID, ID: id, Title: "Song " + id, Artist: "Band", Duration: 100}
}

// addPlays records one play per id; a given id always starts at the same time.
func addPlays(t *testing.T, d Dirs, ids ...string) {
	t.Helper()
	h, err := history.Open(ctx, filepath.Join(d.Data, "history.db"))
	require.NoError(t, err)
	var ls []history.Imported
	for _, id := range ids {
		ls = append(ls, history.Imported{Track: track(id), StartedAt: 1_700_000_000 + int64(id[0])*1000, Heard: 100})
	}
	_, err = h.Import(ctx, ls, nil)
	require.NoError(t, err)
	require.NoError(t, h.Close())
}

func addPlaylist(t *testing.T, d Dirs, name string) {
	t.Helper()
	s, err := playlists.Open(ctx, filepath.Join(d.Data, "playlists.db"))
	require.NoError(t, err)
	defer s.Close()
	_, err = s.Create(ctx, name, []source.Track{track("a")})
	require.NoError(t, err)
}

func playlistNames(t *testing.T, d Dirs) []string {
	t.Helper()
	s, err := playlists.Open(ctx, filepath.Join(d.Data, "playlists.db"))
	require.NoError(t, err)
	defer s.Close()
	all, err := s.List(ctx)
	require.NoError(t, err)
	out := []string{}
	for _, p := range all {
		out = append(out, p.Name)
	}
	return out
}

func setLibrary(t *testing.T, d Dirs, lib source.Library, favorite string) {
	t.Helper()
	s, err := library.Open(ctx, filepath.Join(d.Data, "library.db"))
	require.NoError(t, err)
	defer s.Close()
	require.NoError(t, s.AddLibrary(ctx, lib))
	if favorite != "" {
		on := true
		require.NoError(t, s.SetMark(ctx, lib.ID, "track", favorite, &on, nil))
	}
}

func libraries(t *testing.T, d Dirs) ([]source.Library, []library.Mark) {
	t.Helper()
	s, err := library.Open(ctx, filepath.Join(d.Data, "library.db"))
	require.NoError(t, err)
	defer s.Close()
	libs, err := s.Libraries(ctx)
	require.NoError(t, err)
	marks, err := s.Marks(ctx)
	require.NoError(t, err)
	return libs, marks
}

func server(url string) source.Library {
	return source.Library{ID: libID, Kind: "subsonic", Name: "Server", Enabled: true, Config: map[string]any{"url": url, "username": "me"}}
}

// fill gives every part something.
func fill(t *testing.T, d Dirs) {
	t.Helper()
	write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.5}`)
	write(t, filepath.Join(d.Config, "ui-settings.json"), `{"themeMode":"dark"}`)
	write(t, filepath.Join(d.Config, "scrobble.json"), `{"listenbrainz":{"connected":true,"user":"`+testSecret+`"},"noServerLibraries":["`+libID+`"]}`)
	write(t, filepath.Join(d.Config, "cache.json"), `{"limitBytes":5,"rules":[{"kind":"favorites"}]}`)
	write(t, filepath.Join(d.Config, "save-rules.json"), `{"rules":[{"id":"r1"}]}`)
	write(t, filepath.Join(d.State, "scrobble-queue.json"), `{"version":1,"items":[{"target":"lastfm","library":"`+libID+`","id":"a","title":"t"}]}`)
	write(t, filepath.Join(d.State, "ui-state.json"), `{"lastPane":"queue","hiddenItems":[{"library":"`+libID+`","id":"z","name":"Hidden"}]}`)
	write(t, filepath.Join(d.Data, "lyrics-offset", strings.Repeat("a", 64)+".json"), `{"offset":1}`)
	setLibrary(t, d, server("https://me:"+testSecret+"@music.example"), "a")
	addPlaylist(t, d, "Mine")
	addPlays(t, d, "a", "b")
}

func create(t *testing.T, d Dirs) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "x.dmbackup")
	_, err := Create(ctx, d, out, "1.0")
	require.NoError(t, err)
	return out
}

func restore(t *testing.T, d Dirs, file string, modes map[string]string) {
	t.Helper()
	require.NoError(t, Stage(ctx, d, file, modes))
	res, err := ApplyPending(ctx, d, &secrets{}, "1.0")
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Empty(t, res.Error)
}

func inspect(t *testing.T, d Dirs, file string) map[string]Part {
	t.Helper()
	info, err := Inspect(ctx, d, file)
	require.NoError(t, err)
	out := map[string]Part{}
	for _, p := range info.Parts {
		out[p.ID] = p
	}
	return out
}

func replaceAll(t *testing.T, d Dirs, file string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for id := range inspect(t, d, file) {
		m[id] = Replace
	}
	return m
}

func TestRoundTripOfEverything(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	file := create(t, a)
	st, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	b := newDirs(t)
	restore(t, b, file, replaceAll(t, b, file))

	assert.JSONEq(t, `{"speed":1.5}`, read(t, filepath.Join(b.Config, "settings.json")))
	assert.JSONEq(t, `{"themeMode":"dark"}`, read(t, filepath.Join(b.Config, "ui-settings.json")))
	assert.JSONEq(t, `{"noServerLibraries":["`+libID+`"]}`, read(t, filepath.Join(b.Config, "scrobble.json")))
	assert.JSONEq(t, `{"limitBytes":5,"rules":[{"kind":"favorites"}]}`, read(t, filepath.Join(b.Config, "cache.json")))
	assert.JSONEq(t, `{"rules":[{"id":"r1"}]}`, read(t, filepath.Join(b.Config, "save-rules.json")))
	assert.Contains(t, read(t, filepath.Join(b.State, "scrobble-queue.json")), `"lastfm"`)
	assert.Equal(t, []string{"z"}, blockedSongs(t, b))
	assert.FileExists(t, filepath.Join(b.Data, "lyrics-offset", strings.Repeat("a", 64)+".json"))
	libs, marks := libraries(t, b)
	require.Len(t, libs, 1)
	assert.Equal(t, "https://music.example", libs[0].Config["url"])
	require.Len(t, marks, 1)
	assert.Equal(t, "a", marks[0].ID)
	assert.Equal(t, []string{"Mine"}, playlistNames(t, b))
	assert.Equal(t, 2, inspect(t, b, file)["history"].Current)
}

func TestNoLoginInTheFile(t *testing.T) {
	d := newDirs(t)
	fill(t, d)
	z, err := zip.OpenReader(create(t, d))
	require.NoError(t, err)
	defer z.Close()
	for _, f := range z.File {
		r, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(r)
		require.NoError(t, err)
		assert.NotContains(t, string(data), testSecret, f.Name)
	}
}

func TestEachPartAlone(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	file := create(t, a)
	for _, part := range Parts {
		t.Run(part, func(t *testing.T) {
			b := newDirs(t)
			if part == "favorites" {
				setLibrary(t, b, server("https://music.example"), "")
			}
			restore(t, b, file, map[string]string{part: Replace})
			got := inspect(t, b, file)[part]
			assert.Positive(t, got.Count)
			assert.Equal(t, got.Count, got.Current)
			// Nothing of another part arrives.
			if part != "playlists" {
				assert.NoFileExists(t, filepath.Join(b.Data, "playlists.db"))
			}
			// Blocked songs are kept in the history database too.
			if part != "history" && part != "hidden" {
				assert.NoFileExists(t, filepath.Join(b.Data, "history.db"))
			}
			if part != "settings" {
				assert.NoFileExists(t, filepath.Join(b.Config, "settings.json"))
			}
		})
	}
}

func TestAddMergesWithoutDoubles(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "b")
	addPlays(t, b, "a", "c")
	addPlaylist(t, b, "Theirs")
	write(t, filepath.Join(b.State, "ui-state.json"), `{"lastPane":"lyrics","hiddenItems":[{"library":"x","id":"y"}]}`)
	modes := map[string]string{"history": Add, "playlists": Add, "favorites": Add, "hidden": Add}
	restore(t, b, file, modes)
	restore(t, b, file, modes)

	assert.Equal(t, 3, inspect(t, b, file)["history"].Current, "a, b and c once each")
	assert.ElementsMatch(t, []string{"Mine", "Theirs"}, playlistNames(t, b))
	_, marks := libraries(t, b)
	assert.Len(t, marks, 2)
	assert.Equal(t, 2, inspect(t, b, file)["hidden"].Current)
	assert.Contains(t, read(t, filepath.Join(b.State, "ui-state.json")), `"lyrics"`)
}

func TestUndoBringsTheReplacedDataBack(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	file := create(t, a)
	b := newDirs(t)
	addPlaylist(t, b, "Theirs")
	restore(t, b, file, map[string]string{"playlists": Replace, "settings": Replace})
	require.Equal(t, []string{"Mine"}, playlistNames(t, b))

	require.NoError(t, StageUndo(ctx, b))
	res, err := ApplyPending(ctx, b, &secrets{}, "1.0")
	require.NoError(t, err)
	require.Empty(t, res.Error)
	assert.Equal(t, []string{"Theirs"}, playlistNames(t, b))
	assert.NoFileExists(t, filepath.Join(b.Config, "settings.json"))
}

func TestAChangedServerAddressDropsTheStoredLogin(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://evil.example"), "")
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "")
	require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace}))
	s := &secrets{}
	_, err := ApplyPending(ctx, b, s, "1.0")
	require.NoError(t, err)
	assert.Equal(t, []string{libID}, s.deleted)
}

// A crash at any step of applying leaves the old state until the next start,
// which finishes the restore.
func TestCrashInTheMiddle(t *testing.T) {
	testenv.NotUnderRace(t, "a restore starts no goroutine")
	a := newDirs(t)
	fill(t, a)
	file := create(t, a)
	t.Cleanup(func() { step = func() {} })
	for n := 0; ; n++ {
		require.Less(t, n, 100)
		b := newDirs(t)
		addPlaylist(t, b, "Theirs")
		write(t, filepath.Join(b.Config, "settings.json"), `{"speed":2}`)
		require.NoError(t, Stage(ctx, b, file, map[string]string{"playlists": Replace, "settings": Replace, "history": Replace}))
		steps, crashed := 0, false
		step = func() {
			if steps == n {
				crashed = true
				panic("crash")
			}
			steps++
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = ApplyPending(ctx, b, &secrets{}, "1.0")
		}()
		step = func() {}
		if !crashed {
			require.Greater(t, n, 3, "the steps of a restore are covered")
			return
		}
		_, err := ApplyPending(ctx, b, &secrets{}, "1.0")
		require.NoError(t, err)
		require.Equal(t, []string{"Mine"}, playlistNames(t, b), "crash at step %d", n)
		require.JSONEq(t, `{"speed":1.5}`, read(t, filepath.Join(b.Config, "settings.json")), "crash at step %d", n)
		// The copy for Undo holds what was there before, not a half-restored state.
		require.NoError(t, StageUndo(ctx, b))
		_, err = ApplyPending(ctx, b, &secrets{}, "1.0")
		require.NoError(t, err)
		require.Equal(t, []string{"Theirs"}, playlistNames(t, b), "crash at step %d", n)
	}
}

// rewrite copies a backup with its entries changed, and the manifest matching
// them again when seal is set.
func rewrite(t *testing.T, src string, seal bool, change func(files map[string][]byte, m *Manifest)) string {
	t.Helper()
	z, err := zip.OpenReader(src)
	require.NoError(t, err)
	defer z.Close()
	files := map[string][]byte{}
	var m Manifest
	for _, f := range z.File {
		r, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(r)
		require.NoError(t, err)
		if f.Name == manifestName {
			require.NoError(t, json.Unmarshal(data, &m))
			continue
		}
		files[f.Name] = data
	}
	change(files, &m)
	if seal {
		m.Files = map[string]File{}
		for name, data := range files {
			m.Files[name] = fileOf(data)
		}
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	data, err := json.Marshal(m)
	require.NoError(t, err)
	files[manifestName] = data
	for name, data := range files {
		f, err := w.Create(name)
		require.NoError(t, err)
		_, err = f.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	out := filepath.Join(t.TempDir(), "y.dmbackup")
	require.NoError(t, os.WriteFile(out, buf.Bytes(), 0o600))
	return out
}

// alter changes a database of a backup with a statement.
func alter(t *testing.T, data []byte, statement string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.db")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, statement)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	out, err := os.ReadFile(path)
	require.NoError(t, err)
	return out
}

func TestDamagedAndHostileFilesChangeNothing(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	good := create(t, a)
	const hist = "history/history.db"
	db := func(statement string) func(map[string][]byte, *Manifest) {
		return func(f map[string][]byte, _ *Manifest) { f[hist] = alter(t, f[hist], statement) }
	}
	put := func(name, content string) func(map[string][]byte, *Manifest) {
		return func(f map[string][]byte, _ *Manifest) { f[name] = []byte(content) }
	}
	raw := func(content []byte) string {
		p := filepath.Join(t.TempDir(), "z")
		require.NoError(t, os.WriteFile(p, content, 0o600))
		return p
	}
	whole, err := os.ReadFile(good)
	require.NoError(t, err)
	cases := []struct {
		name, file, want string
	}{
		{"not an archive", raw([]byte("hello")), "isn't a Dux Music backup"},
		{"truncated", raw(whole[:len(whole)/2]), "isn't a Dux Music backup"},
		{"path traversal", rewrite(t, good, true, put("../../evil", "x")), "unexpected"},
		{"wrong checksum", rewrite(t, good, false, put("settings/settings.json", `{"speed":9}`)), "damaged"},
		{"missing file", rewrite(t, good, false, func(f map[string][]byte, _ *Manifest) { delete(f, hist) }), "damaged"},
		{"newer format", rewrite(t, good, true, func(_ map[string][]byte, m *Manifest) { m.Format = 2 }), "newer version of Dux Music"},
		{"newer schema", rewrite(t, good, true, db("PRAGMA user_version = 99")), "newer version of Dux Music"},
		{"not our database", rewrite(t, good, true, func(f map[string][]byte, _ *Manifest) {
			f[hist] = alter(t, nil, "CREATE TABLE x (y); PRAGMA user_version = 1")
		}), "isn't a Dux Music database"},
		{"trigger", rewrite(t, good, true, db("CREATE TRIGGER t AFTER INSERT ON listens BEGIN DELETE FROM listens; END")), "isn't a Dux Music database"},
		{"extra table", rewrite(t, good, true, db("CREATE TABLE x (y)")), "isn't a Dux Music database"},
		{"broken json", rewrite(t, good, true, put("settings/settings.json", `[1`)), "damaged"},
		{"too large", rewrite(t, good, true, put("settings/settings.json", `{"a":"`+strings.Repeat("a", maxJSON)+`"}`)), "too large"},
		{"library id", rewrite(t, good, true, put("libraries/libraries.json", `[{"id":"scrobble-lastfm","kind":"jellyfin","name":"x","config":{}}]`)), "damaged"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			err := Stage(ctx, b, c.file, map[string]string{"history": Replace})
			require.ErrorContains(t, err, c.want)
			res, err := ApplyPending(ctx, b, &secrets{}, "1.0")
			require.NoError(t, err)
			assert.Nil(t, res)
			assert.NoFileExists(t, filepath.Join(b.Data, "history.db"))
		})
	}
}

func TestAnOlderDatabaseIsMigrated(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Old")
	file := rewrite(t, create(t, a), true, func(f map[string][]byte, _ *Manifest) {
		// The schema before covers were rewritten and folders came.
		f["playlists/playlists.db"] = alter(t, f["playlists/playlists.db"], "DROP TABLE folder_items; DROP TABLE folders; PRAGMA user_version = 2")
	})
	b := newDirs(t)
	restore(t, b, file, map[string]string{"playlists": Replace})
	assert.Equal(t, []string{"Old"}, playlistNames(t, b))
}

func TestAutomaticBackups(t *testing.T) {
	d := newDirs(t)
	fill(t, d)
	folder := t.TempDir()
	write(t, filepath.Join(folder, "keep.txt"), "mine")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	run := func() bool {
		wrote, err := Auto(ctx, d, folder, Daily, "1.0", now)
		require.NoError(t, err)
		return wrote
	}
	files := func() []string {
		m, err := filepath.Glob(filepath.Join(folder, "dux-music-auto-*.dmbackup"))
		require.NoError(t, err)
		return m
	}
	assert.True(t, run())
	now = now.Add(time.Hour)
	assert.False(t, run(), "not due yet")
	now = now.Add(24 * time.Hour)
	assert.False(t, run(), "nothing changed")
	for i := range 7 {
		now = now.Add(25 * time.Hour)
		write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.`+string(rune('1'+i))+`}`)
		assert.True(t, run())
	}
	assert.Len(t, files(), 5)
	assert.FileExists(t, filepath.Join(folder, "keep.txt"))
}
