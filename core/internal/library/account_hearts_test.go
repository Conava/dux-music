package library

import (
	"database/sql/driver"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A heart leaves the app when the account's list drops it after having it, by
// a walk or by the list of favorites, and not before.
func TestAHeartLeavesOnlyAfterTheAccountHadIt(t *testing.T) {
	ctx := t.Context()
	walkOf := func(t *testing.T, s *Store, favorite bool) {
		b := s.BeginCatalog("srv", 1, 1<<40)
		require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "t1", Favorite: favorite}, false))
		require.NoError(t, b.Commit())
	}
	listOf := func(t *testing.T, s *Store, favorite bool) {
		var res source.SearchResult
		if favorite {
			res.Tracks = []source.Track{{ID: "t1"}}
		}
		_, err := s.ApplyFavorites(ctx, "srv", res, 1<<40, nil, true)
		require.NoError(t, err)
	}
	for name, read := range map[string]func(*testing.T, *Store, bool){"a walk": walkOf, "the favorites": listOf} {
		t.Run(name, func(t *testing.T) {
			s, err := Open(ctx, t.TempDir()+"/library.db")
			require.NoError(t, err)
			t.Cleanup(func() { s.Close() })
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "srv", Kind: "subsonic", Name: "Server"}))
			walkOf(t, s, false)
			on := true
			require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "t1", &on, nil))

			read(t, s, false)
			fav, _ := markOf(t, s, source.ItemTrack, "t1")
			assert.True(t, fav, "never had, so kept")

			read(t, s, true)
			read(t, s, false)
			fav, _ = markOf(t, s, source.ItemTrack, "t1")
			assert.False(t, fav, "had and dropped")
		})
	}
}

// listing runs when the marks are read through the view below.
var listing atomic.Pointer[func()]

func init() {
	sqlite.MustRegisterScalarFunction("test_listing", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		if f := listing.Load(); f != nil {
			(*f)()
		}
		return int64(1), nil
	})
}

// A heart set while Sync favorites is being switched on goes to the account:
// the switch is on before the hearts to send are listed.
func TestTheSwitchIsOnBeforeTheHeartsAreListed(t *testing.T) {
	ctx := t.Context()
	m, store, _, _ := syncedFavorites(t)
	syncOff(t, m, "srv")
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
	for _, q := range []string{"ALTER TABLE marks RENAME TO marks_kept",
		"CREATE VIEW marks AS SELECT * FROM marks_kept WHERE test_listing()"} {
		_, err := store.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	var on []bool
	seen := func() { on = append(on, m.SyncFavorites("srv")) }
	listing.Store(&seen)
	t.Cleanup(func() { listing.Store(nil) })

	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})

	require.NoError(t, err)
	require.NotEmpty(t, on, "the hearts were listed")
	assert.NotContains(t, on, false)
}
