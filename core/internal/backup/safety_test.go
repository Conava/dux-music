package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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
	addPlaylist(t, a, "Mine")
	hideArtist(t, a, "X")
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
	t.Run("the daemon is told of a damaged library", func(t *testing.T) {
		require.NoError(t, LibraryDamage(ctx, a))
		assert.True(t, Corrupt(LibraryDamage(ctx, damagedLibrary(t))))
		// What couldn't be looked at is not damage: it would be set aside.
		gone, cancel := context.WithCancel(ctx)
		cancel()
		assert.False(t, Corrupt(LibraryDamage(gone, a)))
		_, err := Create(gone, a, filepath.Join(t.TempDir(), "x"+Ext), "1.0")
		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), "can't be read")
	})
	t.Run("files that are no database are set aside", func(t *testing.T) {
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
	})
	// The copy for Undo holds only the parts of its restore, which can't
	// replace a damaged database that holds more.
	for name, c := range map[string]struct {
		part, table string
		db          func(Dirs) string
	}{
		"an undo of part of the history": {"hidden", "server_counts", Dirs.historyDB},
		"an undo of part of the library": {"favorites", "tracks", Dirs.libraryDB},
	} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			addPlays(t, b, "b")
			setLibrary(t, b, server("https://music.example"), "mine")
			restore(t, b, file, map[string]string{c.part: Replace})
			breakPage(t, c.db(b), c.table)
			before := read(t, c.db(b))

			require.NoError(t, StageUndo(ctx, b))
			res, _ := applyPending(t, b)

			assert.Equal(t, "damaged", res.Reason)
			assert.Empty(t, res.Tick, "nothing to tick helps")
			assert.Contains(t, res.Error, "full backup")
			assert.Equal(t, before, read(t, c.db(b)))
		})
	}
}

// Data here that can't be read is named, for the window to say which.
func TestDataThatCantBeReadIsNamed(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Theirs")
	addPlays(t, a, "a")
	file := create(t, a)
	for name, spoil := range map[string]func(Dirs){
		"a wrong value":  func(d Dirs) { exec(t, d.playlistsDB(), "UPDATE playlists SET created = 'x'") },
		"an extra table": func(d Dirs) { exec(t, d.playlistsDB(), "CREATE TABLE extra (x)") },
		"a damaged page": func(d Dirs) { breakPage(t, d.playlistsDB(), "item_artists") },
	} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			addPlaylist(t, b, "Mine")
			spoil(b)
			// What can't be restored isn't reported as backed up.
			out := filepath.Join(t.TempDir(), "x"+Ext)
			write(t, out, "the last good one")
			_, err := Create(ctx, b, out, "1.0")
			require.ErrorContains(t, err, "playlists on this device can't be read")
			assert.Equal(t, "the last good one", read(t, out))
			if name == "a damaged page" {
				return
			}
			require.NoError(t, Stage(ctx, b, file, map[string]string{"playlists": Replace}))
			res, _ := applyPending(t, b)
			assert.Equal(t, "unreadable", res.Reason)
			assert.Equal(t, []string{"playlists"}, res.Tick)
		})
	}
	t.Run("every damaged database", func(t *testing.T) {
		b := newDirs(t)
		addPlays(t, b, "b")
		addPlaylist(t, b, "Mine")
		breakPage(t, b.historyDB(), "server_counts")
		breakPage(t, b.playlistsDB(), "item_artists")
		require.NoError(t, Stage(ctx, b, file, map[string]string{"settings": Replace, "history": Add, "playlists": Add}))
		res, _ := applyPending(t, b)
		assert.Contains(t, res.Error, "playlists.db")
		assert.Contains(t, res.Error, "history.db")
		assert.Equal(t, []string{"playlists", "history", "hidden"}, res.Tick)
	})
	t.Run("a database that can't be copied for Undo isn't replaced", func(t *testing.T) {
		b := newDirs(t)
		addPlays(t, b, "b", "c")
		exec(t, b.historyDB(), "PRAGMA user_version = 99")
		require.NoError(t, Stage(ctx, b, file, map[string]string{"history": Replace}))
		res, _ := applyPending(t, b)
		assert.NotEmpty(t, res.Error)
		assert.Equal(t, 2, plays(t, b))
		assert.False(t, CanUndo(b))
	})
}

