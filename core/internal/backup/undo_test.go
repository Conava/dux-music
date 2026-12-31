package backup

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// playlistBackup is a backup of one playlist.
func playlistBackup(t *testing.T, name string) string {
	t.Helper()
	d := newDirs(t)
	addPlaylist(t, d, name)
	return create(t, d)
}

func TestUndoGoesBackOneRestoreAtATime(t *testing.T) {
	st := testenv.NewSteps(t)
	b := newDirs(t)
	addPlaylist(t, b, "Original")
	assert.Zero(t, UndoFrom(b), "nothing to undo yet")

	st.Step("what was replaced comes back, and what wasn't there goes")
	a := newDirs(st.T)
	fill(st.T, a)
	restore(st.T, b, create(st.T, a), map[string]string{"playlists": Replace, "settings": Replace})
	require.Equal(st, []string{"Mine"}, playlistNames(st.T, b))
	undo(st.T, b)
	assert.Equal(st, []string{"Original"}, playlistNames(st.T, b))
	assert.NoFileExists(st, filepath.Join(b.Config, "settings.json"))

	st.Step("the window tells of a restore once")
	require.False(st, LastResult(b).Seen)
	require.NoError(st, MarkSeen(b))
	require.NoError(st, MarkSeen(b))
	assert.True(st, LastResult(b).Seen)

	st.Step("replacing with a backup of nothing can be undone")
	addPlays(st.T, b, "x")
	nothing := create(st.T, newDirs(st.T))
	restore(st.T, b, nothing, map[string]string{"playlists": Replace, "history": Replace})
	assert.Empty(st, playlistNames(st.T, b))
	assert.NoFileExists(st, b.historyDB())
	assert.Positive(st, UndoFrom(b))
	undo(st.T, b)
	assert.Equal(st, []string{"Original"}, playlistNames(st.T, b))
	assert.Equal(st, 1, plays(st.T, b))

	st.Step("three restores can be undone")
	one := playlistBackup(st.T, "One")
	for i, file := range []string{playlistBackup(st.T, "Zero"), one, one, playlistBackup(st.T, "Two")} {
		assert.Equal(st, i == 3, DropsFrom(b) != 0, "the next restore deletes a copy once three are there")
		restore(st.T, b, file, map[string]string{"playlists": Replace})
	}
	for _, want := range []string{"One", "One", "Zero"} {
		require.True(st, CanUndo(b))
		undo(st.T, b)
		assert.Equal(st, []string{want}, playlistNames(st.T, b))
	}
	assert.False(st, CanUndo(b), "three copies are kept")

	st.Step("the same backup twice")
	c := newDirs(st.T)
	addPlaylist(st.T, c, "Original")
	restore(st.T, c, one, map[string]string{"playlists": Replace})
	restore(st.T, c, one, map[string]string{"playlists": Replace})
	undo(st.T, c)
	undo(st.T, c)
	assert.Equal(st, []string{"Original"}, playlistNames(st.T, c))
}

func TestWhatAnUndoReplacedIsKept(t *testing.T) {
	b := newDirs(t)
	addPlaylist(t, b, "R0")
	for _, name := range []string{"R1", "R2", "R3"} {
		restore(t, b, playlistBackup(t, name), map[string]string{"playlists": Replace})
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

	// Deleting the history removes every copy.
	restore(t, b, playlistBackup(t, "R4"), map[string]string{"playlists": Replace})
	require.NoError(t, DropUndo(b))
	left, err := filepath.Glob(filepath.Join(b.Data, "*"+Ext))
	require.NoError(t, err)
	assert.Empty(t, left)

	// Damaged files of other data may be the only copy.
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

func TestUnreadableFilesAreNeverLost(t *testing.T) {
	st := testenv.NewSteps(t)
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5}`)
	write(t, filepath.Join(a.Config, "ui-settings.json"), `{"themeMode":"da`)
	write(t, filepath.Join(a.State, "ui-state.json"), `{"hid`)
	partial := filepath.Join(t.TempDir(), "x.dmbackup")
	m, err := Create(ctx, a, partial, "1.0")
	require.NoError(t, err)

	st.Step("a file the backup couldn't read is named and not deleted by a restore")
	assert.ElementsMatch(st, []string{"settings/ui-settings.json", "hidden/hidden.json"}, m.LeftOut)
	b := newDirs(st.T)
	path := filepath.Join(b.Config, "ui-settings.json")
	write(st.T, path, `{"themeMode":"light"}`)
	write(st.T, filepath.Join(b.State, "ui-state.json"), `{"hiddenItems":[{"library":"l","id":"z"}]}`)
	restore(st.T, b, partial, map[string]string{"settings": Replace, "hidden": Replace})
	assert.JSONEq(st, `{"themeMode":"light"}`, read(st.T, path))
	assert.Contains(st, read(st.T, filepath.Join(b.State, "ui-state.json")), `"z"`)

	st.Step("what this device can't read is kept beside what is merged into it")
	d := newDirs(st.T)
	setLibrary(st.T, d, server("https://music.example"), "a")
	write(st.T, filepath.Join(d.Config, "scrobble.json"), `{"listenbrainzHearts":true}`)
	write(st.T, filepath.Join(d.State, "scrobble-queue.json"), `{"version":1,"items":[{"target":"lastfm","id":"1"}]}`)
	all := create(st.T, d)
	e := newDirs(st.T)
	broken := []string{filepath.Join(e.Config, "scrobble.json"), filepath.Join(e.State, "scrobble-queue.json"), e.pendingPath()}
	for _, p := range broken {
		write(st.T, p, `{"broken`)
	}
	st.Step("and the backup can still be looked at")
	damaged := newDirs(st.T)
	for _, p := range []string{"cache.json", "save-rules.json", "scrobble.json", "settings.json"} {
		write(st.T, filepath.Join(damaged.Config, p), `{"broken`)
	}
	for _, p := range []string{"ui-state.json", "scrobble-queue.json"} {
		write(st.T, filepath.Join(damaged.State, p), `{"broken`)
	}
	for _, p := range []string{damaged.pendingPath(), damaged.historyDB(), damaged.libraryDB(), damaged.playlistsDB()} {
		write(st.T, p, strings.Repeat("broken ", 100))
	}
	assert.Positive(st, inspect(st.T, damaged, all)["libraries"].Count)

	restore(st.T, e, all, map[string]string{"settings": Replace, "scrobbles": Add, "libraries": Replace, "favorites": Add})
	for _, p := range broken {
		assert.Equal(st, `{"broken`, read(st.T, p+".unreadable"), filepath.Base(p))
	}

	st.Step("what this device can't read is kept beside the restored file, one copy after the other")
	c := newDirs(st.T)
	write(st.T, filepath.Join(c.Config, "ui-settings.json"), `{"themeMode":"dark"}`)
	good := create(st.T, c)
	for _, junk := range []string{`{"first`, `{"second`} {
		write(st.T, path, junk)
		restore(st.T, b, good, map[string]string{"settings": Replace})
		assert.JSONEq(st, `{"themeMode":"dark"}`, read(st.T, path))
	}
	assert.Equal(st, `{"first`, read(st.T, path+".unreadable"))
	assert.Equal(st, `{"second`, read(st.T, path+".unreadable-2"))

}
