package playlists

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func addedAt(t require.TestingT, svc *Service, id string) (ids []string, at []int64) {
	p, err := svc.Get(context.Background(), id)
	require.NoError(t, err)
	for _, x := range p.Tracks {
		ids, at = append(ids, x.ID), append(at, x.PlaylistAddedAt)
	}
	return ids, at
}

// Each item keeps the day it was added through every edit, also where the
// playlist holds a song twice.
func TestItemsKeepWhenTheyWereAdded(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	svc, _ := knownRig(st.T)
	refs := func(ids ...string) (out []source.Ref) {
		for _, id := range ids {
			out = append(out, source.Ref{Library: "a", ID: id})
		}
		return out
	}
	want := func(id string, ids []string, at []int64) {
		gotIDs, gotAt := addedAt(st, svc, id)
		assert.Equal(st, ids, gotIDs)
		assert.Equal(st, at, gotAt)
	}
	set := func(id string, at ...int64) {
		for pos, v := range at {
			_, err := svc.Store.db.ExecContext(ctx, "UPDATE items SET added = ? WHERE playlist_id = ? AND pos = ?", v, id, pos)
			require.NoError(st, err)
		}
	}

	// an indexed song is read fresh from the index, with the item's date
	index(st.T, svc.Libraries.Store(), "a", source.Track{ID: "y", Title: "Indexed"})

	st.Step("new items are dated as they come in")
	before := time.Now().Unix()
	p, err := svc.Create(ctx, "p", refs("x", "y", "x"), "")
	require.NoError(st, err)
	for _, x := range p.Tracks {
		assert.GreaterOrEqual(st, x.PlaylistAddedAt, before)
	}
	set(p.ID, 10, 20, 30)

	st.Step("a reorder and a rename")
	require.NoError(st, svc.Move(ctx, p.ID, 2, 0))
	require.NoError(st, svc.Rename(ctx, p.ID, "q"))
	want(p.ID, []string{"x", "x", "y"}, []int64{30, 10, 20})

	st.Step("a removal and taking it back")
	require.NoError(st, svc.Remove(ctx, p.ID, []int{1, 2}))
	want(p.ID, []string{"x"}, []int64{30})
	require.NoError(st, svc.Add(ctx, p.ID, refs("x"), 1, ipc.EditUndo, ""))
	require.NoError(st, svc.Add(ctx, p.ID, refs("y"), 2, ipc.EditUndo, ""))
	want(p.ID, []string{"x", "x", "y"}, []int64{30, 10, 20})

	st.Step("an add by hand is new, also of a song removed before")
	require.NoError(st, svc.Remove(ctx, p.ID, []int{2}))
	require.NoError(st, svc.Add(ctx, p.ID, refs("y"), -1, "", ""))
	_, at := addedAt(st, svc, p.ID)
	assert.GreaterOrEqual(st, at[2], before)

	st.Step("a copy is a new playlist")
	set(p.ID, 30, 10, 40)
	d, err := svc.Duplicate(ctx, "", p.ID, "copy")
	require.NoError(st, err)
	for _, x := range d.Tracks {
		assert.GreaterOrEqual(st, x.PlaylistAddedAt, before)
	}

	st.Step("completing and replacing keep the dates of what stays")
	_, err = svc.Store.Fill(ctx, p.ID, func(t source.Track) (source.Track, bool) {
		return source.Track{Library: t.Library, ID: t.ID, Title: "filled"}, true
	})
	require.NoError(st, err)
	want(p.ID, []string{"x", "x", "y"}, []int64{30, 10, 40})
	ok, err := svc.Store.Replace(ctx, p.ID, []string{"x", "x", "y"}, []source.Track{{Library: "a", ID: "y"}, {Library: "a", ID: "x"}, {Library: "a", ID: "z"}})
	require.NoError(st, err)
	require.True(st, ok)
	_, at = addedAt(st, svc, p.ID)
	assert.Equal(st, []int64{40, 30}, at[:2])
	assert.GreaterOrEqual(st, at[2], before)
}

// Items from before have their playlist's age.
func TestMigrationDatesItems(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "playlists.db")
	old, err := library.OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	for _, q := range []string{
		`INSERT INTO playlists (id, name, created, updated) VALUES ('p', 'Old', 77, 99)`,
		`INSERT INTO items (playlist_id, pos, library_id, track_id, track) VALUES ('p', 0, 'loc', 'x', '{}')`,
	} {
		_, err = old.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, old.Close())
	s, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	p, err := s.Get(ctx, "p")
	require.NoError(t, err)
	assert.Equal(t, int64(77), p.Tracks[0].PlaylistAddedAt)
}
