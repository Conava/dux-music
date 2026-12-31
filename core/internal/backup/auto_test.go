package backup

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// daily runs n automatic backups of d, a day apart from *now, each with a
// change.
func daily(t *testing.T, d Dirs, folder string, now *time.Time, n int) {
	t.Helper()
	for range n {
		*now = now.Add(25 * time.Hour)
		write(t, filepath.Join(d.Config, "settings.json"), `{"at":"`+now.String()+`"}`)
		wrote, err := Auto(ctx, d, folder, Daily, "1.0", *now)
		require.NoError(t, err)
		require.True(t, wrote)
	}
}

func TestAutomaticBackups(t *testing.T) {
	st := testenv.NewSteps(t)
	d := newDirs(t)
	fill(t, d)
	folder := t.TempDir()
	// Another install writes to the same folder.
	others := []string{"keep.txt", "dux-music-auto-0a0a0a-20251201-120000.dmbackup", "dux-music-auto-0a0a0a-20251202-120000.dmbackup"}
	for _, n := range others {
		write(t, filepath.Join(folder, n), "mine")
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	run := func() bool {
		wrote, err := Auto(ctx, d, folder, Daily, "1.0", now)
		require.NoError(st, err)
		return wrote
	}

	st.Step("one is written when it is due and something changed")
	assert.True(st, run())
	now = now.Add(time.Hour)
	assert.False(st, run(), "not due yet")
	now = now.Add(24 * time.Hour)
	assert.False(st, run(), "nothing changed")

	st.Step("only this install's oldest go, and what a killed write left a day ago")
	left, young := filepath.Join(folder, tempPrefix+"old"), filepath.Join(folder, tempPrefix+"young")
	write(st.T, left, "x")
	write(st.T, young, "x")
	past := time.Now().Add(-48 * time.Hour)
	require.NoError(st, os.Chtimes(left, past, past))
	daily(st.T, d, folder, &now, keptAuto+2)
	all, err := os.ReadDir(folder)
	require.NoError(st, err)
	assert.Len(st, all, len(others)+keptAuto+1)
	assert.NoFileExists(st, left)
	assert.FileExists(st, young, "another device may be writing it")
	for _, n := range others {
		assert.FileExists(st, filepath.Join(folder, n))
	}

	st.Step("a restore leaves this device's folder and schedule alone")
	a := newDirs(st.T)
	write(st.T, filepath.Join(a.Config, "settings.json"), `{"speed":2,"backupFolder":"/theirs","backupInterval":"daily"}`)
	restore(st.T, d, create(st.T, a), map[string]string{"settings": Replace})
	assert.JSONEq(st, `{"speed":2}`, read(st.T, filepath.Join(d.Config, "settings.json")))
}

func TestTheAutomaticBackupKeepsThePlaylistsThatWentMissing(t *testing.T) {
	t.Run("the last with some stays while the device has none", func(t *testing.T) {
		folder, d := t.TempDir(), newDirs(t)
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		addPlaylist(t, d, "Mine")
		daily(t, d, folder, &now, 2)
		withPlaylists := filepath.Join(folder, LastAuto(d).File)
		require.NoError(t, os.Remove(d.playlistsDB()))

		daily(t, d, folder, &now, keptAuto+2)
		assert.FileExists(t, withPlaylists)
		all, err := os.ReadDir(folder)
		require.NoError(t, err)
		assert.Len(t, all, keptAuto+1, "only that one is kept besides")

		// Long past the month a loss is remembered.
		now = now.Add(60 * 24 * time.Hour)
		daily(t, d, folder, &now, 2)
		assert.FileExists(t, withPlaylists, "the device still has none")
		addPlaylist(t, d, "New")
		daily(t, d, folder, &now, 1)
		assert.NoFileExists(t, withPlaylists)
	})
	t.Run("the ones from before a loss stay a month", func(t *testing.T) {
		folder, d := t.TempDir(), newDirs(t)
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		for _, name := range []string{"One", "Two", "Three"} {
			addPlaylist(t, d, name)
		}
		daily(t, d, folder, &now, 1)
		all := filepath.Join(folder, LastAuto(d).File)

		// A tidy-up, and later the rest goes.
		exec(t, d.playlistsDB(), "DELETE FROM playlists WHERE name = 'One'")
		daily(t, d, folder, &now, 1)
		earlier := filepath.Join(folder, LastAuto(d).File)
		daily(t, d, folder, &now, 1)
		last := filepath.Join(folder, LastAuto(d).File)
		require.NoError(t, os.Remove(d.playlistsDB()))
		// New playlists don't end the wait.
		addPlaylist(t, d, "New")

		daily(t, d, folder, &now, keptAuto+2)
		assert.FileExists(t, last, "the last before the loss")
		assert.FileExists(t, all, "the one with the most")
		assert.NoFileExists(t, earlier)
		entries, err := os.ReadDir(folder)
		require.NoError(t, err)
		assert.Len(t, entries, keptAuto+2)

		now = now.Add(30 * 24 * time.Hour)
		daily(t, d, folder, &now, 1)
		assert.NoFileExists(t, last)
		assert.NoFileExists(t, all)
	})
}

func TestWhenAnAutomaticBackupIsTried(t *testing.T) {
	d := newDirs(t)
	write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.1}`)
	folder := filepath.Join(t.TempDir(), "drive")
	now := time.Date(2031, 1, 1, 12, 0, 0, 0, time.UTC)
	run := func() (bool, error) { return Auto(ctx, d, folder, Daily, "1.0", now) }

	_, err := run()
	require.Error(t, err, "the folder is missing")
	assert.Contains(t, LastAuto(d).Error, "doesn't exist")
	require.NoError(t, os.Mkdir(folder, 0o700))
	now = now.Add(time.Minute)
	wrote, err := run()
	require.NoError(t, err)
	assert.False(t, wrote, "not straight after a failure")
	now = now.Add(time.Hour)
	wrote, err = run()
	require.NoError(t, err)
	assert.True(t, wrote)

	wrote, err = Auto(ctx, d, folder, "", "1.0", now.Add(48*time.Hour))
	require.NoError(t, err)
	assert.False(t, wrote, "off")

	// A state that can't be read doesn't stop the backups.
	write(t, d.autoPath(), "{")
	assert.Empty(t, LastAuto(d))
	now = now.Add(48 * time.Hour)
	wrote, err = run()
	require.NoError(t, err)
	assert.True(t, wrote)

	// The clock was ahead.
	write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.2}`)
	now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	wrote, err = run()
	require.NoError(t, err)
	assert.True(t, wrote)

	t.Run("a folder that can't be written", func(t *testing.T) {
		testenv.NeedsPermissions(t)
		written := LastAuto(d).File
		require.NoError(t, os.Chmod(folder, 0o500))
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		write(t, filepath.Join(d.Config, "settings.json"), `{"speed":1.4}`)
		now = now.Add(48 * time.Hour)
		_, err := run()
		require.Error(t, err)
		assert.NotEmpty(t, LastAuto(d).Error)
		assert.Equal(t, written, LastAuto(d).File, "the last good one is still the last")
		assert.FileExists(t, filepath.Join(folder, written))
		_, err = Create(ctx, d, filepath.Join(folder, written), "1.0")
		require.Error(t, err)
	})

	// An unmounted drive leaves its mount point, empty and on the parent's device.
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

