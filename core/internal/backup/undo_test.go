package backup

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The copy for Undo holds only the parts of its restore, which can't replace a
// damaged database that holds more.
func TestAnUndoDoesNotReplaceADamagedDatabaseInPart(t *testing.T) {
	a := newDirs(t)
	hideArtist(t, a, "X")
	setLibrary(t, a, server("https://music.example"), "a")
	file := create(t, a)
	for name, c := range map[string]struct {
		part, table string
		db          func(Dirs) string
	}{
		"history": {"hidden", "server_counts", Dirs.historyDB},
		"library": {"favorites", "tracks", Dirs.libraryDB},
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

func TestEveryDamagedDatabaseIsNamed(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	addPlaylist(t, a, "P")
	file := create(t, a)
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
}

func TestThreeFilesOfWhatAnUndoReplacedAreKept(t *testing.T) {
	backupOf := func(name string) string {
		d := newDirs(t)
		addPlaylist(t, d, name)
		return create(t, d)
	}
	b := newDirs(t)
	addPlaylist(t, b, "R0")
	for _, name := range []string{"R1", "R2", "R3"} {
		restore(t, b, backupOf(name), map[string]string{"playlists": Replace})
	}
	addPlaylist(t, b, "Later")
	for range 3 {
		undo(t, b)
	}
	var held []string
	for _, file := range []string{"before-undo.dmbackup", "before-undo-2.dmbackup", "before-undo-3.dmbackup"} {
		c := newDirs(t)
		restore(t, c, filepath.Join(b.Data, file), map[string]string{"playlists": Replace})
		held = append(held, playlistNames(t, c)...)
	}
	assert.ElementsMatch(t, []string{"R3", "Later", "R2", "R1"}, held)
	require.NoError(t, DropUndo(b))
	left, err := filepath.Glob(filepath.Join(b.Data, "*"+Ext))
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestOnlyTheDatabasesBeingRestoredNeedRoom(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5}`)
	file := create(t, a)
	b := newDirs(t)
	require.NoError(t, os.WriteFile(b.libraryDB(), nil, 0o600))
	require.NoError(t, os.Truncate(b.libraryDB(), 400<<20))
	was := freeSpace
	t.Cleanup(func() { freeSpace = was })
	freeSpace = func(string) (uint64, error) { return 1 << 30, nil }

	require.NoError(t, Stage(ctx, b, file, map[string]string{"settings": Replace}))
	require.ErrorContains(t, Stage(ctx, b, file, replaceAll(t, newDirs(t), file)), "free space")
}

func TestDroppingTheHistoryLeavesOtherDamagedFiles(t *testing.T) {
	d := newDirs(t)
	gone := []string{d.historyDB() + ".unreadable", d.historyDB() + ".unreadable-wal"}
	stays := []string{d.playlistsDB(), d.libraryDB(), d.pendingPath(), filepath.Join(d.Config, "settings.json")}
	for _, path := range stays {
		write(t, path+".unreadable", "x")
	}
	for _, path := range gone {
		write(t, path, "x")
	}
	require.NoError(t, DropUndo(d))
	for _, path := range gone {
		assert.NoFileExists(t, path)
	}
	for _, path := range stays {
		assert.FileExists(t, path+".unreadable")
	}
}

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

func TestAKeyringLockedWhileLoginsAreRemovedStopsTheRestore(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://other.example"), "")
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "")
	require.NoError(t, Stage(ctx, b, create(t, a), map[string]string{"libraries": Replace}))

	res, err := ApplyPending(ctx, b, &lockingSecrets{}, "1.0")
	require.NoError(t, err)

	assert.Equal(t, "logins", res.Reason)
	libs, _ := libraries(t, b)
	assert.Equal(t, "https://music.example", libs[0].Config["url"])
}

func TestAStagedDatabaseIsNotWrittenTo(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://music.example"), "a")
	other := server("https://second.example")
	other.ID = "second"
	setLibrary(t, a, other, "b")
	write(t, a.pendingPath(), `{"version":1,"items":[{"library":"second","kind":"track","id":"42","favorite":true}]}`)
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "mine")
	require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace, "favorites": Replace}))
	var first []byte
	var changed bool
	t.Cleanup(func() { step = func() {} })
	step = func() {
		data, err := os.ReadFile(b.libraryDB() + staged)
		switch {
		case err != nil:
		case first == nil:
			first = data
		case string(first) != string(data):
			changed = true
		}
	}
	res, _ := applyPending(t, b)
	require.Empty(t, res.Error)
	require.NotNil(t, first)
	assert.False(t, changed)
}

func TestALinkToABackupFolderIsFollowedForTheMountPoint(t *testing.T) {
	target, err := os.MkdirTemp("/dev/shm", "dmusic-test-*")
	if err != nil {
		t.Skip("no second file system")
	}
	t.Cleanup(func() { _ = os.RemoveAll(target) })
	link := filepath.Join(t.TempDir(), "Backups")
	require.NoError(t, os.Symlink(target, link))
	if isMount(filepath.Dir(link)) || !sameDevice(t, target, "/dev/shm") {
		t.Skip("unexpected mounts")
	}
	assert.False(t, isMount(link), "a plain folder, wherever the link to it is")
}

func sameDevice(t *testing.T, a, b string) bool {
	var x, y syscall.Stat_t
	require.NoError(t, syscall.Stat(a, &x))
	require.NoError(t, syscall.Stat(b, &y))
	return x.Dev == y.Dev
}

// Data here that can't go into a backup is named, for the window to say which.
func TestARefusalNamesTheDataThatCantBeRead(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Theirs")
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
			_, err := Create(ctx, b, filepath.Join(t.TempDir(), "x"+Ext), "1.0")
			require.ErrorContains(t, err, "playlists on this device can't be read")
			if name == "a damaged page" {
				return
			}
			require.NoError(t, Stage(ctx, b, file, map[string]string{"playlists": Replace}))
			res, _ := applyPending(t, b)
			assert.Equal(t, "unreadable", res.Reason)
			assert.Equal(t, []string{"playlists"}, res.Tick)
		})
	}
}
