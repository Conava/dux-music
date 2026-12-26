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

	addPlaylist(t, d, "New")
	daily(t, d, folder, &now, 1)
	assert.NoFileExists(t, withPlaylists)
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
