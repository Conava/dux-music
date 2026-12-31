package library

import (
	"cmp"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// datelessServer gives no dates, like a service that only keeps its lists in
// order, and has one playlist of its own and one of somebody else's.
type datelessServer struct {
	*catalogServer
	playlist *[]source.Track
}

func (datelessServer) Undated() {}
func (s datelessServer) Playlists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{{ID: "own"}, {ID: "theirs", ReadOnly: true}}, nil
}
func (s datelessServer) Playlist(_ context.Context, id string) (source.Playlist, error) {
	if id != "own" {
		return source.Playlist{ID: id, Tracks: []source.Track{{ID: "their-song", Title: "Theirs"}}}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return source.Playlist{ID: id, Tracks: slices.Clone(*s.playlist)}, nil
}

// noted are the songs dated as they came into playlists, newest first.
func noted(t *testing.T, s *Store) []addition {
	t.Helper()
	adds, err := s.additions(context.Background())
	require.NoError(t, err)
	adds = slices.DeleteFunc(adds, func(a addition) bool { return a.noted == nil })
	slices.SortFunc(adds, func(a, b addition) int { return cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(a.track, b.track)) })
	return adds
}

func addedIDs(t *testing.T, s *Store) []string {
	t.Helper()
	ids := []string{}
	for _, a := range noted(t, s) {
		ids = append(ids, a.lib+"/"+a.track)
	}
	return ids
}

// Likes are dated from the first sync on, albums and playlist songs only when
// they show up after it.
func TestASourceWithoutDates(t *testing.T) {
	ctx := context.Background()
	server := newCatalogServer(2)
	playlist := []source.Track{{ID: "old", Title: "Old"}}
	liked := func(ids ...string) {
		server.favorite = source.SearchResult{}
		for _, id := range ids {
			server.favorite.Tracks = append(server.favorite.Tracks, source.Track{ID: id})
		}
		for i := range server.tracks {
			server.tracks[i].Favorite = slices.Contains(ids, server.tracks[i].ID)
		}
	}
	liked("t0")
	src := datelessServer{server, &playlist}
	m, store := catalogManagerOf(t, server, src)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)

	albums := func() map[string][2]int64 {
		all, err := store.Albums(ctx, "srv", "")
		require.NoError(t, err)
		out := map[string][2]int64{}
		for _, a := range all {
			out[a.ID] = [2]int64{min(a.Added, 1), int64(a.AddedPosition)}
		}
		return out
	}
	hearts := func() map[string][2]int64 {
		all, err := store.Favorites(ctx, "srv")
		require.NoError(t, err)
		out := map[string][2]int64{}
		for _, x := range all.Tracks {
			out[x.ID] = [2]int64{min(x.FavoritedAt, 1), int64(x.FavoritePosition)}
		}
		return out
	}
	assert.Equal(t, map[string][2]int64{"al": {0, 1}}, albums())
	assert.Equal(t, map[string][2]int64{"t0": {1, 1}}, hearts())
	assert.Empty(t, addedIDs(t, store))

	server.set(func() {
		server.stamp = "s2"
		server.moreAlbums = []source.Album{{ID: "new", Name: "New"}}
		server.tracks = append(server.tracks, source.Track{ID: "n1", Title: "N", AlbumID: "new", Album: "New"})
		liked("t1", "t0")
		playlist = append(playlist, source.Track{ID: "added", Title: "Added"})
	})
	before := time.Now().Unix()
	_, err = m.Sync(ctx, "srv", nil)
	require.NoError(t, err)
	assert.Equal(t, map[string][2]int64{"al": {0, 1}, "new": {1, 2}}, albums())
	assert.Equal(t, map[string][2]int64{"t1": {1, 1}, "t0": {1, 2}}, hearts())
	assert.Equal(t, []string{"srv/added"}, addedIDs(t, store))
	got := noted(t, store)
	assert.GreaterOrEqual(t, got[0].at, before)
	assert.Equal(t, "Added", got[0].noted.Title)

	// gone from the playlist, gone from the list
	server.set(func() { server.stamp, playlist = "s3", playlist[:1] })
	_, err = m.Sync(ctx, "srv", nil)
	require.NoError(t, err)
	assert.Empty(t, addedIDs(t, store))
}