type lockedKeyring struct{}

func (lockedKeyring) Check() error        { return nil }
func (lockedKeyring) Delete(string) error { return errors.New("the keyring is locked") }

// A locked password manager hides its entries, so removing one finds none and
// reports success.
type lockingSecrets struct {
	secrets
	checks int
}

func (s *lockingSecrets) Check() error {
	if s.checks++; s.checks > 2 {
		return syscall.EACCES
	}
	return nil
}

type secondFails struct{ secrets }

func (s *secondFails) Delete(id string) error {
	if len(s.deleted) == 1 {
		return errors.New("the keyring is locked")
	}
	return s.secrets.Delete(id)
}

func TestARestoreThatCantBeDoneChangesNothing(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://evil.example"), "")
	addPlaylist(t, a, "Mine")
	addPlays(t, a, "a")
	write(t, filepath.Join(a.Config, "cache.json"), `{"limitBytes":5}`)
	file := create(t, a)
	for _, c := range []struct {
		name          string
		before, after func(Dirs) error // around Stage
		keys          Secrets
		want, reason  string
	}{
		{name: "a folder where a file goes", want: "is a directory",
			before: func(d Dirs) error { return os.MkdirAll(filepath.Join(d.Config, "cache.json", "x"), 0o700) }},
		{name: "a login that can't be removed", keys: lockedKeyring{}, want: "keyring is locked"},
		{name: "no keyring", keys: &secrets{down: errors.New("no keyring is running")}, want: "no keyring is running", reason: "keyring"},
		{name: "a keyring locked while logins are removed", keys: &lockingSecrets{}, reason: "logins"},
		// A staged file that a power cut lost or emptied isn't "the backup has none".
		{name: "the unpacked files gone", after: func(d Dirs) error { return os.RemoveAll(d.unpacked()) }},
		{name: "an unpacked database empty", after: func(d Dirs) error {
			return os.Truncate(filepath.Join(d.unpacked(), "history/history.db"), 0)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			setLibrary(t, b, server("https://music.example"), "")
			addPlaylist(t, b, "Theirs")
			addPlays(t, b, "b", "c")
			if c.before != nil {
				require.NoError(t, c.before(b))
			}
			require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace, "playlists": Replace, "rules": Replace, "history": Replace}))
			if c.after != nil {
				require.NoError(t, c.after(b))
			}
			keys := c.keys
			if keys == nil {
				keys = &secrets{}
			}
			res, err := ApplyPending(ctx, b, keys, "1.0")
			require.NoError(t, err)
			require.NotEmpty(t, res.Error)
			assert.Contains(t, res.Error, c.want)
			if c.reason != "" {
				assert.Equal(t, c.reason, res.Reason)
			}
			assert.Equal(t, res.Error, LastResult(b).Error)
			assert.Equal(t, []string{"Theirs"}, playlistNames(t, b))
			assert.Equal(t, 2, plays(t, b))
			libs, _ := libraries(t, b)
			require.Len(t, libs, 1)
			assert.Equal(t, "https://music.example", libs[0].Config["url"])
			assert.False(t, CanUndo(b))
			for _, dir := range []string{b.Config, b.Data, b.State} {
				left, err := filepath.Glob(filepath.Join(dir, "*"+staged))
				require.NoError(t, err)
				assert.Empty(t, left)
			}
			res, err = ApplyPending(ctx, b, &secrets{}, "1.0")
			require.NoError(t, err)
			assert.Nil(t, res, "not tried again")
		})
	}
	t.Run("a removed login is owned up to", func(t *testing.T) {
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
	})
	t.Run("a committed restore that can't finish is finished at a later start", func(t *testing.T) {
		testenv.NeedsPermissions(t)
		b := newDirs(t)
		addPlaylist(t, b, "Theirs")
		write(t, filepath.Join(b.Config, "cache.json"), `{"limitBytes":1}`)
		require.NoError(t, Stage(ctx, b, file, map[string]string{"playlists": Replace, "rules": Replace}))
		t.Cleanup(func() { step = func() {}; _ = os.Chmod(b.Config, 0o700) })
		step = func() {
			if exists(b.commitPath()) {
				require.NoError(t, os.Chmod(b.Config, 0o500))
			}
		}
		_, err := ApplyPending(ctx, b, &secrets{}, "1.0")
		require.ErrorContains(t, err, "finish the restore")
		step = func() {}
		require.ErrorContains(t, Stage(ctx, b, file, map[string]string{"playlists": Replace}), "unfinished")
		require.NoError(t, os.Chmod(b.Config, 0o700))
		res, err := ApplyPending(ctx, b, &secrets{}, "1.0")
		require.NoError(t, err)
		require.Empty(t, res.Error)
		assert.Equal(t, []string{"Mine"}, playlistNames(t, b))
		assert.JSONEq(t, `{"limitBytes":5}`, read(t, filepath.Join(b.Config, "cache.json")))
	})
	t.Run("a keyring gone by the start that finishes it", func(t *testing.T) {
		b := newDirs(t)
		setLibrary(t, b, server("https://music.example"), "")
		require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace}))
		t.Cleanup(func() { step = func() {} })
		step = func() {
			if exists(b.commitPath()) {
				panic("crash")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = ApplyPending(ctx, b, &secrets{}, "1.0")
		}()
		step = func() {}
		require.FileExists(t, b.commitPath())
		s := &secrets{down: errors.New("no keyring is running")}
		res, err := ApplyPending(ctx, b, s, "1.0")
		require.NoError(t, err)
		assert.Equal(t, "keyring", res.Reason)
		assert.Empty(t, s.deleted)
		libs, _ := libraries(t, b)
		assert.Equal(t, "https://music.example", libs[0].Config["url"])
	})
	// A folder has no login, so nothing has to be forgotten.
	t.Run("a folder needs no keyring", func(t *testing.T) {
		local := newDirs(t)
		setLibrary(t, local, source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}, "")
		b := newDirs(t)
		require.NoError(t, Stage(ctx, b, create(t, local), map[string]string{"libraries": Replace}))
		res, err := ApplyPending(ctx, b, &secrets{down: errors.New("no keyring is running")}, "1.0")
		require.NoError(t, err)
		assert.Empty(t, res.Error)
	})
}

