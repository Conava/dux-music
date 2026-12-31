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
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

// A backup keeps which marks the account was seen to have. An earlier
// version's kept the change time of those too: there all of a syncing server
// count as the account's, but the queued ones.
func TestSyncedMarksAreTheAccounts(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://music.example"), "heart")
	s, err := library.Open(ctx, filepath.Join(a.Data, "library.db"))
	require.NoError(t, err)
	on := true
	require.NoError(t, s.SetMark(ctx, libID, "artist", "queued", &on, nil))
	// The server refused this one: it is the app's alone.
	require.NoError(t, s.SetMark(ctx, libID, "artist", "refused", &on, nil))
	require.NoError(t, s.Close())
	exec(t, filepath.Join(a.Data, "library.db"), "UPDATE marks SET changed_at = 0 WHERE id = 'heart'")
	write(t, filepath.Join(a.State, "pending-marks.json"),
		`{"version":1,"items":[{"library":"`+libID+`","kind":"artist","id":"queued","favorite":true}]}`)
	file := create(t, a)

	rewrite(t, file, true, func(files map[string][]byte, _ *Manifest) {
		var marks []library.Mark
		require.NoError(t, json.Unmarshal(files["favorites/marks.json"], &marks))
		for _, m := range marks {
			assert.Equal(t, m.ID != "heart", m.ChangedAt > 0, "%s in the file", m.ID)
		}
	})
	// as an earlier version wrote it, with the time of the change in the app
	older := rewrite(t, file, true, func(files map[string][]byte, m *Manifest) {
		m.KnownMarks = false
		var marks []library.Mark
		require.NoError(t, json.Unmarshal(files["favorites/marks.json"], &marks))
		for i := range marks {
			marks[i].ChangedAt, marks[i].HeartedAt = 1_700_000_000, 0
		}
		data, err := json.Marshal(marks)
		require.NoError(t, err)
		files["favorites/marks.json"] = data
	})
	off := server("https://music.example")
	off.Config["syncFavorites"] = false
	for _, tt := range []struct {
		name, file string
		parts      []string
		refused    bool
	}{
		{"a backup", file, []string{"libraries", "favorites"}, true},
		{"an earlier version's", older, []string{"libraries", "favorites"}, false},
		{"an earlier version's favorites into a source with the sync off", older, []string{"favorites"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newDirs(t)
			setLibrary(t, b, off, "")
			modes := map[string]string{}
			for _, p := range tt.parts {
				modes[p] = Replace
			}
			restore(t, b, tt.file, modes)
			_, marks := libraries(t, b)
			changed := map[string]bool{}
			for _, m := range marks {
				changed[m.ID] = m.ChangedAt > 0
				assert.True(t, m.Favorite, m.ID)
			}
			assert.Equal(t, map[string]bool{"heart": false, "queued": true, "refused": tt.refused}, changed)
		})
	}
}

// Logins, secrets and what was only cached don't leave the device.
func TestWhatStaysOutOfTheFile(t *testing.T) {
	d := newDirs(t)
	fill(t, d)
	lib := server("https://second.example")
	lib.ID = "second"
	for _, k := range []string{"password", "token", "cookies", "apiKey", "clientSecret"} {
		lib.Config[k] = testSecret
	}
	setLibrary(t, d, lib, "")
	h := openHistory(t, d)
	require.NoError(t, h.KeepRecommended(ctx, h.Generation(), []history.Recommended{{Day: 1, Shelf: "new", Items: []byte(`["cached-shelf"]`)}}, 0))
	require.NoError(t, h.Close())

	rewrite(t, create(t, d), true, func(f map[string][]byte, _ *Manifest) {
		require.NotEmpty(t, f)
		for name, data := range f {
			assert.NotContains(t, string(data), testSecret, name)
			assert.NotContains(t, string(data), "cached-shelf", name)
		}
	})
}

