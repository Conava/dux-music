package cache

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func (s syncing) Albums(ctx context.Context, artist string) ([]source.Album, error) {
	list, err := s.server.Albums(ctx, artist)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range list {
		list[i].Favorite = slices.Contains(s.favAlbums, list[i].ID)
	}
	return list, err
}

func (s syncing) Album(ctx context.Context, id string) (source.Album, error) {
	a, err := s.server.Album(ctx, id)
	for i := range a.Tracks {
		a.Tracks[i].AlbumID = id
	}
	return a, err
}

func (s syncing) TrackPage(_ context.Context, q source.TrackQuery) (source.TrackPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out source.TrackPage
	for id, tracks := range s.albums {
		for _, t := range s.tracks(tracks) {
			t.AlbumID, t.Favorite = id, slices.Contains(s.favs, t.ID)
			out.Tracks = append(out.Tracks, t)
		}
	}
	out.Total = len(out.Tracks)
	if q.Offset > 0 {
		out.Tracks = nil
	}
	return out, s.err()
}

// A short list is doubted, but not for the favorites the user gave up: the app
// says that their copies go.
func TestFavoritesTheUserGaveUpLoseTheirCopies(t *testing.T) {
	ctx := context.Background()
	songs := []string{"m01", "m02", "m03", "m04", "m05", "m06", "m07", "m08", "m09", "m10", "m11", "m12", "m13", "m14"}
	nothing := func(c *catalog) { c.albums, c.favs, c.favAlbums = map[string][]string{}, nil, nil }
	unheart := func(t *testing.T, e *env, kind string, ids ...string) {
		t.Helper()
		off := false
		for _, id := range ids {
			e.m.MarkChanged(ctx, e.lib, kind, id, &off, nil)
		}
	}
	confirm := func(t *testing.T, e *env) {
		t.Helper()
		_, err := e.m.Scan(ctx, e.lib, nil)
		var ask *library.ClearPending
		require.ErrorAs(t, err, &ask)
		e.c.Favorited(ctx, e.lib)
		require.ElementsMatch(t, append([]string{"a", "b"}, songs...), cached(t, e.c), "nothing goes before the answer")
		_, err = e.m.ScanConfirmed(ctx, e.lib, *ask, nil)
		require.NoError(t, err)
	}
	// rate marks tracks the index holds no heart for, which takes none off.
	rate := func(t *testing.T, e *env, ratings ...int) {
		t.Helper()
		for _, rating := range ratings {
			for _, id := range songs[11:] {
				e.m.MarkChanged(ctx, e.lib, source.ItemTrack, id, nil, &rating)
			}
		}
		e.cat.set(nothing)
	}
	for name, tt := range map[string]struct {
		change func(t *testing.T, e *env)
		left   []string
		// late has the last three favorited on the server only after the
		// app read them.
		late bool
	}{
		"tracks without a heart in the index rated":             {change: func(t *testing.T, e *env) { rate(t, e, 4) }, left: songs, late: true},
		"tracks without a heart in the index rated and unrated": {change: func(t *testing.T, e *env) { rate(t, e, 4, 0) }, left: songs, late: true},
		"Clear library, confirmed": {change: func(t *testing.T, e *env) {
			e.cat.set(nothing)
			confirm(t, e)
		}, left: []string{}},
		"a smaller library, confirmed, whose server then lists nothing": {change: func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) {
				c.albums, c.favs, c.favAlbums = map[string][]string{"M": songs[:3]}, songs[:3], nil
			})
			confirm(t, e)
			e.cat.set(nothing)
		}, left: songs[:3]},
		"most hearts taken off here": {change: func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = songs[:1], nil })
			unheart(t, e, source.ItemTrack, songs[1:]...)
			unheart(t, e, source.ItemAlbum, "A1")
		}, left: songs[:1]},
		"every heart taken off here": {change: func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = nil, nil })
			unheart(t, e, source.ItemTrack, songs...)
			unheart(t, e, source.ItemAlbum, "A1")
		}, left: []string{}},
		"one heart taken off here while the server lists nothing": {change: func(t *testing.T, e *env) {
			e.cat.set(nothing)
			unheart(t, e, source.ItemTrack, songs[0])
		}, left: append([]string{"a", "b"}, songs[1:]...)},
		"a track's own heart taken off, its album's not": {change: func(t *testing.T, e *env) {
			e.cat.set(nothing)
			unheart(t, e, source.ItemTrack, "a")
		}, left: append([]string{"a", "b"}, songs...)},
		"most hearts taken off elsewhere, seen by a sync": {change: func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = songs[:1], nil })
			_, err := e.m.Sync(ctx, e.lib, nil)
			require.NoError(t, err)
		}, left: songs[:1]},
		"an unmounted disk, seen by a sync": {change: func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { nothing(c); c.albums["M"], c.favs = songs[:1], songs[:1] })
			_, err := e.m.Sync(ctx, e.lib, nil)
			require.NoError(t, err)
		}, left: append([]string{"a", "b"}, songs...)},
	} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			lib, err := e.m.Add(ctx, "syncing", "Syncing", map[string]any{}, nil)
			require.NoError(s, err)
			e.lib, e.c.limit = lib.ID, 1<<20
			first, albums, want := songs, []string{"A1"}, append([]string{"a", "b"}, songs...)
			if tt.late {
				first, albums, want = songs[:11], nil, songs
			}
			e.cat.set(func(c *catalog) { c.albums["M"], c.favs, c.favAlbums = songs, first, albums })
			e.setRules(t, Rule{Kind: KindFavorites})
			_, err = e.m.Sync(ctx, e.lib, nil)
			require.NoError(s, err)
			e.cat.set(func(c *catalog) { c.favs = songs })
			e.sync(t)
			require.ElementsMatch(s, want, cached(t, e.c))

			s.Step("they go")
			tt.change(t, e)
			e.c.Favorited(ctx, e.lib)
			assert.ElementsMatch(s, tt.left, cached(t, e.c))
		})
	}
}

// The server took the removal, so the empty list it then sends is the user's.
func TestAPlaylistEmptiedHereLosesItsCopies(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		removed int
		left    []string
	}{
		"emptied here":             {2, []string{}},
		"an edit that didn't work": {0, []string{"b", "d"}},
		"one removed here while the server lists nothing": {1, []string{"b", "d"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.setRules(t, playlist("P"))
			e.sync(t)
			require.ElementsMatch(t, []string{"b", "d"}, cached(t, e.c))
			e.cat.set(func(c *catalog) { c.playlists["P"] = nil })

			e.c.PlaylistChanged(ctx, e.lib, "P", tt.removed)

			assert.ElementsMatch(t, tt.left, cached(t, e.c))
		})
	}
}