// A like the service gives no date for is dated by the first sync that shows
// it, and keeps that date.
func TestUndatedFavorites(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	s := serverStore(st.T)
	put(st.T, s, 1, nil, nil, []source.Track{{ID: "a", Title: "A", Favorite: true}, {ID: "b", Title: "B", Favorite: true}, {ID: "c", Title: "C"}})
	sync := func(now int64, ids ...string) map[string][2]int64 {
		var listed source.SearchResult
		for _, id := range ids {
			listed.Tracks = append(listed.Tracks, source.Track{ID: id})
		}
		require.NoError(st, s.OrderFavorites(ctx, "srv", listed, now))
		all, err := s.Favorites(ctx, "srv")
		require.NoError(st, err)
		out := map[string][2]int64{}
		for _, x := range all.Tracks {
			out[x.ID] = [2]int64{x.FavoritedAt, int64(x.FavoritePosition)}
		}
		return out
	}

	st.Step("the first listing is dated")
	require.Equal(st, map[string][2]int64{"a": {100, 1}, "b": {100, 2}}, sync(100, "a", "b"))

	st.Step("a later sync dates only what is new")
	put(st.T, s, 2, nil, nil, []source.Track{{ID: "a", Title: "A", Favorite: true}, {ID: "b", Title: "B", Favorite: true}, {ID: "c", Title: "C", Favorite: true}})
	require.Equal(st, map[string][2]int64{"c": {200, 1}, "a": {100, 2}, "b": {100, 3}}, sync(200, "c", "a", "b"))

	st.Step("an old first listing is as old as the earliest dated like")
	undate := func(where string) {
		_, err := s.db.ExecContext(ctx, "UPDATE marks SET hearted_at = 0 WHERE "+where)
		require.NoError(st, err)
	}
	undate("id IN ('a', 'b')")
	put(st.T, s, 3, nil, nil, []source.Track{{ID: "a", Title: "A", Favorite: true}, {ID: "b", Title: "B", Favorite: true}, {ID: "c", Title: "C", Favorite: true}, {ID: "d", Title: "D", Favorite: true}})
	require.Equal(st, map[string][2]int64{"d": {300, 1}, "c": {200, 2}, "a": {200, 3}, "b": {200, 4}}, sync(300, "d", "c", "a", "b"))

	st.Step("with none dated it gets the sync's date")
	undate("1")
	require.Equal(st, map[string][2]int64{"d": {400, 1}, "c": {400, 2}, "a": {400, 3}, "b": {400, 4}}, sync(400, "d", "c", "a", "b"))

	st.Step("taken off here and liked again elsewhere it is new")
	off := false
	require.NoError(st, s.SetMark(ctx, "srv", source.ItemTrack, "b", &off, nil))
	_, err := s.db.ExecContext(ctx, "UPDATE marks SET favorite = 1 WHERE id = 'b'")
	require.NoError(st, err)
	assert.Equal(st, map[string][2]int64{"b": {500, 1}, "d": {400, 2}, "c": {400, 3}, "a": {400, 4}}, sync(500, "b", "d", "c", "a"))
}

