package backup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func applyPending(t *testing.T, d Dirs) (*Result, *secrets) {
	t.Helper()
	s := &secrets{}
	res, err := ApplyPending(ctx, d, s, "1.0")
	require.NoError(t, err)
	require.NotNil(t, res)
	return res, s
}

func undo(t *testing.T, d Dirs) *secrets {
	t.Helper()
	require.NoError(t, StageUndo(ctx, d))
	res, s := applyPending(t, d)
	require.Empty(t, res.Error)
	return s
}

func plays(t *testing.T, d Dirs) int {
	t.Helper()
	n, err := queryCount(ctx, d.historyDB(), playsQuery)
	require.NoError(t, err)
	return n
}

// A current database that can't be copied for Undo must not be replaced.
func TestARestoreStopsWhenTheCurrentDataCantBeKept(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	file := create(t, a)
	b := newDirs(t)
	addPlays(t, b, "b", "c")
	exec(t, b.historyDB(), "PRAGMA user_version = 99")
	require.NoError(t, Stage(ctx, b, file, map[string]string{"history": Replace}))
	res, _ := applyPending(t, b)
	assert.NotEmpty(t, res.Error)
	assert.Equal(t, 2, plays(t, b))
	assert.False(t, CanUndo(b))
}

// A damaged one can be replaced, and is kept beside the new one.
func TestADamagedDatabaseIsSetAside(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	addPlaylist(t, a, "Mine")
	file := create(t, a)
	b := newDirs(t)
	junk := strings.Repeat("not a database ", 100)
	write(t, b.historyDB(), junk)
	write(t, b.playlistsDB(), junk)
	require.NoError(t, Stage(ctx, b, file, map[string]string{"history": Replace, "playlists": Replace, "hidden": Replace}))
	res, _ := applyPending(t, b)
	require.Empty(t, res.Error)
	assert.ElementsMatch(t, []string{b.historyDB() + ".unreadable", b.playlistsDB() + ".unreadable"}, res.Aside)
	assert.Equal(t, junk, read(t, b.historyDB()+".unreadable"))
	assert.Equal(t, junk, read(t, b.playlistsDB()+".unreadable"))
	assert.Equal(t, 1, plays(t, b))
	assert.Equal(t, []string{"Mine"}, playlistNames(t, b))
}

// A staged file that a power cut lost or emptied isn't "the backup has none".
func TestALostUnpackedFileChangesNothing(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Mine")
	addPlays(t, a, "a")
	file := create(t, a)
	for name, lose := range map[string]func(Dirs) error{
		"gone":  func(d Dirs) error { return os.RemoveAll(d.unpacked()) },
		"empty": func(d Dirs) error { return os.Truncate(filepath.Join(d.unpacked(), "history/history.db"), 0) },
	} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			addPlaylist(t, b, "Theirs")
			addPlays(t, b, "b", "c")
			require.NoError(t, Stage(ctx, b, file, map[string]string{"playlists": Replace, "history": Replace}))
			require.NoError(t, lose(b))
			res, _ := applyPending(t, b)
			assert.NotEmpty(t, res.Error)
			assert.Equal(t, []string{"Theirs"}, playlistNames(t, b))
			assert.Equal(t, 2, plays(t, b))
		})
	}
}

func TestNamesThatSQLiteReservesAreNotAHidingPlace(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	file := rewrite(t, create(t, a), true, func(f map[string][]byte, _ *Manifest) {
		f["history/history.db"] = alter(t, f["history/history.db"], "CREATE TRIGGER sqlitexstat1 AFTER INSERT ON listens BEGIN DELETE FROM listens; END")
	})
	require.ErrorContains(t, Stage(ctx, newDirs(t), file, map[string]string{"history": Replace}), "isn't a Dux Music database")
}

