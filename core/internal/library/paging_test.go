package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// pagingStore holds 40 tracks whose sort keys tie, differ only in case and, for
// the date added, are missing.
func pagingStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "M", Enabled: true}))
	for i := range 40 {
		album := []string{"Ex", "ex", "Why", "why", "Zed"}[i%5]
		_, err := s.db.ExecContext(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id,
			album_artist, track_no, disc_no, year, duration, size, mtime, scan_gen) VALUES ('l', ?, ?, ?, 'a', 'a', ?, ?, ?, ?, ?, ?, 1, 1, 1, 1)`,
			fmt.Sprintf("%02d", (i*17)%40), fmt.Sprintf("/m/%d", i), []string{"Song", "song", "Other"}[i%3], album, album,
			[]string{"Ann", "ann", "Bo"}[i%3], i%2, i%4/3, 1990+i%3)
		require.NoError(t, err)
	}
	for i, album := range []string{"Ex", "ex", "Why"} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO albums (library_id, id, name, artist, artist_id, added) VALUES ('l', ?, ?, '', '', ?)", album, album, 100+i%2)
		require.NoError(t, err)
	}
	return s
}

func pageIDs(t *testing.T, s *Store, sort string, offset, limit int) []string {
	t.Helper()
	p, err := s.TrackPage(context.Background(), "l", source.TrackQuery{Sort: sort, Offset: offset, Limit: limit})
	require.NoError(t, err)
	var ids []string
	for _, tr := range p.Tracks {
		ids = append(ids, tr.ID)
	}
	return ids
}

var pagingSorts = []string{source.SortDefault, source.SortTitle, source.SortAlbum, source.SortYear, source.SortAdded}

// Pages follow the whole list, also after a track went.
func TestPaging(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"pages equal the list", func(t *testing.T) {
			s := pagingStore(t)
			for _, sort := range pagingSorts {
				t.Run("sort "+sort, func(t *testing.T) {
					all := pageIDs(t, s, sort, 0, 0)
					require.Len(t, all, 40)
					for _, size := range []int{1, 3, 7, 40} {
						var got []string
						for offset := 0; offset < 40; offset += size {
							got = append(got, pageIDs(t, s, sort, offset, size)...)
						}
						assert.Equal(t, all, got, "pages of %d", size)
					}
					assert.Equal(t, all[25:30], pageIDs(t, s, sort, 25, 5), "a jump")
				})
			}
		}},
		// A reader goes on after the last track it got, so one removed from an earlier
		// page doesn't make it skip another.
		{"reading on skips nothing", func(t *testing.T) {
			ctx := context.Background()
			for _, sort := range pagingSorts {
				t.Run("sort "+sort, func(t *testing.T) {
					s := pagingStore(t)
					all := pageIDs(t, s, sort, 0, 0)
					require.Equal(t, all[:10], pageIDs(t, s, sort, 0, 10))
					_, err := s.db.ExecContext(ctx, "DELETE FROM tracks WHERE library_id = 'l' AND id = ?", all[2])
					require.NoError(t, err)
					assert.Equal(t, all[10:20], pageIDs(t, s, sort, 10, 10))
				})
			}
		}},
		// Only so many places are kept; a read whose place went still finds it.
		{"a forgotten place is found again", func(t *testing.T) {
			s := pagingStore(t)
			sort := pagingSorts[0]
			all := pageIDs(t, s, sort, 0, 0)
			for offset := 1; offset <= cursorMax+2; offset++ {
				pageIDs(t, s, sort, 0, offset)
			}
			assert.LessOrEqual(t, len(s.cursors.kept), cursorMax)
			assert.Equal(t, all[1:3], pageIDs(t, s, sort, 1, 2))
		}},
		// A remaster is sorted by the year the music first came out.
		{"by year, a remaster sorts by its original", func(t *testing.T) {
			ctx := t.Context()
			s := serverStore(t)
			put(t, s, 1, nil, []source.Album{{ID: "old", Name: "Old", Year: 1990}, {ID: "re", Name: "Re", Year: 2011, OriginalYear: 1970}},
				[]source.Track{{ID: "a", Title: "A", AlbumID: "old", Year: 1990}, {ID: "b", Title: "B", AlbumID: "re", Year: 2011}})
			page, err := s.TrackPage(ctx, "srv", source.TrackQuery{Sort: source.SortYear, Limit: 10})
			require.NoError(t, err)
			assert.Equal(t, []string{"b", "a"}, trackIDsOf(page.Tracks))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
