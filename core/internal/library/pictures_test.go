package library

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestArtistPicturesOfAnExistingDatabase(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	// The schema before the pictures.
	old, err := OpenDB(ctx, path, migrations[:19])
	require.NoError(t, err)
	_, err = old.Exec("INSERT INTO libraries (id, kind, name) VALUES ('yt', 'ytmusic', 'YouTube Music')")
	require.NoError(t, err)
	_, err = old.Exec("INSERT INTO artists (library_id, id, name, cover_id) VALUES ('yt', 'own', 'Own', 'own-cover')")
	require.NoError(t, err)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	require.NoError(t, s.NotePictures(ctx, "yt", map[string]string{"a": "https://x/a", "none": ""}))
	require.NoError(t, s.Close())
	s, err = Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })

	assert.Equal(t, "own-cover", s.ArtistCover(ctx, "yt", "own"), "the rows that were there stay")
	artists, err := s.Artists(ctx, "yt")
	require.NoError(t, err)
	assert.Len(t, artists, 1, "a picture adds no artist to the library")
	for id, want := range map[string]string{"a": "https://x/a", "none": ""} {
		url, ok := s.ArtistPicture(ctx, "yt", id)
		assert.True(t, ok, id)
		assert.Equal(t, want, url, id)
	}

	require.NoError(t, s.RemoveLibrary(ctx, "yt"))
	_, ok := s.ArtistPicture(ctx, "yt", "a")
	assert.False(t, ok, "they go with their library")
}

func TestArtistPicturesAreBoundedAndForgotten(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "yt", Kind: "ytmusic", Name: "YouTube Music"}))
	note := func(pictures map[string]string) {
		require.NoError(t, s.NotePictures(ctx, "yt", pictures))
	}
	known := func(id string) bool {
		_, ok := s.ArtistPicture(ctx, "yt", id)
		return ok
	}
	age := func(id string, by time.Duration) {
		_, err := s.db.Exec("UPDATE artist_pictures SET at = at - ? WHERE id = ?", int64(by.Seconds()), id)
		require.NoError(t, err)
	}

	note(map[string]string{"none": "", "old": "https://x/old"})
	age("none", 6*24*time.Hour)
	age("old", 8*24*time.Hour)
	assert.True(t, known("none"))
	age("none", 2*24*time.Hour)
	assert.False(t, known("none"), "no picture is believed for a week")
	assert.True(t, known("old"), "an address stays")
	note(map[string]string{"none": ""})
	assert.True(t, known("none"), "read again, it counts for another week")

	// An artist seen again counts as new, so the cap drops those not seen.
	note(map[string]string{"daily": "https://x/daily"})
	age("daily", 30*24*time.Hour)
	note(map[string]string{"daily": "https://x/daily"})
	require.NoError(t, s.ForgetPicture(ctx, "yt", "old", "https://x/other"))
	assert.True(t, known("old"), "a newer address than the dead one stays")

	many := map[string]string{}
	for i := range maxArtistPictures - 2 {
		many[fmt.Sprint("n", i)] = "https://x/n"
	}
	note(many)
	assert.False(t, known("old"), "the oldest goes first")
	assert.True(t, known("none"))
	assert.True(t, known("daily"))
	var rows int
	require.NoError(t, s.db.QueryRow("SELECT count(*) FROM artist_pictures").Scan(&rows))
	assert.Equal(t, maxArtistPictures, rows)

	require.NoError(t, s.ForgetPicture(ctx, "yt", "n1", "https://x/n"))
	assert.False(t, known("n1"))

	for _, keepHearts := range []bool{true, false} {
		note(map[string]string{"daily": "https://x/daily"})
		require.NoError(t, s.ClearCatalog(ctx, "yt", keepHearts))
		assert.False(t, known("daily"), "a forgotten catalog takes them, hearts kept: %v", keepHearts)
	}
}

func TestTheManagerHandsItsStoreToSourcesForPictures(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	m := NewManager(s, source.Registry{}, source.Env{})
	t.Cleanup(m.Close)
	assert.Same(t, s, m.env.Pictures)
}