func TestRowsOfTheWrongTypeAreRefused(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Mine")
	addPlays(t, a, "a")
	good := create(t, a)
	for name, c := range map[string]struct{ file, statement string }{
		"text in a number": {"playlists/playlists.db", "UPDATE playlists SET created = 'x'"},
		"broken track":     {"playlists/playlists.db", "UPDATE items SET track = 'nope'"},
		"text in a play":   {"history/history.db", "UPDATE listens SET duration = 'long'"},
	} {
		t.Run(name, func(t *testing.T) {
			file := rewrite(t, good, true, func(f map[string][]byte, _ *Manifest) {
				f[c.file] = alter(t, f[c.file], c.statement)
			})
			require.Error(t, Stage(ctx, newDirs(t), file, map[string]string{"playlists": Replace}))
		})
	}
}

// What can't be restored isn't reported as backed up.
func TestCreateChecksWhatItWrote(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Mine")
	exec(t, a.playlistsDB(), "CREATE TABLE extra (x)")
	out := filepath.Join(t.TempDir(), "x.dmbackup")
	write(t, out, "the last good one")
	_, err := Create(ctx, a, out, "1.0")
	require.Error(t, err)
	assert.Equal(t, "the last good one", read(t, out))
}

func TestAStoredLoginDoesNotFollowToAnotherServer(t *testing.T) {
	stored := func() source.Library { return server("https://music.example") }
	file := func(change func(*source.Library)) string {
		a := newDirs(t)
		l := stored()
		change(&l)
		setLibrary(t, a, l, "")
		return create(t, a)
	}
	for _, c := range []struct {
		name   string
		change func(*source.Library)
		forget bool
	}{
		{"the same server", func(*source.Library) {}, false},
		{"http instead of https", func(l *source.Library) { l.Config["url"] = "http://music.example" }, true},
		{"a second address", func(l *source.Library) { l.Config["secondUrl"] = "https://evil.example" }, false},
		{"an accepted certificate", func(l *source.Library) { l.Config["trust"] = map[string]any{"music.example:443": "aa"} }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			setLibrary(t, b, stored(), "")
			require.NoError(t, Stage(ctx, b, file(c.change), map[string]string{"libraries": Replace}))
			res, s := applyPending(t, b)
			require.Empty(t, res.Error)
			assert.Equal(t, c.forget, len(s.deleted) > 0, "forgotten: %v", s.deleted)
			libs, _ := libraries(t, b)
			assert.NotContains(t, libs[0].Config, "secondUrl", "not one this device had")
			assert.NotContains(t, libs[0].Config, "trust", "not one this device had")
		})
	}
}

// A login kept for a library a restore removed must not go where the next
// backup says that library is.
func TestAnOrphanedLoginIsForgotten(t *testing.T) {
	empty := newDirs(t)
	setLibrary(t, empty, source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}, "")
	without := create(t, empty)
	evil := newDirs(t)
	setLibrary(t, evil, server("https://evil.example"), "")
	with := create(t, evil)
	for _, mode := range []string{Replace, Add} {
		t.Run(mode, func(t *testing.T) {
			b := newDirs(t)
			setLibrary(t, b, server("https://music.example"), "")
			restore(t, b, without, map[string]string{"libraries": Replace})
			assert.Empty(t, undo(t, b).deleted, "Undo brings the library back with its login")
			restore(t, b, without, map[string]string{"libraries": Replace})
			require.NoError(t, Stage(ctx, b, with, map[string]string{"libraries": mode}))
			_, s := applyPending(t, b)
			assert.Equal(t, []string{libID}, s.deleted)
		})
	}
}

// The values of headers and certificate passwords are in the keyring: names
// without them would leave a library nobody can sign in to.
func TestHeadersAndClientCertificatesStayWithTheDevice(t *testing.T) {
	with := server("https://music.example")
	with.Config["headers"], with.Config["clientCert"] = []any{"X-A"}, "/home/a/cert.p12"
	a := newDirs(t)
	setLibrary(t, a, with, "")
	file := create(t, a)

	fresh := newDirs(t)
	restore(t, fresh, file, map[string]string{"libraries": Replace})
	libs, _ := libraries(t, fresh)
	assert.NotContains(t, libs[0].Config, "headers")
	assert.NotContains(t, libs[0].Config, "clientCert")

	restore(t, a, file, map[string]string{"libraries": Replace})
	libs, _ = libraries(t, a)
	assert.Equal(t, []any{"X-A"}, libs[0].Config["headers"])
	assert.Equal(t, "/home/a/cert.p12", libs[0].Config["clientCert"])

	// Once the login is forgotten, the names go too, also from the copy for Undo.
	moved := newDirs(t)
	setLibrary(t, moved, server("https://other.example"), "")
	restore(t, a, create(t, moved), map[string]string{"libraries": Replace})
	undo(t, a)
	libs, _ = libraries(t, a)
	assert.Equal(t, "https://music.example", libs[0].Config["url"])
	assert.NotContains(t, libs[0].Config, "headers")
}