type brokenWriter struct{ err error }

func (w brokenWriter) Write([]byte) (int, error) { return 0, w.err }

func TestRoomOnTheDisk(t *testing.T) {
	err := copyEntry(brokenWriter{syscall.ENOSPC}, strings.NewReader("abc"), fileOf([]byte("abc")))
	require.ErrorIs(t, err, syscall.ENOSPC)
	require.ErrorContains(t, full(err), "the disk is full")
	require.ErrorIs(t, full(err), syscall.ENOSPC)

	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5}`)
	addPlays(t, a, "a")
	file := create(t, a)
	was := freeSpace
	t.Cleanup(func() { freeSpace = was })
	b := newDirs(t)

	freeSpace = func(string) (uint64, error) { return 1 << 10, nil }
	require.ErrorContains(t, Stage(ctx, b, file, map[string]string{"history": Replace}), "free space")
	assert.NoFileExists(t, b.requestPath())

	// Only the databases being restored are copied for Undo.
	require.NoError(t, os.WriteFile(b.libraryDB(), nil, 0o600))
	require.NoError(t, os.Truncate(b.libraryDB(), 400<<20))
	freeSpace = func(string) (uint64, error) { return 1 << 30, nil }
	require.NoError(t, Stage(ctx, b, file, map[string]string{"settings": Replace}))
	require.ErrorContains(t, Stage(ctx, b, file, map[string]string{"libraries": Replace, "history": Replace}), "free space")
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
		{"another host", func(l *source.Library) { l.Config["url"] = "https://evil.example" }, true},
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
			if c.forget {
				assert.Equal(t, []string{libID}, s.deleted)
			} else {
				assert.Empty(t, s.deleted)
			}
			libs, _ := libraries(t, b)
			assert.NotContains(t, libs[0].Config, "secondUrl", "not one this device had")
			assert.NotContains(t, libs[0].Config, "trust", "not one this device had")
		})
	}
}

// A login kept for a library a restore removed must not go where the next
// backup says that library is.
func TestTheLoginOfARemovedLibraryIsForgotten(t *testing.T) {
	folder := source.Library{ID: "loc", Kind: "local", Name: "x", Config: map[string]any{"path": "/m"}}
	empty := newDirs(t)
	setLibrary(t, empty, folder, "")
	without := create(t, empty)
	evil := newDirs(t)
	setLibrary(t, evil, server("https://evil.example"), "")
	with := create(t, evil)
	for _, mode := range []string{Replace, Add} {
		t.Run("before the next backup, "+mode, func(t *testing.T) {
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
	t.Run("by an undo that removes it", func(t *testing.T) {
		b := newDirs(t)
		setLibrary(t, b, folder, "")
		restore(t, b, with, map[string]string{"libraries": Replace})
		assert.Equal(t, []string{libID}, undo(t, b).deleted)
	})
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

// What the old server or account had must not reach the new one.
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
			setLibrary(t, b, server("https://music.example"), "hers")
			exec(t, b.libraryDB(), "INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen) VALUES ('"+libID+"', '42', '', 'Old server song', '', '', '', '', '', 0, 0, 0)")
			write(t, b.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"42","favorite":true}]}`)
			write(t, filepath.Join(b.State, "scrobble-queue.json"), `{"version":1,"items":[{"target":"library","library":"`+libID+`","id":"42"},{"target":"lastfm","library":"`+libID+`","id":"43"}]}`)

			restore(t, b, file, map[string]string{"libraries": Replace})

			n, err := queryCount(ctx, b.libraryDB(), "SELECT count(*) FROM tracks")
			require.NoError(t, err)
			assert.Zero(t, n)
			// Sync favorites is on unless it was turned off.
			_, marks := libraries(t, b)
			assert.Empty(t, marks)
			assert.NoFileExists(t, b.pendingPath())
			queue := read(t, filepath.Join(b.State, "scrobble-queue.json"))
			assert.NotContains(t, queue, `"42"`)
			assert.Contains(t, queue, `"43"`, "an account's plays stay")
			assert.Equal(t, []string{libID}, StaleLibraries(b))
			ClearStale(b)
			ClearStale(b)
			assert.Empty(t, StaleLibraries(b), "the cache is cleared once")
		})
	}
	t.Run("only a library that changed is scanned again", func(t *testing.T) {
		folder := func(path string) source.Library {
			return source.Library{ID: "moved", Kind: "local", Name: "Music", Config: map[string]any{"path": path}}
		}
		a, b := newDirs(t), newDirs(t)
		setLibrary(t, a, server("https://music.example"), "")
		setLibrary(t, a, folder("/new"), "")
		file := create(t, a)
		setLibrary(t, b, server("https://music.example"), "")
		setLibrary(t, b, folder("/old"), "")
		exec(t, b.libraryDB(), "UPDATE libraries SET last_scan = 100")
		restore(t, b, file, map[string]string{"libraries": Replace})
		for id, want := range map[string]int{libID: 1, "moved": 0} {
			n, err := queryCount(ctx, b.libraryDB(), "SELECT count(*) FROM libraries WHERE last_scan = 100 AND id = '"+id+"'")
			require.NoError(t, err)
			assert.Equal(t, want, n, id)
		}
	})
}
