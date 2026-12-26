package cache

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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
	for name, tt := range map[string]struct {
		change func(t *testing.T, e *env)
		left   []string
	}{
		"Clear library, confirmed": {func(t *testing.T, e *env) {
			e.cat.set(nothing)
			confirm(t, e)
		}, []string{}},
		"a smaller library, confirmed, whose server then lists nothing": {func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) {
				c.albums, c.favs, c.favAlbums = map[string][]string{"M": songs[:3]}, songs[:3], nil
			})
			confirm(t, e)
			e.cat.set(nothing)
		}, songs[:3]},
		"most hearts taken off here": {func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = songs[:1], nil })
			unheart(t, e, source.ItemTrack, songs[1:]...)
			unheart(t, e, source.ItemAlbum, "A1")
		}, songs[:1]},
		"every heart taken off here": {func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = nil, nil })
			unheart(t, e, source.ItemTrack, songs...)
			unheart(t, e, source.ItemAlbum, "A1")
		}, []string{}},
		"one heart taken off here while the server lists nothing": {func(t *testing.T, e *env) {
			e.cat.set(nothing)
			unheart(t, e, source.ItemTrack, songs[0])
		}, append([]string{"a", "b"}, songs[1:]...)},
		"a track's own heart taken off, its album's not": {func(t *testing.T, e *env) {
			e.cat.set(nothing)
			unheart(t, e, source.ItemTrack, "a")
		}, append([]string{"a", "b"}, songs...)},
		"most hearts taken off elsewhere, seen by a sync": {func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { c.favs, c.favAlbums = songs[:1], nil })
			_, err := e.m.Sync(ctx, e.lib, nil)
			require.NoError(t, err)
		}, songs[:1]},
		"an unmounted disk, seen by a sync": {func(t *testing.T, e *env) {
			e.cat.set(func(c *catalog) { nothing(c); c.albums["M"], c.favs = songs[:1], songs[:1] })
			_, err := e.m.Sync(ctx, e.lib, nil)
			require.NoError(t, err)
		}, append([]string{"a", "b"}, songs...)},
	} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			lib, err := e.m.Add(ctx, "syncing", "Syncing", map[string]any{}, nil)
			require.NoError(s, err)
			e.lib, e.c.limit = lib.ID, 1<<20
			e.cat.set(func(c *catalog) { c.albums["M"], c.favs, c.favAlbums = songs, songs, []string{"A1"} })
			e.setRules(t, Rule{Kind: KindFavorites})
			_, err = e.m.Sync(ctx, e.lib, nil)
			require.NoError(s, err)
			e.sync(t)
			require.ElementsMatch(s, append([]string{"a", "b"}, songs...), cached(t, e.c))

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

// Hearted on the server since the app last read its favorites, a track has no
// heart in the index, and rating it there is not taking one off.
func TestARatingCostsNoCopyOfAShortList(t *testing.T) {
	ctx := context.Background()
	songs := []string{"m01", "m02", "m03", "m04", "m05", "m06", "m07", "m08", "m09", "m10", "m11", "m12", "m13", "m14"}
	four, none := 4, 0
	for name, ratings := range map[string][]*int{
		"rated":             {&four},
		"rated and unrated": {&four, &none},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			lib, err := e.m.Add(ctx, "syncing", "Syncing", map[string]any{}, nil)
			require.NoError(t, err)
			e.lib, e.c.limit = lib.ID, 1<<20
			e.cat.set(func(c *catalog) { c.albums["M"], c.favs = songs, songs[:11] })
			e.setRules(t, Rule{Kind: KindFavorites})
			_, err = e.m.Sync(ctx, e.lib, nil)
			require.NoError(t, err)
			e.cat.set(func(c *catalog) { c.favs = songs })
			e.sync(t)
			require.ElementsMatch(t, songs, cached(t, e.c))

			for _, rating := range ratings {
				for _, id := range songs[11:] {
					e.m.MarkChanged(ctx, e.lib, source.ItemTrack, id, nil, rating)
				}
			}
			e.cat.set(func(c *catalog) { c.albums, c.favs, c.favAlbums = map[string][]string{}, nil, nil })
			e.c.Favorited(ctx, e.lib)

			assert.ElementsMatch(t, songs, cached(t, e.c))
		})
	}
}