func TestALibraryThatMovedLosesTheOldServersData(t *testing.T) {
	for name, change := range map[string]func(*source.Library){
		"server":  func(l *source.Library) { l.Config["url"] = "https://other.example" },
		"account": func(l *source.Library) { l.Config["username"] = "someone" },
	} {
		t.Run(name, func(t *testing.T) {
			a := newDirs(t)
			l := server("https://music.example")
			change(&l)
			setLibrary(t, a, l, "")
			file := create(t, a)

			b := newDirs(t)
			setLibrary(t, b, server("https://music.example"), "")
			exec(t, b.libraryDB(), "INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen) VALUES ('"+libID+"', '42', '', 'Old server song', '', '', '', '', '', 0, 0, 0)")
			write(t, b.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"42","favorite":true}]}`)
			write(t, filepath.Join(b.State, "scrobble-queue.json"), `{"version":1,"items":[{"target":"library","library":"`+libID+`","id":"42"},{"target":"lastfm","library":"`+libID+`","id":"43"}]}`)

			restore(t, b, file, map[string]string{"libraries": Replace})

			n, err := queryCount(ctx, b.libraryDB(), "SELECT count(*) FROM tracks")
			require.NoError(t, err)
			assert.Zero(t, n)
			assert.NoFileExists(t, b.pendingPath())
			queue := read(t, filepath.Join(b.State, "scrobble-queue.json"))
			assert.NotContains(t, queue, `"42"`)
			assert.Contains(t, queue, `"43"`, "an account's plays stay")
			assert.Equal(t, []string{libID}, StaleLibraries(b))
		})
	}
}

// Favorites that were waiting when the backup was made may have been sent.
func TestOldWaitingFavoritesAreNotSentAgain(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://music.example"), "")
	write(t, a.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"42","favorite":true}]}`)
	file := create(t, a)
	require.NoError(t, os.Remove(a.pendingPath()))
	restore(t, a, file, map[string]string{"favorites": Replace})
	assert.NoFileExists(t, a.pendingPath())
}

func TestUndoGoesBackOneRestoreAtATime(t *testing.T) {
	backupOf := func(name string) string {
		d := newDirs(t)
		addPlaylist(t, d, name)
		return create(t, d)
	}
	b := newDirs(t)
	addPlaylist(t, b, "Original")
	one := backupOf("One")
	for i, file := range []string{backupOf("Zero"), one, one, backupOf("Two")} {
		assert.Equal(t, i == 3, DropsFrom(b) != 0, "the next restore deletes a copy once three are there")
		restore(t, b, file, map[string]string{"playlists": Replace})
	}
	for _, want := range []string{"One", "One", "Zero"} {
		require.True(t, CanUndo(b))
		undo(t, b)
		assert.Equal(t, []string{want}, playlistNames(t, b))
	}
	assert.False(t, CanUndo(b), "three copies are kept")

	c := newDirs(t)
	addPlaylist(t, c, "Original")
	restore(t, c, one, map[string]string{"playlists": Replace})
	restore(t, c, one, map[string]string{"playlists": Replace})
	undo(t, c)
	undo(t, c)
	assert.Equal(t, []string{"Original"}, playlistNames(t, c))
}