func TestAddMergesWithoutDoubles(t *testing.T) {
	a := newDirs(t)
	fill(t, a)
	h := openHistory(t, a)
	_, err := h.Import(ctx, nil, []history.ImportedMark{{At: 1_700_000_000, Library: libID, Kind: "track", ID: "a"}})
	require.NoError(t, err)
	require.NoError(t, h.Close())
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
	h = openHistory(t, b)
	liked, err := h.Reactions(ctx)
	require.NoError(t, err)
	require.NoError(t, h.Close())
	require.Len(t, liked, 1, "when a song was liked comes with the history, once")
	assert.Equal(t, int64(1_700_000_000), liked[0].At)
	_, marks := libraries(t, b)
	assert.Len(t, marks, 2)
	assert.Equal(t, 2, inspect(t, b, file)["hidden"].Current)
	assert.Contains(t, read(t, filepath.Join(b.State, "ui-state.json")), `"lyrics"`)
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

// archive is a zip holding empty files of these names.
func archive(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range names {
		_, err := w.Create(name)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// many20k is one name more than a backup may hold.
func many20k() []string {
	names := make([]string, maxFiles+1)
	for i := range names {
		names[i] = strconv.Itoa(i)
	}
	return names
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
	playlistDB := func(statement string) func(map[string][]byte, *Manifest) {
		const list = "playlists/playlists.db"
		return func(f map[string][]byte, _ *Manifest) { f[list] = alter(t, f[list], statement) }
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
		{"no file", filepath.Join(t.TempDir(), "nothing"), "doesn't exist"},
		{"no manifest", raw(archive(t, "x")), "isn't a Dux Music backup"},
		{"a file twice", raw(archive(t, "x", "x")), "a file is in it twice"},
		{"an unknown part", rewrite(t, good, true, func(_ map[string][]byte, m *Manifest) { m.Parts["extra"] = 1 }), "unknown part"},
		{"a wrong list of parts", rewrite(t, good, true, func(_ map[string][]byte, m *Manifest) { delete(m.Parts, "playlists") }), "list of parts"},
		{"a file the list doesn't name", rewrite(t, good, false, func(_ map[string][]byte, m *Manifest) { delete(m.Files, "settings/settings.json") }), "list of files"},
		{"too many files", raw(archive(t, many20k()...)), "too many files"},
		{"settings that are no object", rewrite(t, good, true, put("settings/settings.json", `null`)), "damaged"},
		{"waiting favorites of another format", rewrite(t, good, true, put("favorites/pending.json", `{"version":2}`)), "damaged"},
		{"an artist without a name", rewrite(t, good, true, put("hidden/artists.json", `[{"key":""}]`)), "damaged"},
		{"a mark that is no mark", rewrite(t, good, true, put("favorites/marks.json", `{}`)), "damaged"},
		{"a pick that is no pick", rewrite(t, good, true, put("libraries/picks.json", `{}`)), "damaged"},
		{"a block without an id", rewrite(t, good, true, put("hidden/blocked.json", `[{"library":"l","id":""}]`)), ""},
		{"a trigger under a name SQLite reserves", rewrite(t, good, true, db("CREATE TRIGGER sqlitexstat1 AFTER INSERT ON listens BEGIN DELETE FROM listens; END")), "isn't a Dux Music database"},
		{"text in a play", rewrite(t, good, true, db("UPDATE listens SET duration = 'long'")), ""},
		{"text in a playlist's number", rewrite(t, good, true, playlistDB("UPDATE playlists SET created = 'x'")), ""},
		{"a broken track", rewrite(t, good, true, playlistDB("UPDATE items SET track = 'nope'")), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			err := Stage(ctx, b, c.file, map[string]string{"history": Replace, "playlists": Replace, "hidden": Replace})
			require.ErrorContains(t, err, c.want)
			if strings.Contains(c.want, "backup") {
				_, err = Inspect(ctx, b, c.file)
				require.ErrorContains(t, err, c.want, "looking at it says the same")
			}
			res, err := ApplyPending(ctx, b, &secrets{}, "1.0")
			require.NoError(t, err)
			assert.Nil(t, res)
			assert.NoFileExists(t, filepath.Join(b.Data, "history.db"))
		})
	}
	t.Run("a choice the file can't serve", func(t *testing.T) {
		b := newDirs(t)
		for want, modes := range map[string]map[string]string{
			"choose what to restore": {},
			"the mode is":            {"playlists": "merge"},
			"holds no":               {"extra": Replace},
			"can only be replaced":   {"settings": Add},
		} {
			require.ErrorContains(t, Stage(ctx, b, good, modes), want)
			assert.NoFileExists(t, b.requestPath(), want)
		}
		require.ErrorContains(t, StageUndo(ctx, b), "no restore to undo")
		// A restore that was committed has to finish first.
		write(t, b.commitPath(), "{}")
		require.ErrorContains(t, Stage(ctx, b, good, map[string]string{"playlists": Replace}), "unfinished")
	})
}

// A backup, which may be somebody else's, answers no question for the user and
// sets no proxy.
func TestARestoreKeepsTheDevicesConsentAndProxy(t *testing.T) {
	theirs := newDirs(t)
	write(t, filepath.Join(theirs.Config, "settings.json"), `{"speed":2,"servicesSeen":true,"proxyUrl":"http://theirs:8080","proxyBypassLocal":false}`)
	file := create(t, theirs)
	for name, c := range map[string]struct{ mine, want string }{
		"a new device":        {"", `{"speed":2}`},
		"the notice not seen": {`{"speed":1}`, `{"speed":2}`},
		"answered, with a proxy": {`{"servicesSeen":true,"proxyUrl":"http://mine:3128"}`,
			`{"speed":2,"servicesSeen":true,"proxyUrl":"http://mine:3128"}`},
	} {
		t.Run(name, func(t *testing.T) {
			mine := newDirs(t)
			if c.mine != "" {
				write(t, filepath.Join(mine.Config, "settings.json"), c.mine)
			}
			restore(t, mine, file, map[string]string{"settings": Replace})
			assert.JSONEq(t, c.want, read(t, filepath.Join(mine.Config, "settings.json")))
		})
	}
}
