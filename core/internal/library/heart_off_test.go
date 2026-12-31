package library

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The offline cache lets a favorite's copy go when its heart was taken off,
// so only that may count, never a rating of an item without a heart.
func TestOnlyAHeartTakenOffIsUnfavorited(t *testing.T) {
	ctx := context.Background()
	on, off := true, false
	four, none := 4, 0
	set := func(kind string, favorite *bool, rating *int) func(t *testing.T, s *Store) {
		return func(t *testing.T, s *Store) {
			id := map[string]string{source.ItemTrack: "t1", source.ItemAlbum: "al1"}[kind]
			require.NoError(t, s.SetMark(ctx, "srv", kind, id, favorite, rating))
		}
	}
	walk := func(leave, favorite bool, rating int) func(t *testing.T, s *Store) {
		return func(t *testing.T, s *Store) {
			b := s.BeginCatalog("srv", 1, 1<<40)
			if leave {
				b.LeaveFavorites()
			}
			require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "t1", AlbumID: "al1", Title: "One", Favorite: favorite, Rating: rating}, false))
			require.NoError(t, b.Commit())
		}
	}
	listed := func(ids ...string) func(t *testing.T, s *Store) {
		return func(t *testing.T, s *Store) {
			var res source.SearchResult
			for _, id := range ids {
				res.Tracks = append(res.Tracks, source.Track{ID: id})
			}
			_, err := s.ApplyFavorites(ctx, "srv", res, 1<<40, nil, true)
			require.NoError(t, err)
		}
	}
	clearAll := func(t *testing.T, s *Store) {
		_, err := s.ClearFavorites(ctx, "srv", false)
		require.NoError(t, err)
	}
	track, album := source.ItemTrack, source.ItemAlbum
	type steps = []func(t *testing.T, s *Store)
	for name, tt := range map[string]struct {
		steps steps
		gone  bool
	}{
		"no mark":                            {nil, false},
		"rated here":                         {steps{set(track, nil, &four)}, false},
		"rated and unrated here":             {steps{set(track, nil, &four), set(track, nil, &none)}, false},
		"album rated here":                   {steps{set(album, nil, &four)}, false},
		"rated by a sync":                    {steps{walk(false, false, 4)}, false},
		"rated by a sync that leaves hearts": {steps{walk(true, false, 4)}, false},
		"rated and unrated by a sync":        {steps{walk(false, false, 4), walk(false, false, 0)}, false},
		"taken off here, never seen before":  {steps{set(track, &off, nil)}, true},
		"taken off here, then rated":         {steps{set(track, &on, nil), set(track, &off, nil), set(track, nil, &four)}, true},
		"album's taken off here":             {steps{set(album, &off, nil)}, true},
		"taken off, then on again":           {steps{set(track, &off, nil), set(track, &on, nil)}, false},
		"taken off by a sync":                {steps{walk(false, true, 0), walk(false, false, 0)}, true},
		"taken off by a sync that rates it":  {steps{walk(false, true, 0), walk(false, false, 4)}, true},
		"kept by a sync that leaves hearts":  {steps{walk(false, true, 0), walk(true, false, 4)}, false},
		"taken off by a believed list":       {steps{set(track, &on, nil), set(track, nil, &four), walk(false, true, 4), listed()}, true},
		"cleared":                            {steps{set(track, &on, &four), walk(false, true, 4), clearAll}, true},
		"rated, then every favorite cleared": {steps{set(track, nil, &four), clearAll}, false},
		"rated in a database an older one made": {steps{func(t *testing.T, s *Store) {
			_, err := s.db.ExecContext(ctx, "INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at) VALUES ('srv', 'track', 't1', 0, 4, 1)")
			require.NoError(t, err)
		}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { s.Close() })
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "srv", Kind: "subsonic", Name: "Server"}))
			for _, step := range tt.steps {
				step(t, s)
			}

			got, err := s.Unfavorited(ctx, "srv", map[string]string{"t1": "al1"})

			require.NoError(t, err)
			if tt.gone {
				assert.Equal(t, []string{"t1"}, got)
			} else {
				assert.Empty(t, got)
			}
		})
	}
}
