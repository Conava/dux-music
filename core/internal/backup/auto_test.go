package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestTheLastAutomaticBackupWithPlaylistsStaysWhileTheDeviceHasNone(t *testing.T) {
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

	// The playlists went missing a week ago: new ones don't end the wait.
	addPlaylist(t, d, "New")
	daily(t, d, folder, &now, 1)
	assert.FileExists(t, withPlaylists)
	now = now.Add(30 * 24 * time.Hour)
	daily(t, d, folder, &now, 1)
	assert.NoFileExists(t, withPlaylists)
}

func TestTheAutomaticBackupFromBeforePlaylistsWentMissingStaysAMonth(t *testing.T) {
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
}

// A link into a drive that is away is not an empty set of playlists.
func TestALinkThatLeadsNowhereIsNotAnEmptyList(t *testing.T) {
	for _, path := range []func(Dirs) string{Dirs.playlistsDB, Dirs.historyDB, Dirs.libraryDB} {
		d := newDirs(t)
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "drive", "x.db"), path(d)))
		_, err := Create(ctx, d, filepath.Join(t.TempDir(), "x.dmbackup"), "1.0")
		assert.ErrorContains(t, err, "leads nowhere", filepath.Base(path(d)))
	}
}