// A link into a drive that is away is not an empty set of playlists, and a
// link to a backup folder is judged by where it leads.
func TestLinks(t *testing.T) {
	for _, path := range []func(Dirs) string{Dirs.playlistsDB, Dirs.historyDB, Dirs.libraryDB} {
		d := newDirs(t)
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "drive", "x.db"), path(d)))
		_, err := Create(ctx, d, filepath.Join(t.TempDir(), "x.dmbackup"), "1.0")
		assert.ErrorContains(t, err, "leads nowhere", filepath.Base(path(d)))
	}
	t.Run("to another file system", func(t *testing.T) {
		target, err := os.MkdirTemp("/dev/shm", "dmusic-test-*")
		if err != nil {
			t.Skip("no second file system")
		}
		t.Cleanup(func() { _ = os.RemoveAll(target) })
		link := filepath.Join(t.TempDir(), "Backups")
		require.NoError(t, os.Symlink(target, link))
		var x, y syscall.Stat_t
		require.NoError(t, syscall.Stat(target, &x))
		require.NoError(t, syscall.Stat("/dev/shm", &y))
		if isMount(filepath.Dir(link)) || x.Dev != y.Dev {
			t.Skip("unexpected mounts")
		}
		assert.False(t, isMount(link), "a plain folder, wherever the link to it is")
	})
}

// Opening a history with auto_vacuum off rewrites it in the background, so the
// copy of one must have it on, or its bytes would differ from run to run. The
// history itself is only read.
func TestTheCopyOfAHistoryIsNotRewrittenWhenOpened(t *testing.T) {
	for _, mode := range []string{"NONE", "INCREMENTAL"} {
		t.Run(mode, func(t *testing.T) {
			d := newDirs(t)
			addPlays(t, d, "a")
			exec(t, d.historyDB(), "PRAGMA journal_mode = DELETE")
			exec(t, d.historyDB(), "PRAGMA auto_vacuum = "+mode+"; VACUUM")
			before := read(t, d.historyDB())
			copied := filepath.Join(t.TempDir(), "history.db")
			require.NoError(t, snapshotHistory(ctx, d.historyDB(), t.TempDir(), copied))
			autoVacuum, err := queryCount(ctx, copied, "PRAGMA auto_vacuum")
			require.NoError(t, err)
			assert.Equal(t, 2, autoVacuum, "incremental, which OpenDB leaves alone")
			assert.True(t, before == read(t, d.historyDB()), "the history was written to")
		})
	}
}
