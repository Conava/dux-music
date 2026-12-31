package playlists

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func folders(t testing.TB, s *Store) []string {
	t.Helper()
	list, err := s.Folders(context.Background())
	require.NoError(t, err)
	out := []string{}
	for _, f := range list {
		at := f.Name + ":"
		for _, it := range f.Items {
			at += " " + it.Library + "/" + it.ID
		}
		out = append(out, at)
	}
	return out
}

func TestPlaylistFolders(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	path := filepath.Join(t.TempDir(), "playlists.db")
	store, err := Open(ctx, path)
	require.NoError(s, err)
	local, err := store.Create(ctx, "Mine", []source.Track{tr("l", "a")})
	require.NoError(s, err)

	s.Step("a folder takes local and server playlists, one folder each")
	drive, err := store.CreateFolder(ctx, " Drive ")
	require.NoError(s, err)
	require.NoError(s, store.MovePlaylist(ctx, "", local.ID, drive.ID))
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p1", drive.ID))
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p2", drive.ID))
	work, err := store.CreateFolder(ctx, "Work")
	require.NoError(s, err)
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p2", work.ID))
	assert.Equal(s, []string{"Drive: /" + local.ID + " srv/p1", "Work: srv/p2"}, folders(s, store))

	s.Step("a name in another case is the same folder")
	again, err := store.CreateFolder(ctx, "drive")
	require.NoError(s, err)
	assert.Equal(s, drive.ID, again.ID)
	assert.ErrorIs(s, store.RenameFolder(ctx, work.ID, "DRIVE"), errFolderName)
	require.NoError(s, store.RenameFolder(ctx, work.ID, "WORK"))
	require.Error(s, store.RenameFolder(ctx, work.ID, "  "))
	require.Error(s, store.RenameFolder(ctx, "nope", "Else"))
	require.Error(s, store.MovePlaylist(ctx, "srv", "p1", "nope"))

	s.Step("a read list drops what the server no longer has, an empty one nothing")
	changed, err := store.PruneFolders(ctx, "srv", nil)
	require.NoError(s, err)
	assert.False(s, changed)
	changed, err = store.PruneFolders(ctx, "srv", []string{"p2", "p3"})
	require.NoError(s, err)
	assert.True(s, changed)
	assert.Equal(s, []string{"Drive: /" + local.ID, "WORK: srv/p2"}, folders(s, store))

	s.Step("a playlist that is listed again is back in its folder, as after switching the account back")
	changed, err = store.PruneFolders(ctx, "srv", []string{"other"})
	require.NoError(s, err)
	assert.True(s, changed)
	assert.Equal(s, []string{"Drive: /" + local.ID, "WORK:"}, folders(s, store))
	changed, err = store.PruneFolders(ctx, "srv", []string{"p1", "p2"})
	require.NoError(s, err)
	assert.True(s, changed)
	assert.Equal(s, []string{"Drive: /" + local.ID + " srv/p1", "WORK: srv/p2"}, folders(s, store))
	_, err = store.PruneFolders(ctx, "srv", []string{"p2"})
	require.NoError(s, err)

	s.Step("a deleted playlist leaves its folder, which stays")
	require.NoError(s, store.Delete(ctx, local.ID))
	require.NoError(s, store.Close())
	store, err = Open(ctx, path)
	require.NoError(s, err)
	defer store.Close()
	assert.Equal(s, []string{"Drive:", "WORK: srv/p2"}, folders(s, store))

	s.Step("removing from a folder and deleting it keep the playlists")
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p2", ""))
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p9", work.ID))
	require.NoError(s, store.DeleteFolder(ctx, work.ID))
	require.Error(s, store.DeleteFolder(ctx, work.ID))
	assert.Equal(s, []string{"Drive:"}, folders(s, store))

	s.Step("folders taken over from another store fill those of the same name and move nothing")
	other := testStore(s.T)
	theirs, err := other.CreateFolder(ctx, "DRIVE")
	require.NoError(s, err)
	new, err := other.CreateFolder(ctx, "New")
	require.NoError(s, err)
	require.NoError(s, other.MovePlaylist(ctx, "srv", "p1", theirs.ID))
	require.NoError(s, other.MovePlaylist(ctx, "srv", "p5", new.ID))
	_, err = other.PruneFolders(ctx, "srv", []string{"p1"})
	require.NoError(s, err)
	require.NoError(s, store.MovePlaylist(ctx, "srv", "p7", drive.ID))
	require.NoError(s, other.MovePlaylist(ctx, "srv", "p7", new.ID))
	require.NoError(s, store.AddFolders(ctx, other))
	assert.Equal(s, []string{"Drive: srv/p7", "New:"}, folders(s, store))
	_, err = store.PruneFolders(ctx, "srv", []string{"p1", "p5", "p7"})
	require.NoError(s, err)
	assert.Equal(s, []string{"Drive: srv/p1 srv/p7", "New: srv/p5"}, folders(s, store), "a place not seen yet is taken too")
}