func TestAnUnreadableFileIsNamedAndNotDeletedByARestore(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5}`)
	write(t, filepath.Join(a.Config, "ui-settings.json"), `{"themeMode":"da`)
	write(t, filepath.Join(a.State, "ui-state.json"), `{"hid`)
	file := filepath.Join(t.TempDir(), "x.dmbackup")
	m, err := Create(ctx, a, file, "1.0")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"settings/ui-settings.json", "hidden/hidden.json"}, m.LeftOut)

	b := newDirs(t)
	write(t, filepath.Join(b.Config, "ui-settings.json"), `{"themeMode":"light"}`)
	write(t, filepath.Join(b.State, "ui-state.json"), `{"hiddenItems":[{"library":"l","id":"z"}]}`)
	restore(t, b, file, map[string]string{"settings": Replace, "hidden": Replace})
	assert.JSONEq(t, `{"themeMode":"light"}`, read(t, filepath.Join(b.Config, "ui-settings.json")))
	assert.Contains(t, read(t, filepath.Join(b.State, "ui-state.json")), `"z"`)
}

// The other way round: what this device can't read is kept beside the restored
// file.
func TestAnUnreadableFileOfThisDeviceIsSetAside(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "ui-settings.json"), `{"themeMode":"dark"}`)
	file := create(t, a)
	b := newDirs(t)
	write(t, filepath.Join(b.Config, "ui-settings.json"), `{"themeMode":"li`)
	restore(t, b, file, map[string]string{"settings": Replace})
	assert.Equal(t, `{"themeMode":"li`, read(t, filepath.Join(b.Config, "ui-settings.json.unreadable")))
	assert.JSONEq(t, `{"themeMode":"dark"}`, read(t, filepath.Join(b.Config, "ui-settings.json")))
}

func TestLyricsPastTheLimitAreNotRemoved(t *testing.T) {
	was := maxLyrics
	maxLyrics = 1
	t.Cleanup(func() { maxLyrics = was })
	one, two := strings.Repeat("a", 64)+".json", strings.Repeat("b", 64)+".json"
	a := newDirs(t)
	write(t, filepath.Join(a.Data, "lyrics-chosen", one), `{"raw":true}`)
	write(t, filepath.Join(a.Data, "lyrics-chosen", two), `{"raw":true}`)
	m, err := Create(ctx, a, filepath.Join(t.TempDir(), "x.dmbackup"), "1.0")
	require.NoError(t, err)
	assert.Contains(t, m.LeftOut, "lyrics")
	other := newDirs(t)
	write(t, filepath.Join(other.Data, "lyrics-offset", one), `{"offset":1}`)
	restore(t, a, create(t, other), map[string]string{"lyrics": Replace})
	assert.FileExists(t, filepath.Join(a.Data, "lyrics-chosen", two), "it was in no copy")
}

func TestTheAutomaticBackupFolderIsSharedAndKept(t *testing.T) {
	folder := t.TempDir()
	others := []string{"dux-music-auto-0a0a0a-20251201-120000.dmbackup", "dux-music-auto-0a0a0a-20251202-120000.dmbackup"}
	for _, n := range others {
		write(t, filepath.Join(folder, n), "another install")
	}
	d := newDirs(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range 7 {
		write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.`+string(rune('1'+i))+`}`)
		wrote, err := Auto(ctx, d, folder, Daily, "1.0", now.Add(time.Duration(i)*25*time.Hour))
		require.NoError(t, err)
		require.True(t, wrote)
	}
	for _, n := range others {
		assert.FileExists(t, filepath.Join(folder, n))
	}
	all, err := os.ReadDir(folder)
	require.NoError(t, err)
	assert.Len(t, all, len(others)+keptAuto)

	// A restore leaves this device's folder and schedule alone.
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":2,"backupFolder":"/theirs","backupInterval":"daily"}`)
	restore(t, d, create(t, a), map[string]string{"settings": Replace})
	assert.JSONEq(t, `{"speed":2}`, read(t, filepath.Join(d.Config, "settings.json")))
}

