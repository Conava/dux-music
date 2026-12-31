package backup

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
)

// inFolders creates each folder and puts the server playlists into it.
func inFolders(t *testing.T, d Dirs, folders map[string][]string) {
	t.Helper()
	s, err := playlists.Open(ctx, d.playlistsDB())
	require.NoError(t, err)
	defer s.Close()
	for name, ids := range folders {
		f, err := s.CreateFolder(ctx, name)
		require.NoError(t, err)
		for _, id := range ids {
			require.NoError(t, s.MovePlaylist(ctx, "srv", id, f.ID))
		}
	}
}

// folders are the folders and the server playlists shown in each.
func folders(t *testing.T, d Dirs) map[string][]string {
	t.Helper()
	s, err := playlists.Open(ctx, d.playlistsDB())
	require.NoError(t, err)
	defer s.Close()
	all, err := s.Folders(ctx)
	require.NoError(t, err)
	out := map[string][]string{}
	for _, f := range all {
		assert.NotContains(t, out, f.Name)
		out[f.Name] = []string{}
		for _, i := range f.Items {
			out[f.Name] = append(out[f.Name], i.ID)
		}
	}
	return out
}

func TestAddingPlaylistsMergesFoldersByName(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Theirs")
	inFolders(t, a, map[string][]string{"ÉTÉ": {"new", "placed", "hidden"}, "Only theirs": {"other"}})
	file := create(t, a)

	b := newDirs(t)
	inFolders(t, b, map[string][]string{"été": {"mine"}, "Elsewhere": {"placed", "hidden"}})
	s, err := playlists.Open(ctx, b.playlistsDB())
	require.NoError(t, err)
	// The library no longer lists it: it keeps its place, unseen.
	_, err = s.PruneFolders(ctx, "srv", []string{"mine", "placed"})
	require.NoError(t, err)
	require.NoError(t, s.Close())

	restore(t, b, file, map[string]string{"playlists": Add})
	restore(t, b, file, map[string]string{"playlists": Add})

	assert.Equal(t, map[string][]string{"été": {"mine", "new"}, "Elsewhere": {"placed"}, "Only theirs": {"other"}}, folders(t, b))

	t.Run("a folder place stays unseen", func(t *testing.T) {
		a := newDirs(t)
		inFolders(t, a, map[string][]string{"Road": {"back", "gone"}})
		s, err := playlists.Open(ctx, a.playlistsDB())
		require.NoError(t, err)
		_, err = s.PruneFolders(ctx, "srv", []string{"back"})
		require.NoError(t, err)
		require.NoError(t, s.Close())
		addPlaylist(t, a, "Theirs")

		b := newDirs(t)
		addPlaylist(t, b, "Mine")
		restore(t, b, create(t, a), map[string]string{"playlists": Add})

		assert.Equal(t, map[string][]string{"Road": {"back"}}, folders(t, b))
		s, err = playlists.Open(ctx, b.playlistsDB())
		require.NoError(t, err)
		defer s.Close()
		_, err = s.PruneFolders(ctx, "srv", []string{"back", "gone"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"Road": {"back", "gone"}}, folders(t, b))
	})
}
