package library

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// Songs stored before they had a date of their own start from their file's; one
// waiting to be reread gets it from that read.
func TestSongDatesStartFromTheFiles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	// the schema before tracks.added
	old, err := OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name) VALUES ('a', 'local', 'a');
		INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, size, mtime, scan_gen)
		VALUES ('a', 'kept', '/kept', 'k', '', '', '', '', '', 1, 5000000000, 0),
			('a', 'waiting', '/waiting', 'w', '', '', '', '', '', 1, 0, 0)`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	added := func(id string) (at int64) {
		require.NoError(t, s.db.QueryRowContext(ctx, "SELECT added FROM tracks WHERE id = ?", id).Scan(&at))
		return at
	}
	assert.EqualValues(t, 5, added("kept"))
	assert.EqualValues(t, 0, added("waiting"))

	b, err := s.Begin(ctx, "a", 1)
	require.NoError(t, err)
	for _, id := range []string{"kept", "waiting"} {
		require.NoError(t, b.PutTrack(ctx, IndexedTrack{Track: source.Track{ID: id, Title: id}, Path: "/" + id, MTime: 9e9}, ""))
	}
	require.NoError(t, b.Commit())
	assert.EqualValues(t, 5, added("kept"))
	assert.EqualValues(t, 9, added("waiting"))
}
