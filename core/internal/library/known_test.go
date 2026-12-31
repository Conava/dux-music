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

// Hearts switched on in an earlier version, only some of them sent since, are
// the app's until a list has them: none is taken off.
func TestAnUpgradeTakesNoHeartOff(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:19])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, `INSERT INTO libraries (id, kind, name, config) VALUES ('srv', 'subsonic', 'S', '{}');
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1500)
		INSERT INTO marks (library_id, kind, id, favorite, changed_at) SELECT 'srv', 'track', 't' || i, 1, 100 FROM n`)
	require.NoError(t, err)
	require.NoError(t, old.Close())
	store, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{}, source.Env{})
	t.Cleanup(m.Close)
	m.StartCatalogs(ctx, CatalogHooks{Pending: func(_, _, _ string) bool { return false }})
	var sent source.SearchResult
	for i := range 1000 {
		sent.Tracks = append(sent.Tracks, source.Track{ID: fmt.Sprintf("t%d", i+1)})
	}

	for range 2 {
		_, err = store.ApplyFavorites(ctx, "srv", sent, time.Now().Unix()+5, nil, false)
		require.NoError(t, err)
	}

	hearted, err := store.queryStrings(ctx, "SELECT id FROM marks WHERE favorite = 1")
	require.NoError(t, err)
	assert.Len(t, hearted, 1500)
}

// A list that has a heart is the account saying so, whatever is beside it.
func TestAListMakesAHeartKnown(t *testing.T) {
	ctx := t.Context()
	_, store, _ := syncedFollows(t)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "rated", boolPtr(true), new(4)))
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "added", nil, new(3)))
	list := func(ids ...string) {
		var listed source.SearchResult
		for _, id := range ids {
			listed.Tracks = append(listed.Tracks, source.Track{ID: id})
		}
		_, err := store.ApplyFavorites(ctx, "srv", listed, time.Now().Unix()+5, nil, true)
		require.NoError(t, err)
	}

	list("rated", "added")
	list()

	left, err := store.LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.Empty(t, left)
	hearted, err := store.queryStrings(ctx, "SELECT id FROM marks WHERE kind = 'track' AND favorite = 1")
	require.NoError(t, err)
	assert.Empty(t, hearted, "both were taken off elsewhere")
}

// An unfollow holds until the account's list lacks the artist too, so a later
// follow from another device shows.
func TestAnArtistFollowedAgainElsewhereShows(t *testing.T) {
	for name, syncing := range map[string]bool{"seen with the sync on": true, "seen with the sync off": false} {
		t.Run(name, func(t *testing.T) {
			m, store, server := syncedFollows(t)
			m.StartCatalogs(t.Context(), CatalogHooks{})
			if !syncing {
				syncOff(t, m, "srv")
			}
			require.NoError(t, store.SetMark(t.Context(), "srv", source.ItemArtist, "ar", boolPtr(false), nil))
			// An unfollow of this very second is taken for still on its way.
			_, err := store.db.ExecContext(t.Context(), "UPDATE marks SET changed_at = changed_at - 5 WHERE id = 'ar'")
			require.NoError(t, err)
			server.set(func() { server.followed = []string{"bo", "cy"} })
			require.NoError(t, m.RefreshFavorites(t.Context(), "srv"))
			if syncing {
				syncOff(t, m, "srv")
			}

			server.set(func() { server.followed = []string{"ar", "bo", "cy"} })
			require.NoError(t, m.RefreshFavorites(t.Context(), "srv"))

			assert.Equal(t, []string{"ar", "bo", "cy"}, followedIDs(t, m))
		})
	}
}
