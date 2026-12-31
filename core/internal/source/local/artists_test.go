package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestLocalArtists(t *testing.T) {
	st := testenv.NewSteps(t)
	ctx := context.Background()
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "Ann/First/1.wav"), tags("One", "Ann", "First", "1"))
	two := tags("Two", "Ann feat. Bob", "First", "2")
	two[taglib.AlbumArtist] = []string{"Ann"}
	two["ARTISTS"] = []string{"Ann", "Bob"}
	two["MUSICBRAINZ_ARTISTID"] = []string{"mb-ann", "mb-bob"}
	writeWAV(t, filepath.Join(root, "Ann/First/2.wav"), two)
	writeWAV(t, filepath.Join(root, "duo.wav"), map[string][]string{taglib.Title: {"T1"}, taglib.Artist: {"Cy & Dee"}, taglib.Album: {"Duo"}})
	require.NoError(t, os.WriteFile(filepath.Join(root, "Ann/folder.jpg"), []byte("jpg"), 0o644))
	// an artist straight under the library folder: the folder above is the library's
	writeWAV(t, filepath.Join(root, "Loose/1.wav"), tags("Three", "Cy", "Loose", "1"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "artist.jpg"), []byte("jpg"), 0o644))
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	st.Step("list tags make artists, names are never split")
	artists, err := s.Artists(ctx)
	require.NoError(st, err)
	byName := map[string]source.Artist{}
	var names []string
	for _, a := range artists {
		byName[a.Name] = a
		names = append(names, a.Name)
	}
	assert.ElementsMatch(st, []string{"Ann", "Bob", "Cy", "Cy & Dee"}, names)
	assert.Equal(st, hashID("cy & dee"), byName["Cy & Dee"].ID, "an unsplit album artist keeps the id it had before artists were indexed")
	assert.Equal(st, 0, byName["Bob"].AlbumCount, "a track artist only")

	st.Step("an artist's albums are the ones they appear on, with the display string kept")
	albums, err := s.Albums(ctx, byName["Bob"].ID)
	require.NoError(st, err)
	require.Len(st, albums, 1)
	assert.Equal(st, []source.ArtistRef{{ID: byName["Ann"].ID, Name: "Ann"}}, albums[0].Artists)
	album, err := s.Album(ctx, albums[0].ID)
	require.NoError(st, err)
	require.Len(st, album.Tracks, 2)
	assert.Equal(st, "Ann feat. Bob", album.Tracks[1].Artist)
	assert.Equal(st, []source.ArtistRef{{ID: byName["Ann"].ID, Name: "Ann"}, {ID: byName["Bob"].ID, Name: "Bob"}}, album.Tracks[1].Artists)

	st.Step("counts and MusicBrainz ids")
	info, err := s.ArtistInfo(ctx, artistID("Bob"))
	require.NoError(st, err)
	assert.Equal(st, "Bob", info.Name)
	assert.Equal(st, 1, info.TrackCount, "a featured artist's tracks")
	assert.Equal(st, "mb-bob", info.MusicBrainzID, "the id at the artist's position")
	info, err = s.ArtistInfo(ctx, artistID("Ann"))
	require.NoError(st, err)
	assert.Equal(st, 2, info.TrackCount)
	assert.Equal(st, 1, info.AlbumCount)

	st.Step("pictures come from the artist's folder, never from the library folder")
	img, err := s.ArtistImage(ctx, artistID("Ann"))
	require.NoError(st, err)
	assert.Equal(st, filepath.Join(root, "Ann/folder.jpg"), img, "folder.jpg in the folder named like the artist")
	_, err = s.ArtistImage(ctx, artistID("Cy"))
	assert.ErrorIs(st, err, source.ErrNotFound)
	_, err = s.ArtistImage(ctx, "nobody")
	assert.Error(st, err)
	_, err = s.ArtistInfo(ctx, "nobody")
	assert.Error(st, err)
}