// The likes a walk brings are dated when it ends, with the time it began, so a
// heart set here meanwhile is newer.
func TestFavoritesAWalkBrings(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	server := newCatalogServer(3)
	like := func(ids ...string) {
		server.favorite = source.SearchResult{}
		for i := range server.tracks {
			server.tracks[i].Favorite = slices.Contains(ids, server.tracks[i].ID)
		}
		for _, id := range ids {
			server.favorite.Tracks = append(server.favorite.Tracks, source.Track{ID: id})
		}
	}
	m, store := catalogManagerOf(st.T, server, server)
	at := func(id string) int64 {
		all, err := store.Favorites(ctx, "srv")
		require.NoError(st, err)
		for _, x := range all.Tracks {
			if x.ID == id {
				return x.FavoritedAt
			}
		}
		return -1
	}

	st.Step("a heart set during the first walk is newer than its likes")
	like("t0")
	server.onPage = func() {
		server.onPage = nil
		// dates are whole seconds, so this gets past the walk's start
		time.Sleep(1100 * time.Millisecond)
		on := true
		assert.NoError(st, store.SetMark(ctx, "srv", source.ItemTrack, "t1", &on, nil))
		server.favorite.Tracks = append(server.favorite.Tracks, source.Track{ID: "t1"})
		server.tracks[1].Favorite = true
	}
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(st, err)
	require.Positive(st, at("t0"))
	require.Less(st, at("t0"), at("t1"))

	st.Step("Sync now dates what it brings")
	server.set(func() {
		server.stamp = "s2"
		like("t2", "t1", "t0")
	})
	before := time.Now().Unix()
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(st, err)
	assert.GreaterOrEqual(st, at("t2"), before)
}

// A server that gives the date of a heart is taken at its word, and a heart
// taken off loses its date.
func TestFavoriteDates(t *testing.T) {
	ctx := context.Background()
	s := serverStore(t)
	put(t, s, 1, nil, nil, []source.Track{{ID: "a", Title: "A", Favorite: true}, {ID: "b", Title: "B"}})
	listed := source.SearchResult{Tracks: []source.Track{{ID: "a", FavoritedAt: 500}}}
	require.NoError(t, s.OrderFavorites(ctx, "srv", listed, 900))
	at := func(id string) int64 {
		all, err := s.Favorites(ctx, "srv")
		require.NoError(t, err)
		for _, x := range all.Tracks {
			if x.ID == id {
				return x.FavoritedAt
			}
		}
		return -1
	}
	assert.EqualValues(t, 500, at("a"))

	on, off := true, false
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "b", &on, nil))
	assert.InDelta(t, time.Now().Unix(), at("b"), 5, "a heart set here is dated")
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "a", &off, nil))
	require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, "a", &on, nil))
	assert.Greater(t, at("a"), int64(900), "taken off and set again, it is new")

	listed.Tracks = []source.Track{{ID: "a", FavoritedAt: time.Now().Unix() + 30*day}}
	require.NoError(t, s.OrderFavorites(ctx, "srv", listed, 900))
	assert.LessOrEqual(t, at("a"), time.Now().Unix()+5, "a date well ahead is none")
}

// threeLists has three playlists and can hold the read of the second.
type threeLists struct {
	datelessServer
	read *[]string
	hold func(ctx context.Context, id string)
}

func (threeLists) Playlists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{{ID: "a"}, {ID: "b"}, {ID: "c"}}, nil
}
func (s threeLists) Playlist(ctx context.Context, id string) (source.Playlist, error) {
	*s.read = append(*s.read, id)
	s.hold(ctx, id)
	return source.Playlist{ID: id}, ctx.Err()
}

// The catalog counts as synced before the playlists are read, and a walk of
// them that was cut off goes on where it stopped.
func TestAPlaylistWalkGoesOn(t *testing.T) {
	ctx := context.Background()
	server := newCatalogServer(2)
	read, synced := []string{}, false
	var store *Store
	cut, stop := context.WithCancel(ctx)
	defer stop()
	src := &threeLists{datelessServer{server, &[]source.Track{}}, &read, func(_ context.Context, id string) {
		if id == "b" && !synced {
			synced = store.Synced(ctx, "srv")
			stop()
		}
	}}
	m, s := catalogManagerOf(t, server, src)
	store = s
	_, err := m.Scan(cut, "srv", nil)
	require.NoError(t, err)
	assert.True(t, synced, "synced while the playlists are read")
	assert.Equal(t, []string{"a", "b"}, read)

	read = read[:0]
	m.notePlaylists(ctx, "srv", src, true)
	assert.Equal(t, []string{"b", "c"}, read)
	read = read[:0]
	m.notePlaylists(ctx, "srv", src, true)
	assert.Empty(t, read, "nothing left")
}