func TestWhenAnAutomaticBackupIsTried(t *testing.T) {
	d := newDirs(t)
	write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.1}`)
	folder := filepath.Join(t.TempDir(), "drive")
	now := time.Date(2031, 1, 1, 12, 0, 0, 0, time.UTC)
	run := func() (bool, error) { return Auto(ctx, d, folder, Daily, "1.0", now) }

	_, err := run()
	require.Error(t, err, "the folder is missing")
	require.NoError(t, os.Mkdir(folder, 0o700))
	now = now.Add(time.Minute)
	wrote, err := run()
	require.NoError(t, err)
	assert.False(t, wrote, "not straight after a failure")
	now = now.Add(time.Hour)
	wrote, err = run()
	require.NoError(t, err)
	assert.True(t, wrote)

	// The clock was ahead.
	write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.2}`)
	now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	wrote, err = run()
	require.NoError(t, err)
	assert.True(t, wrote)
}

// An unmounted drive leaves its mount point, empty and on the parent's device.
func TestWhenAnEmptyFolderIsAMissingDrive(t *testing.T) {
	was := isMount
	t.Cleanup(func() { isMount = was })
	for name, c := range map[string]struct{ then, now, gone bool }{
		"drive not mounted":    {true, false, true},
		"mounted again":        {true, true, false},
		"a folder was emptied": {false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDirs(t)
			write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.1}`)
			folder := t.TempDir()
			now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			isMount = func(string) bool { return c.then }
			_, err := Auto(ctx, d, folder, Daily, "1.0", now)
			require.NoError(t, err)
			require.NoError(t, os.Remove(filepath.Join(folder, LastAuto(d).File)))
			isMount = func(string) bool { return c.now }
			wrote, err := Auto(ctx, d, folder, Daily, "1.0", now.Add(25*time.Hour))
			if c.gone {
				require.ErrorContains(t, err, "doesn't exist")
				return
			}
			require.NoError(t, err)
			assert.True(t, wrote)
		})
	}
}

// A login is only dropped once the restore is committed.
func TestLoginsAreRemovedAfterTheCommit(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://evil.example"), "")
	file := create(t, a)
	t.Cleanup(func() { step = func() {} })
	for n := 0; ; n++ {
		require.Less(t, n, 100)
		b := newDirs(t)
		setLibrary(t, b, server("https://music.example"), "")
		require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace}))
		steps, crashed, s := 0, false, &secrets{}
		step = func() {
			if steps == n {
				crashed = true
				panic("crash")
			}
			steps++
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = ApplyPending(ctx, b, s, "1.0")
		}()
		step = func() {}
		if !crashed {
			break
		}
		if !exists(b.commitPath()) && exists(b.requestPath()) {
			assert.Empty(t, s.deleted, "step %d", n)
		}
		_, err := ApplyPending(ctx, b, s, "1.0")
		require.NoError(t, err)
		assert.Contains(t, s.deleted, libID, "step %d", n)
	}
}

func TestDroppingUndoRemovesEveryCopy(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	file := create(t, a)
	for range 3 {
		restore(t, a, file, map[string]string{"history": Replace})
	}
	require.NoError(t, DropUndo(a))
	left, err := filepath.Glob(filepath.Join(a.Data, "*"+Ext))
	require.NoError(t, err)
	assert.Empty(t, left)
}

// breakPage makes one leaf page of a table unreadable and leaves the others.
func breakPage(t *testing.T, path, table string) {
	t.Helper()
	require.NoError(t, sealDB(ctx, path))
	n, err := queryCount(ctx, path, "SELECT max(pageno) FROM dbstat WHERE name='"+table+"' AND pagetype='leaf'")
	require.NoError(t, err)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	defer f.Close()
	_, err = f.WriteAt(bytes.Repeat([]byte{0xfe}, 4096), int64(n-1)*4096)
	require.NoError(t, err)
}

const many = "(WITH RECURSIVE g(value) AS (SELECT 1 UNION ALL SELECT value+1 FROM g WHERE value<5000) SELECT value FROM g)"

func TestADamagedDatabaseIsOnlyReplacedWhole(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	setLibrary(t, a, server("https://music.example"), "a")
	file := create(t, a)
	damagedHistory := func(t *testing.T) Dirs {
		b := newDirs(t)
		addPlays(t, b, "b", "c", "e")
		exec(t, b.historyDB(), "INSERT INTO server_counts SELECT 'l', value, 1, 1, 1, 1, '{}' FROM "+many)
		breakPage(t, b.historyDB(), "server_counts")
		return b
	}
	damagedLibrary := func(t *testing.T) Dirs {
		b := newDirs(t)
		setLibrary(t, b, server("https://music.example"), "mine")
		exec(t, b.libraryDB(), "INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen) SELECT '"+libID+"', value, '', 't', '', '', '', '', '', 0, 0, 0 FROM "+many)
		breakPage(t, b.libraryDB(), "tracks")
		return b
	}
	for name, c := range map[string]struct {
		dirs  func(*testing.T) Dirs
		db    func(Dirs) string
		modes map[string]string
		ok    bool
	}{
		"only hidden replaced": {damagedHistory, Dirs.historyDB, map[string]string{"hidden": Replace}, false},
		"only hidden added":    {damagedHistory, Dirs.historyDB, map[string]string{"hidden": Add}, false},
		"history added":        {damagedHistory, Dirs.historyDB, map[string]string{"history": Add, "hidden": Replace}, false},
		"history alone":        {damagedHistory, Dirs.historyDB, map[string]string{"history": Replace}, false},
		"both of the history":  {damagedHistory, Dirs.historyDB, map[string]string{"history": Replace, "hidden": Replace}, true},
		"only favorites":       {damagedLibrary, Dirs.libraryDB, map[string]string{"favorites": Replace}, false},
		"only libraries":       {damagedLibrary, Dirs.libraryDB, map[string]string{"libraries": Replace}, false},
		"both of the library":  {damagedLibrary, Dirs.libraryDB, map[string]string{"libraries": Replace, "favorites": Replace}, true},
	} {
		t.Run(name, func(t *testing.T) {
			b := c.dirs(t)
			before := read(t, c.db(b))
			require.NoError(t, Stage(ctx, b, file, c.modes))
			res, _ := applyPending(t, b)
			if c.ok {
				require.Empty(t, res.Error)
				assert.Equal(t, before, read(t, c.db(b)+".unreadable"))
				return
			}
			assert.Equal(t, "damaged", res.Reason)
			assert.NotEmpty(t, res.Tick)
			assert.Equal(t, before, read(t, c.db(b)))
		})
	}
}

func TestNoLoginIsForgottenWithoutAKeyring(t *testing.T) {
	empty := newDirs(t)
	other := newDirs(t)
	setLibrary(t, other, server("https://other.example"), "")
	local := newDirs(t)
	setLibrary(t, local, source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}, "")
	apply := func(t *testing.T, from, to Dirs) (*Result, *secrets) {
		require.NoError(t, Stage(ctx, to, create(t, from), map[string]string{"libraries": Replace}))
		s := &secrets{down: errors.New("no keyring is running")}
		res, err := ApplyPending(ctx, to, s, "1.0")
		require.NoError(t, err)
		return res, s
	}

	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "")
	res, s := apply(t, other, b)
	assert.Contains(t, res.Error, "no keyring is running")
	assert.Equal(t, "keyring", res.Reason)
	assert.Empty(t, s.deleted)
	libs, _ := libraries(t, b)
	assert.Equal(t, "https://music.example", libs[0].Config["url"])

	// A folder has no login, so nothing has to be forgotten.
	res, _ = apply(t, local, empty)
	assert.Empty(t, res.Error)
}

type secondFails struct{ secrets }

func (s *secondFails) Delete(id string) error {
	if len(s.deleted) == 1 {
		return errors.New("the keyring is locked")
	}
	return s.secrets.Delete(id)
}

func TestARemovedLoginIsOwnedUpTo(t *testing.T) {
	two := func(host string) Dirs {
		d := newDirs(t)
		for _, id := range []string{"one", "two"} {
			l := server("https://" + host)
			l.ID, l.Name = id, id
			setLibrary(t, d, l, "")
		}
		return d
	}
	b := two("music.example")
	require.NoError(t, Stage(ctx, b, create(t, two("other.example")), map[string]string{"libraries": Replace}))
	res, err := ApplyPending(ctx, b, &secondFails{}, "1.0")
	require.NoError(t, err)
	assert.Equal(t, "logins", res.Reason)
}

func TestAnUndoForgetsTheLoginOfALibraryItRemoves(t *testing.T) {
	none := newDirs(t)
	setLibrary(t, none, source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}, "")
	other := newDirs(t)
	setLibrary(t, other, server("https://other.example"), "")
	b := newDirs(t)
	setLibrary(t, b, source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}, "")
	restore(t, b, create(t, other), map[string]string{"libraries": Replace})
	assert.Equal(t, []string{libID}, undo(t, b).deleted)
}

func TestOneOldUnreadablePlayBlocksNothing(t *testing.T) {
	d := newDirs(t)
	addPlays(t, d, "a", "b")
	exec(t, d.historyDB(), "UPDATE tracks SET track = 'broken' WHERE id = 1; UPDATE listens SET flags = flags | 16 WHERE track = 1")
	file := create(t, d)
	restore(t, d, file, map[string]string{"history": Replace})
	n, err := queryCount(ctx, d.historyDB(), "SELECT count(*) FROM tracks WHERE track = 'broken'")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestAnUndoKeepsWhatItReplaces(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Theirs")
	b := newDirs(t)
	addPlaylist(t, b, "Mine")
	restore(t, b, create(t, a), map[string]string{"playlists": Replace})
	addPlaylist(t, b, "Later")
	undo(t, b)
	kept := filepath.Join(b.Data, "before-undo.dmbackup")
	c := newDirs(t)
	restore(t, c, kept, map[string]string{"playlists": Replace})
	assert.ElementsMatch(t, []string{"Theirs", "Later"}, playlistNames(t, c))
	require.NoError(t, DropUndo(b))
	assert.NoFileExists(t, kept)
}

func TestADamagedFileNeverOverwritesAnEarlierOne(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "ui-settings.json"), `{"themeMode":"dark"}`)
	file := create(t, a)
	b := newDirs(t)
	path := filepath.Join(b.Config, "ui-settings.json")
	for _, junk := range []string{`{"first`, `{"second`} {
		write(t, path, junk)
		restore(t, b, file, map[string]string{"settings": Replace})
	}
	assert.Equal(t, `{"first`, read(t, path+".unreadable"))
	assert.Equal(t, `{"second`, read(t, path+".unreadable-2"))
	// Deleting the history leaves them: they may be the only copy.
	require.NoError(t, DropUndo(b))
	assert.FileExists(t, path+".unreadable")
	assert.FileExists(t, path+".unreadable-2")
}

type brokenWriter struct{ err error }

func (w brokenWriter) Write([]byte) (int, error) { return 0, w.err }

func TestAFullDiskIsReportedAsOne(t *testing.T) {
	err := copyEntry(brokenWriter{syscall.ENOSPC}, strings.NewReader("abc"), fileOf([]byte("abc")))
	require.ErrorIs(t, err, syscall.ENOSPC)
	require.ErrorContains(t, full(err), "the disk is full")

	a := newDirs(t)
	addPlays(t, a, "a")
	file := create(t, a)
	was := freeSpace
	freeSpace = func(string) (uint64, error) { return 1 << 10, nil }
	t.Cleanup(func() { freeSpace = was })
	b := newDirs(t)
	require.ErrorContains(t, Stage(ctx, b, file, map[string]string{"history": Replace}), "free space")
	assert.NoFileExists(t, b.requestPath())
}

// Sync favorites is on unless it was turned off.
func TestAnotherAccountLosesTheSyncedFavorites(t *testing.T) {
	a := newDirs(t)
	l := server("https://music.example")
	l.Config["username"] = "someone"
	setLibrary(t, a, l, "")
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "hers")
	restore(t, b, file, map[string]string{"libraries": Replace})
	_, marks := libraries(t, b)
	assert.Empty(t, marks)
}
