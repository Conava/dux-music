package library

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// rankedInSQL is the order a search is defined by: every row ranked by search_rank, ties by title and id.
func rankedInSQL(t *testing.T, s *Store, query string, limit int) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `SELECT id FROM (SELECT id, title,
		search_rank(?1, title, artist, album, year) AS r FROM tracks WHERE library_id = 'l' LIMIT -1)
		WHERE r >= 0 ORDER BY r DESC, lower(title) COLLATE natural_order, id LIMIT ?2`, query, limit)
	require.NoError(t, err)
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

func trackIDs(t *testing.T, s *Store, query string, limit int) []string {
	t.Helper()
	res, err := s.Search(context.Background(), "l", query, limit)
	require.NoError(t, err)
	ids := []string{}
	for _, tr := range res.Tracks {
		ids = append(ids, tr.ID)
	}
	return ids
}

// The in-memory search rows follow the database and rank as the SQL does.
func TestSearchIndex(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ranks as the SQL does", func(t *testing.T) {
			words := []string{"Amber", "amber", "Émigré", "Café", "Über", "ﬁne", "Track 2", "Track 10", "straße", "ΑΒΓ", "東京", "a_b", "50%", "Rain", "Train", " Lead "}
			var songs []song
			for i := range 400 {
				at := func(n int) string { return words[(i*n+i/len(words))%len(words)] }
				songs = append(songs, song{title: at(1) + " " + at(3), artist: at(5), album: at(7) + " " + at(11)})
			}
			s := searchStore(t, songs)
			_, err := s.db.ExecContext(context.Background(), "UPDATE tracks SET year = 1970 + rowid % 5")
			require.NoError(t, err)
			for _, query := range []string{"a", "e", "am", "amber", "AMBER cafe", "emigre", "über", "fine", "ain", "rain", "track 1", "1972", "amber 1971", "a_b", "%", "straße", "γ", "京", "  lead", "nothing", ""} {
				for _, limit := range []int{1, 7, 1000} {
					t.Run(fmt.Sprintf("%q limit %d", query, limit), func(t *testing.T) {
						assert.Equal(t, rankedInSQL(t, s, query, limit), trackIDs(t, s, query, limit))
					})
				}
			}
		}},
		{"sees changes", func(t *testing.T) {
			ctx := context.Background()
			s := searchStore(t, []song{{title: "Amber", artist: "A", album: "X"}})
			require.Equal(t, []string{"0"}, trackIDs(t, s, "amber", 10))

			_, err := s.db.ExecContext(ctx, "UPDATE tracks SET title = 'Coral'")
			require.NoError(t, err)
			assert.Empty(t, trackIDs(t, s, "amber", 10))
			assert.Equal(t, []string{"0"}, trackIDs(t, s, "coral", 10))

			b, err := s.Begin(ctx, "l", 2)
			require.NoError(t, err)
			tr := IndexedTrack{Path: "/m/new.flac"}
			tr.Library, tr.ID, tr.Title, tr.AlbumID, tr.ArtistID = "l", "new", "Coral Two", "al", "ar"
			require.NoError(t, b.PutTrack(ctx, tr, ""))
			require.NoError(t, b.Commit())
			b.Abort()
			assert.Equal(t, []string{"0", "new"}, trackIDs(t, s, "coral", 10))

			require.NoError(t, s.RemoveLibrary(ctx, "l"))
			res, err := s.Search(ctx, "l", "coral", 10)
			require.NoError(t, err)
			assert.Equal(t, source.SearchResult{Tracks: []source.Track{}, Albums: []source.Album{}, Artists: []source.Artist{}}, res)
		}},
		// Measuring loudness writes a row every few seconds for days in a new library; the search keeps its rows through it.
		{"keeps its rows through other writes", func(t *testing.T) {
			ctx := context.Background()
			s := searchStore(t, []song{{title: "Amber", artist: "A", album: "X"}})
			before, err := s.searchRows(ctx, "l")
			require.NoError(t, err)
			require.NoError(t, s.SetMeasured(ctx, "l", "0", nil))
			_, err = s.db.ExecContext(ctx, "UPDATE tracks SET title = title, scan_gen = scan_gen + 1")
			require.NoError(t, err)
			after, err := s.searchRows(ctx, "l")
			require.NoError(t, err)
			assert.Same(t, &before[0], &after[0])
		}},
		// The rows are dropped when search goes unused.
		{"dropped rows are read again", func(t *testing.T) {
			s := searchStore(t, []song{{title: "Amber", artist: "A", album: "X"}})
			require.Equal(t, []string{"0"}, trackIDs(t, s, "amber", 10))
			s.index.release()
			assert.Equal(t, []string{"0"}, trackIDs(t, s, "amber", 10))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
