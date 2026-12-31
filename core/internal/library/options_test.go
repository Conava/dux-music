package library

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// syncedFavorites is a synced server library whose service likes t1 and the
// album, with a rating on t2. The func returns the marks events published.
func syncedFavorites(t *testing.T) (*Manager, *Store, *catalogServer, func() []map[string]any) {
	t.Helper()
	server := newCatalogServer(3)
	server.tracks[1].Favorite = true
	m, store := catalogManager(t, server)
	_, err := m.Scan(t.Context(), "srv", nil)
	require.NoError(t, err)
	_, err = store.ApplyFavorites(t.Context(), "srv", source.SearchResult{Tracks: []source.Track{{ID: "t1"}},
		Albums: []source.Album{{ID: "al"}}}, time.Now().Unix(), func(string, string) bool { return false }, false)
	require.NoError(t, err)
	three := 3
	require.NoError(t, store.SetMark(t.Context(), "srv", source.ItemTrack, "t2", nil, &three))
	var mu sync.Mutex
	var marks []map[string]any
	m.SetPublish(func(topic string, data any) {
		if topic == TopicMarks {
			mu.Lock()
			defer mu.Unlock()
			marks = append(marks, data.(map[string]any))
		}
	})
	return m, store, server, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), marks...)
	}
}

func boolPtr(v bool) *bool { return &v }

func favoriteIDs(t testing.TB, m *Manager) []string {
	t.Helper()
	res, err := m.Favorites(t.Context())
	require.NoError(t, err)
	var ids []string
	for _, tr := range res.Tracks {
		ids = append(ids, tr.ID)
	}
	for _, al := range res.Albums {
		ids = append(ids, al.ID)
	}
	return ids
}

func syncOption(t testing.TB, m *Manager, id string) *bool {
	t.Helper()
	infos, err := m.List(t.Context())
	require.NoError(t, err)
	for _, info := range infos {
		if info.ID == id {
			return info.SyncFavorites
		}
	}
	t.Fatalf("no library %s", id)
	return nil
}

// followServer is a catalogServer whose account follows artists.
type followServer struct {
	*catalogServer
	// followed and followErr go under catalogServer's mu.
	followed  []string
	followErr error
}

func (s *followServer) FilterCapabilities(caps []string) []string {
	return append(caps, source.CapSubscribe)
}

func (s *followServer) account() []source.Artist {
	var out []source.Artist
	for _, id := range s.followed {
		out = append(out, source.Artist{Library: s.lib.ID, ID: id, Name: id, Favorite: true})
	}
	return out
}

func (s *followServer) FollowedArtists(context.Context) ([]source.Artist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account(), s.followErr
}

// Artists lists the tracks' artist and the followed ones.
func (s *followServer) Artists(ctx context.Context) ([]source.Artist, error) {
	out, err := s.catalogServer.Artists(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.account() {
		if a.ID == out[0].ID {
			out[0].Favorite = true
		} else {
			out = append(out, a)
		}
	}
	return out, err
}

func (s *followServer) Favorites(ctx context.Context) (source.SearchResult, error) {
	res, err := s.catalogServer.Favorites(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	res.Artists = s.account()
	return res, err
}

// syncedFollows is a synced library following ar, which has the tracks, and bo
// and cy, which have none.
func syncedFollows(t *testing.T) (*Manager, *Store, *followServer) {
	t.Helper()
	server := &followServer{catalogServer: newCatalogServer(3), followed: []string{"ar", "bo", "cy"}}
	m, store := catalogManagerOf(t, server.catalogServer, server)
	_, err := m.Scan(t.Context(), "srv", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"ar", "bo", "cy"}, followedIDs(t, m))
	return m, store, server
}

func followedIDs(t testing.TB, m *Manager) []string {
	t.Helper()
	res, err := m.Favorites(t.Context())
	require.NoError(t, err)
	ids := []string{}
	for _, a := range res.Artists {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return ids
}

// manyFollows is syncedFollows with the sync off and more follows than the
// handful that needs no second look.
func manyFollows(t *testing.T) (*Manager, *Store, *followServer, []string) {
	t.Helper()
	m, store, server := syncedFollows(t)
	all := []string{"ar", "bo", "cy", "di", "eg", "fy"}
	server.set(func() { server.followed, server.stamp = all, "s1b" })
	_, err := m.Scan(t.Context(), "srv", nil)
	require.NoError(t, err)
	periodicCheck(t, m)
	syncOff(t, m, "srv")
	require.Equal(t, all, followedIDs(t, m))
	return m, store, server, all
}

// switchOffAsWalkEnds switches the sync off while a walk has read its last
// page; during runs before that, the walk held there.
func switchOffAsWalkEnds(t *testing.T, m *Manager, server *followServer, during func()) {
	t.Helper()
	reached, release := make(chan struct{}), make(chan struct{})
	server.set(func() {
		server.stamp = "s2"
		server.onBusy = func() {
			close(reached)
			<-release
		}
	})
	walked := make(chan struct{})
	go func() {
		defer close(walked)
		_, _ = m.Sync(context.Background(), "srv", nil)
	}()
	<-reached
	during()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	off := make(chan error, 1)
	go func() {
		_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
		off <- err
	}()
	require.Eventually(t, func() bool { return !m.SyncFavorites("srv") }, testenv.Wait, time.Millisecond)
	close(release)
	require.NoError(t, <-off)
	assert.False(t, m.SyncFavorites("srv"))
	<-walked
}

// periodicCheck is what a library's periodic check reads between walks.
func periodicCheck(t testing.TB, m *Manager) {
	t.Helper()
	src, err := m.get("srv")
	require.NoError(t, err)
	require.NoError(t, m.refreshMarks(t.Context(), "srv", src, CatalogHooks{}))
}

// slowFavorites answers Favorites only once released, or at once while it has
// no channels.
type slowFavorites struct {
	*catalogServer
	entered, release chan struct{}
}

func (s *slowFavorites) Favorites(ctx context.Context) (source.SearchResult, error) {
	if s.entered != nil {
		close(s.entered)
		<-s.release
	}
	return s.catalogServer.Favorites(ctx)
}

// A library with favorites sync off keeps its hearts here, on every list and
// shape, and never takes the service's.
func TestWithSyncOffHeartsStayTheApps(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context)
	}{
		// Every shape the overlay takes reaches its items.
		{"every shape carries the app's hearts", func(t *testing.T, ctx context.Context) {
			m, _, _, _ := syncedFavorites(t)
			syncOff(t, m, "srv")
			for _, kind := range []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist} {
				require.NoError(t, m.store.SetMark(ctx, "srv", kind, "h", boolPtr(true), nil))
			}
			tr := func() source.Track { return source.Track{Library: "srv", ID: "h"} }
			al := func() source.Album { return source.Album{Library: "srv", ID: "h"} }
			ar := func() source.Artist { return source.Artist{Library: "srv", ID: "h"} }
			for _, tt := range []struct {
				name string
				v    func() (any, func() []bool)
			}{
				{"track", func() (any, func() []bool) { v := tr(); return &v, func() []bool { return []bool{v.Favorite} } }},
				{"tracks", func() (any, func() []bool) {
					v := []source.Track{tr()}
					return v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"track list", func() (any, func() []bool) {
					v := []source.Track{tr()}
					return &v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"album", func() (any, func() []bool) {
					v := al()
					v.Tracks = []source.Track{tr()}
					return &v, func() []bool { return []bool{v.Favorite, v.Tracks[0].Favorite} }
				}},
				{"albums", func() (any, func() []bool) {
					v := []source.Album{al()}
					return v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"album list", func() (any, func() []bool) {
					v := []source.Album{al()}
					return &v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"artist", func() (any, func() []bool) { v := ar(); return &v, func() []bool { return []bool{v.Favorite} } }},
				{"artists", func() (any, func() []bool) {
					v := []source.Artist{ar()}
					return v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"artist list", func() (any, func() []bool) {
					v := []source.Artist{ar()}
					return &v, func() []bool { return []bool{v[0].Favorite} }
				}},
				{"playlist", func() (any, func() []bool) {
					v := source.Playlist{Library: "srv", Tracks: []source.Track{tr()}}
					return &v, func() []bool { return []bool{v.Tracks[0].Favorite} }
				}},
				{"search result", func() (any, func() []bool) {
					v := source.SearchResult{Tracks: []source.Track{tr()}, Albums: []source.Album{al()}, Artists: []source.Artist{ar()}}
					return &v, func() []bool { return []bool{v.Tracks[0].Favorite, v.Albums[0].Favorite, v.Artists[0].Favorite} }
				}},
				{"catalog page", func() (any, func() []bool) {
					v := source.CatalogPage{Tracks: []source.Track{tr()}, Albums: []source.Album{al()}, Artists: []source.Artist{ar()},
						Playlists: []source.Playlist{{Tracks: []source.Track{tr()}}}}
					return &v, func() []bool {
						return []bool{v.Tracks[0].Favorite, v.Albums[0].Favorite, v.Artists[0].Favorite, v.Playlists[0].Tracks[0].Favorite}
					}
				}},
				{"artist page", func() (any, func() []bool) {
					v := source.ArtistPage{Artist: ar(), TopTracks: []source.Track{tr()}, Sections: []source.ArtistSection{{Albums: []source.Album{al()}}},
						Related: []source.Artist{ar()}}
					return &v, func() []bool {
						return []bool{v.Artist.Favorite, v.TopTracks[0].Favorite, v.Sections[0].Albums[0].Favorite, v.Related[0].Favorite}
					}
				}},
				{"track page", func() (any, func() []bool) {
					v := source.TrackPage{Tracks: []source.Track{tr()}}
					return &v, func() []bool { return []bool{v.Tracks[0].Favorite} }
				}},
				{"shelves", func() (any, func() []bool) {
					t1, a1, r1 := tr(), al(), ar()
					v := []source.Shelf{{Items: []source.ShelfItem{{Type: "track", Track: &t1}, {Type: "album", Album: &a1},
						{Type: "artist", Artist: &r1}, {Type: "playlist", Playlist: &source.Playlist{}}}}}
					return &v, func() []bool { return []bool{t1.Favorite, a1.Favorite, r1.Favorite} }
				}},
			} {
				t.Run(tt.name, func(t *testing.T) {
					v, favorites := tt.v()
					m.Overlay(ctx, v)
					for i, f := range favorites() {
						assert.True(t, f, "item %d", i)
					}
				})
			}
		}},
		// Duplicates across libraries are separate rows, each following its own
		// library's switch.
		{"one song in two libraries follows each switch", func(t *testing.T, ctx context.Context) {
			m, store, _, _ := syncedFavorites(t)
			other := newCatalogServer(3)
			other.tracks[1].Favorite = true
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "two", Kind: "fake2", Name: "Two", Enabled: true,
				Config: map[string]any{"url": "http://b", "username": "dani"}}))
			m.registry["fake2"] = func(l source.Library, _ source.Env) (source.Source, error) { other.lib = l; return other, nil }
			lib, err := m.Library(ctx, "two")
			require.NoError(t, err)
			m.build(lib)
			_, err = m.Scan(ctx, "two", nil)
			require.NoError(t, err)

			syncOff(t, m, "srv")
			res, err := m.Favorites(ctx)
			require.NoError(t, err)
			var libs []string
			for _, tr := range res.Tracks {
				libs = append(libs, tr.Library+"/"+tr.ID)
			}
			assert.Equal(t, []string{"two/t1"}, libs)

			live := []source.Track{{Library: "srv", ID: "t1", Favorite: true}, {Library: "two", ID: "t1", Favorite: true}}
			m.Overlay(ctx, live)
			assert.False(t, live[0].Favorite)
			assert.True(t, live[1].Favorite)
		}},
		// With sync off a heart is the app's alone: it doesn't reach the service, and
		// neither a walk nor a refresh brings the service's likes in.
		{"hearts stay in the app", func(t *testing.T, ctx context.Context) {
			s := testenv.NewSteps(t)
			m, store, server, _ := syncedFavorites(s.T)
			syncOff(s.T, m, "srv")
			f, err := m.FavoritesFor("srv")
			require.NoError(s, err)

			s.Step("a heart is kept and not sent")
			require.NoError(s, f.SetFavorite(ctx, source.ItemTrack, "t0", true))
			assert.Zero(s, server.hearts.Load())
			assert.Equal(s, []string{"t0"}, favoriteIDs(s, m))
			res, err := f.Favorites(ctx)
			require.NoError(s, err)
			require.Len(s, res.Tracks, 1)
			assert.Equal(s, "t0", res.Tracks[0].ID)

			s.Step("a walk brings ratings and plays but no likes")
			server.set(func() {
				server.stamp = "s2"
				server.tracks[1].Rating = 4
				server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}, {ID: "t2"}}, Albums: []source.Album{{ID: "al"}}}
				server.recent = []source.Track{{ID: "t1", PlayCount: 7}}
			})
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			assert.Equal(s, []string{"t0"}, favoriteIDs(s, m))

			s.Step("a refresh brings none either")
			require.NoError(s, m.refreshMarks(ctx, "srv", server, CatalogHooks{}))
			assert.Equal(s, []string{"t0"}, favoriteIDs(s, m))
			t1, err := store.Track(ctx, "srv", "t1")
			require.NoError(s, err)
			assert.Equal(s, 4, t1.Rating)
			assert.Equal(s, 7, t1.PlayCount)

			s.Step("with sync on again a heart goes to the server")
			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
			require.NoError(s, err)
			f, err = m.FavoritesFor("srv")
			require.NoError(s, err)
			require.NoError(s, f.SetFavorite(ctx, source.ItemTrack, "t2", true))
			assert.Equal(s, int32(1), server.hearts.Load())
		}},
		// Tracks shown outside the lists carry the app's hearts and never the
		// service's likes, also with the server down.
		{"shown tracks carry them", func(t *testing.T, ctx context.Context) {
			s := testenv.NewSteps(t)
			m, _, server, _ := syncedFavorites(s.T)
			live := func() source.CatalogResult {
				return source.CatalogResult{
					Tracks:    []source.Track{{Library: "srv", ID: "t0", Favorite: true}, {Library: "srv", ID: "x"}},
					Albums:    []source.Album{{Library: "srv", ID: "al", Favorite: true, Tracks: []source.Track{{ID: "x"}}}},
					Artists:   []source.Artist{{Library: "srv", ID: "ar", Favorite: true}},
					Playlists: []source.Playlist{{Library: "srv", ID: "p", Tracks: []source.Track{{Library: "srv", ID: "x"}}}},
				}
			}

			s.Step("with sync on live results keep their likes, and the library's songs get its date")
			on, want := live(), live()
			m.Overlay(ctx, &on)
			assert.NotZero(s, on.Tracks[0].Added)
			want.Tracks[0].Added, want.Tracks[0].AddedSeen = on.Tracks[0].Added, true
			assert.Equal(s, want, on)

			s.Step("with sync off they show the app's hearts only")
			syncOff(s.T, m, "srv")
			f, err := m.FavoritesFor("srv")
			require.NoError(s, err)
			require.NoError(s, f.SetFavorite(ctx, source.ItemTrack, "x", true))
			off := live()
			m.Overlay(ctx, &off)
			assert.False(s, off.Tracks[0].Favorite)
			assert.True(s, off.Tracks[1].Favorite)
			assert.False(s, off.Albums[0].Favorite)
			assert.True(s, off.Albums[0].Tracks[0].Favorite, "an album's track takes the album's library")
			assert.False(s, off.Artists[0].Favorite)
			assert.True(s, off.Playlists[0].Tracks[0].Favorite)

			s.Step("so do tracks looked up one by one")
			got, err := m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "x"}, {Library: "srv", ID: "t0"}})
			require.NoError(s, err)
			assert.True(s, got[0].Favorite)
			assert.False(s, got[1].Favorite)

			s.Step("and an offline copy's snapshot with the server down")
			m.SetOffline(bareSnapshot{fakeOffline{cached: "t0"}})
			require.NoError(s, f.SetFavorite(ctx, source.ItemTrack, "t0", true))
			server.set(func() { server.pingErr = errors.New("connection refused") })
			m.Recheck(ctx)
			got, err = m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}, {Library: "srv", ID: "t1"}})
			require.NoError(s, err)
			assert.True(s, got[0].Favorite, "a snapshot without a library takes the ref's")
			assert.False(s, got[1].Favorite)

			s.Step("a heart that can't be read shows as none")
			gone, cancel := context.WithCancel(ctx)
			cancel()
			tracks := []source.Track{{Library: "srv", ID: "t0", Favorite: true}}
			m.Overlay(gone, tracks)
			assert.False(s, tracks[0].Favorite, "the service's like never shows through")
		}},
		// With sync off, a heart on an item the service doesn't hold is the app's
		// only record of it: a walk keeps the item, and the album stays off the album
		// list, which holds what the service saved.
		{"catalog-only items survive a walk", func(t *testing.T, ctx context.Context) {
			server := newCatalogServer(2)
			server.albumByID = map[string]source.Album{"x": {ID: "x", Name: "Fresh", Tracks: []source.Track{{ID: "x1", Title: "One"}, {ID: "x2", Title: "Two"}}},
				"empty": {ID: "empty", Name: "No tracks"}}
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
			require.NoError(t, err)

			on := true
			m.MarkChanged(ctx, "srv", source.ItemTrack, "new", &on, nil)
			m.MarkChanged(ctx, "srv", source.ItemAlbum, "x", &on, nil)
			m.MarkChanged(ctx, "srv", source.ItemAlbum, "empty", &on, nil)
			require.Eventually(t, func() bool { return len(favoriteIDs(t, m)) == 3 }, testenv.Wait, time.Millisecond)
			listed, err := store.Albums(ctx, "srv", "")
			require.NoError(t, err)
			assert.Equal(t, []string{"al"}, ids(listed))

			server.set(func() { server.stamp = "s2" })
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{"new", "x", "empty"}, favoriteIDs(t, m))
			album, err := store.Album(ctx, "srv", "x")
			require.NoError(t, err)
			assert.Len(t, album.Tracks, 2)
			listed, err = store.Albums(ctx, "srv", "")
			require.NoError(t, err)
			assert.Equal(t, []string{"al"}, ids(listed))
		}},
		// With Sync favorites off a walk still brings ratings, and switching it off
		// clears every heart but keeps them.
		{"a walk keeps ratings and hearts", func(t *testing.T, ctx context.Context) {
			s := testenv.NewSteps(t)
			on := true

			s.Step("a walk leaving favorites alone writes ratings, not likes")
			store := serverStore(s.T)
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "hearted", &on, nil))
			b := store.BeginCatalog("srv", 1, 1<<40)
			b.LeaveFavorites()
			require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "hearted", Rating: 4}, false))
			require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "liked", Favorite: true, Rating: 2}, false))
			require.NoError(s, b.PutServerTrack(ctx, source.Track{ID: "only-liked", Favorite: true}, false))
			require.NoError(s, b.PutServerArtist(ctx, source.Artist{ID: "ar", Name: "Followed", Favorite: true}, false))
			_, err := b.Finish(ctx)
			require.NoError(s, err)
			fav, rating := markOf(s.T, store, source.ItemTrack, "hearted")
			assert.True(s, fav)
			assert.Equal(s, 4, rating)
			fav, rating = markOf(s.T, store, source.ItemTrack, "liked")
			assert.False(s, fav, "the service's like stays out")
			assert.Equal(s, 2, rating)
			favs, err := store.Favorites(ctx, "srv")
			require.NoError(s, err)
			require.Len(s, favs.Tracks, 1)
			assert.Equal(s, "hearted", favs.Tracks[0].ID)
			assert.Empty(s, favs.Artists)

			s.Step("this device's hearts can be read back to send them later")
			store = serverStore(s.T)
			put(s.T, store, 1, []source.Artist{{ID: "ar", Name: "A", Favorite: true}}, nil,
				[]source.Track{{ID: "server", Favorite: true, Rating: 3}, {ID: "rated", Rating: 5}})
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemAlbum, "here", &on, nil))
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "here-too", &on, nil))
			local, err := store.LocalFavorites(ctx, "srv")
			require.NoError(s, err)
			assert.ElementsMatch(s, []MarkRef{{source.ItemAlbum, "here"}, {source.ItemTrack, "here-too"}}, local)

			s.Step("a clear takes the account's hearts and keeps ratings and what it never had")
			cleared, err := store.ClearFavorites(ctx, "srv", false)
			require.NoError(s, err)
			assert.ElementsMatch(s, []MarkChange{{source.ItemArtist, "ar", false}, {source.ItemTrack, "server", false}}, cleared)
			favs, err = store.Favorites(ctx, "srv")
			require.NoError(s, err)
			assert.Empty(s, favs.Artists)
			_, rating = markOf(s.T, store, source.ItemTrack, "server")
			assert.Equal(s, 3, rating)
			_, rating = markOf(s.T, store, source.ItemTrack, "rated")
			assert.Equal(s, 5, rating)
			local, err = store.LocalFavorites(ctx, "srv")
			require.NoError(s, err)
			assert.ElementsMatch(s, []MarkRef{{source.ItemAlbum, "here"}, {source.ItemTrack, "here-too"}}, local)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			tt.run(t, ctx)
		})
	}
}

// Switching the sync, and what is read while it switches.
func TestSwitchingFavoritesSync(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context)
	}{
		{"off keeps the follows and the account's changes still arrive", func(t *testing.T, ctx context.Context) {
			m, _, server := syncedFollows(t)
			syncOff(t, m, "srv")
			require.Equal(t, []string{"ar", "bo", "cy"}, followedIDs(t, m))
			likes := server.favCalls

			server.set(func() { server.followed = []string{"ar", "bo", "di"} })
			periodicCheck(t, m)
			assert.Equal(t, []string{"ar", "bo", "di"}, followedIDs(t, m), "a new follow is listed before the next walk")
			assert.Equal(t, likes, server.favCalls, "only the subscriptions are read")

			server.set(func() { server.followed, server.stamp = []string{"ar", "di", "eg"}, "s2" })
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			assert.Equal(t, []string{"ar", "di", "eg"}, followedIDs(t, m), "a walk brings them too")
			assert.Zero(t, server.hearts.Load())
		}},
		{"what is followed in the app stays and isn't sent", func(t *testing.T, ctx context.Context) {
			m, store, server := syncedFollows(t)
			// a follow made while syncing belongs to the account once it lists it
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "cy", boolPtr(true), nil))
			accountHasIt(t, store)
			syncOff(t, m, "srv")
			f, err := m.FavoritesFor("srv")
			require.NoError(t, err)
			require.NoError(t, f.SetFavorite(ctx, source.ItemArtist, "bo", false))
			require.NoError(t, store.AddServerArtist(ctx, "srv", source.Artist{ID: "lo", Name: "Local"}))
			require.NoError(t, f.SetFavorite(ctx, source.ItemArtist, "lo", true))

			server.set(func() { server.followed = []string{"ar", "bo"} })
			periodicCheck(t, m)
			assert.Equal(t, []string{"ar", "lo"}, followedIDs(t, m))
			server.set(func() { server.stamp = "s2" })
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			assert.Equal(t, []string{"ar", "lo"}, followedIDs(t, m))
			added, removed, err := m.LocalFollows(ctx, "srv")
			require.NoError(t, err)
			assert.Equal(t, []string{"lo"}, added)
			assert.Equal(t, []string{"bo"}, removed)
			assert.Zero(t, server.hearts.Load())

			send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
			require.NoError(t, err)
			assert.Equal(t, []MarkRef{{Kind: source.ItemArtist, ID: "lo"}}, send)
			added, removed, err = m.LocalFollows(ctx, "srv")
			require.NoError(t, err)
			assert.Empty(t, append(added, removed...), "with the sync on the account says")
		}},
		{"a short answer is ignored until a sync is confirmed", func(t *testing.T, ctx context.Context) {
			m, _, server, all := manyFollows(t)
			for _, answer := range [][]string{nil, {"ar"}} {
				server.set(func() { server.followed = answer })
				periodicCheck(t, m)
				assert.Equal(t, all, followedIDs(t, m), "answer %v", answer)
			}
			server.set(func() { server.stamp = "s2" })
			_, err := m.Scan(ctx, "srv", nil)
			var pending *ClearPending
			require.ErrorAs(t, err, &pending)
			assert.Equal(t, 5, pending.Favorites)
			assert.Equal(t, all, followedIDs(t, m))
			_, err = m.ScanConfirmed(ctx, "srv", ClearPending{Favorites: 5}, nil)
			require.NoError(t, err)
			assert.Equal(t, []string{"ar"}, followedIDs(t, m))
		}},
		{"a short answer is believed once a later check says the same", func(t *testing.T, ctx context.Context) {
			m, _, server, all := manyFollows(t)
			answer := func(ids ...string) []string {
				server.set(func() { server.followed = ids })
				periodicCheck(t, m)
				return followedIDs(t, m)
			}
			assert.Equal(t, all, answer("ar"))
			assert.Equal(t, all, answer("ar"), "too soon to count as a second look")
			m.confirmShortAfter = 0
			assert.Equal(t, all, answer("bo"), "another answer starts over")
			assert.Equal(t, []string{"bo"}, answer("bo"))
		}},
		{"a sync doesn't ask about a short answer seen before", func(t *testing.T, ctx context.Context) {
			m, _, server, _ := manyFollows(t)
			server.set(func() { server.followed = []string{"ar"} })
			periodicCheck(t, m)
			m.confirmShortAfter = 0
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			assert.Equal(t, []string{"ar"}, followedIDs(t, m))
		}},
		{"a handful of follows needs no second look", func(t *testing.T, ctx context.Context) {
			m, _, server := syncedFollows(t)
			syncOff(t, m, "srv")
			server.set(func() { server.followed = nil })
			periodicCheck(t, m)
			assert.Empty(t, followedIDs(t, m))
		}},
		{"a signed out session's answer is never believed", func(t *testing.T, ctx context.Context) {
			m, _, server := syncedFollows(t)
			syncOff(t, m, "srv")
			m.confirmShortAfter = 0
			server.set(func() { server.followed, server.followErr = nil, source.ErrSignInRefused })
			src, err := m.get("srv")
			require.NoError(t, err)
			for range 2 {
				require.ErrorIs(t, m.refreshMarks(ctx, "srv", src, CatalogHooks{}), source.ErrSignInRefused)
			}
			assert.Equal(t, []string{"ar", "bo", "cy"}, followedIDs(t, m))
		}},
		{"switching off as a walk ends doesn't block", func(t *testing.T, ctx context.Context) {
			m, _, server := syncedFollows(t)
			switchOffAsWalkEnds(t, m, server, func() {})
		}},
		{"nor switching on and off again during a walk", func(t *testing.T, ctx context.Context) {
			m, _, server := syncedFollows(t)
			syncOff(t, m, "srv")
			switchOffAsWalkEnds(t, m, server, func() {
				_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
				require.NoError(t, err)
			})
		}},
		{"follows cleared by an earlier version come back", func(t *testing.T, ctx context.Context) {
			m, store, server := syncedFollows(t)
			syncOff(t, m, "srv")
			// as then: bo had been followed in the app, every heart went off and a
			// walk dropped the artists without tracks
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "bo", boolPtr(false), nil))
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "bo", boolPtr(true), nil))
			_, err := store.ClearFavorites(ctx, "srv", false)
			require.NoError(t, err)
			_, err = store.db.ExecContext(ctx, "DELETE FROM artists WHERE id <> 'ar'")
			require.NoError(t, err)
			require.Empty(t, followedIDs(t, m))
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "lo", boolPtr(true), nil))
			require.NoError(t, store.AddServerArtist(ctx, "srv", source.Artist{ID: "lo", Name: "Local"}))

			periodicCheck(t, m)
			assert.Equal(t, []string{"ar", "bo", "cy", "lo"}, followedIDs(t, m))
			assert.Zero(t, server.hearts.Load())
		}},
		{"without subscriptions a favorite artist is a heart", func(t *testing.T, ctx context.Context) {
			m, store, server, _ := syncedFavorites(t)
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "ar", boolPtr(true), nil))
			require.Equal(t, []string{"ar"}, followedIDs(t, m))
			accountHasIt(t, store)
			syncOff(t, m, "srv")
			assert.Empty(t, followedIDs(t, m))
			likes := server.favCalls
			periodicCheck(t, m)
			assert.Equal(t, likes, server.favCalls, "nothing is asked")
		}},
		// Off clears the library's hearts and keeps ratings, and every client hears it
		// once; on again returns the app's own hearts to send.
		{"off and on", func(t *testing.T, ctx context.Context) {
			s := testenv.NewSteps(t)
			m, store, server, marks := syncedFavorites(s.T)
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
			accountHasIt(s.T, store)
			require.ElementsMatch(s, []string{"t0", "t1", "al"}, favoriteIDs(s, m))
			var mu sync.Mutex
			var queued [][]string
			m.StartCatalogs(ctx, CatalogHooks{TracksMarked: func(_ context.Context, lib string, ids []string, favorite bool) {
				mu.Lock()
				defer mu.Unlock()
				if lib == "srv" && !favorite {
					queued = append(queued, slices.Sorted(slices.Values(ids)))
				}
			}})
			before, err := m.get("srv")
			require.NoError(s, err)
			off := func() []MarkRef {
				send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
				require.NoError(s, err)
				return send
			}

			s.Step("off clears the hearts, with one event per kind however many there are")
			assert.Empty(s, off())
			assert.Empty(s, favoriteIDs(s, m))
			got := marks()
			for _, e := range got {
				if ids, ok := e["ids"].([]string); ok {
					slices.Sort(ids)
				}
			}
			assert.ElementsMatch(s, []map[string]any{
				{"library": "srv", "kind": source.ItemTrack, "ids": []string{"t0", "t1"}, "favorite": false},
				{"library": "srv", "kind": source.ItemAlbum, "ids": []string{"al"}, "favorite": false},
				{"library": "srv", "reset": true},
			}, got)
			mu.Lock()
			assert.Equal(s, [][]string{{"t0", "t1"}}, queued)
			mu.Unlock()

			s.Step("ratings, other settings and the running source stay")
			t2, err := store.Track(ctx, "srv", "t2")
			require.NoError(s, err)
			assert.Equal(s, 3, t2.Rating)
			lib, err := m.Library(ctx, "srv")
			require.NoError(s, err)
			assert.Equal(s, false, lib.Config[source.ConfigSyncFavorites])
			assert.Equal(s, "http://a", lib.Config["url"])
			assert.False(s, m.SyncFavorites("srv"))
			after, err := m.get("srv")
			require.NoError(s, err)
			assert.Same(s, before.(*catalogServer), after.(*catalogServer), "the source isn't rebuilt")

			s.Step("asking for off again publishes nothing")
			n := len(marks())
			off()
			assert.Len(s, marks(), n)

			s.Step("the option survives a restart")
			next := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) {
				return server, nil
			}}, source.Env{Secrets: noSecrets{}})
			s.Cleanup(next.Close)
			require.NoError(s, next.Load(ctx))
			assert.False(s, next.SyncFavorites("srv"), "known before the build is done")
			next.awaitAll(ctx)
			assert.Equal(s, boolPtr(false), syncOption(s, next, "srv"))

			s.Step("on again returns the app's own hearts to send, and only once")
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t0", boolPtr(true), nil))
			send, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
			require.NoError(s, err)
			assert.Equal(s, []MarkRef{{Kind: source.ItemTrack, ID: "t0"}}, send)
			assert.True(s, m.SyncFavorites("srv"))
			assert.Equal(s, []string{"t0"}, favoriteIDs(s, m), "the service's likes wait for the refresh")
			send, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(true)})
			require.NoError(s, err)
			assert.Empty(s, send, "the same value does nothing")
		}},
		// A clear that fails leaves sync off; asking for off again finishes it.
		{"again finishes a failed clear", func(t *testing.T, ctx context.Context) {
			m, store, _, marks := syncedFavorites(t)
			_, err := store.db.ExecContext(ctx, `CREATE TRIGGER no_clear BEFORE UPDATE OF favorite ON marks
				BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
			require.NoError(t, err)

			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
			require.Error(t, err)
			require.NotEmpty(t, favoriteIDs(t, m))
			assert.NotContains(t, marks(), map[string]any{"library": "srv", "reset": true})

			_, err = store.db.ExecContext(ctx, "DROP TRIGGER no_clear")
			require.NoError(t, err)
			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
			require.NoError(t, err)
			assert.Empty(t, favoriteIDs(t, m))
			assert.Contains(t, marks(), map[string]any{"library": "srv", "reset": true})
			assert.False(t, m.SyncFavorites("srv"))
		}},
		{"a refresh applies likes only when synced", func(t *testing.T, ctx context.Context) {
			t.Run("synced", func(t *testing.T) {
				m, _, server, _ := syncedFavorites(t)
				m.StartCatalogs(ctx, CatalogHooks{})
				server.set(func() {
					server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t0"}, {ID: "t1"}}, Albums: []source.Album{{ID: "al"}}}
				})

				require.NoError(t, m.RefreshFavorites(ctx, "srv"))
				assert.ElementsMatch(t, []string{"t0", "t1", "al"}, favoriteIDs(t, m))
			})
			t.Run("not synced", func(t *testing.T) {
				server := newCatalogServer(3)
				server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t2"}}}
				m, store := catalogManager(t, server)
				m.StartCatalogs(ctx, CatalogHooks{})

				require.NoError(t, m.RefreshFavorites(ctx, "srv"))
				server.set(func() { assert.Zero(t, server.favCalls, "the service isn't asked") })
				var n int
				require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM marks WHERE favorite = 1").Scan(&n))
				assert.Zero(t, n)
			})
		}},
		// The service's likes read before Sync favorites went off aren't written
		// after it.
		{"a late refresh writes nothing", func(t *testing.T, ctx context.Context) {
			server := newCatalogServer(2)
			server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t0"}}}
			slow := &slowFavorites{catalogServer: server}
			m, _ := catalogManagerOf(t, server, slow)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			slow.entered, slow.release = make(chan struct{}), make(chan struct{})
			m.StartCatalogs(ctx, CatalogHooks{})

			refreshed := make(chan error, 1)
			go func() { refreshed <- m.RefreshFavorites(ctx, "srv") }()
			<-slow.entered
			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
			require.NoError(t, err)
			close(slow.release)

			require.NoError(t, <-refreshed)
			assert.Empty(t, favoriteIDs(t, m))
		}},
		// A heart that was waiting to be sent when the likes were read can be missing
		// from them; once it has gone out it is no longer pending, and the refresh
		// must not take it off.
		{"a late refresh keeps a sent heart", func(t *testing.T, ctx context.Context) {
			server := newCatalogServer(3)
			server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}}}
			slow := &slowFavorites{catalogServer: server}
			m, store := catalogManagerOf(t, server, slow)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			slow.entered, slow.release = make(chan struct{}), make(chan struct{})
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t2", boolPtr(true), nil))
			_, err = store.db.ExecContext(ctx, "UPDATE marks SET changed_at = changed_at - 60")
			require.NoError(t, err)
			var sending atomic.Bool
			sending.Store(true)
			m.StartCatalogs(ctx, CatalogHooks{Pending: func(_, _, id string) bool { return id == "t2" && sending.Load() }})

			refreshed := make(chan error, 1)
			go func() { refreshed <- m.RefreshFavorites(ctx, "srv") }()
			<-slow.entered
			sending.Store(false)
			close(slow.release)

			require.NoError(t, <-refreshed)
			assert.ElementsMatch(t, []string{"t1", "t2"}, favoriteIDs(t, m))
		}},
		// An option is shown and taken only by a library it applies to.
		{"refused where it doesn't apply", func(t *testing.T, ctx context.Context) {
			s := testenv.NewSteps(t)
			m, store, _, _ := syncedFavorites(s.T)
			require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "Local", Enabled: true,
				Config: map[string]any{}}))
			require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "bad", Kind: "broken", Name: "Bad", Enabled: true,
				Config: map[string]any{"url": "http://b"}}))
			m.registry["local"] = func(l source.Library, _ source.Env) (source.Source, error) { return plainSource{l}, nil }
			m.registry["broken"] = func(source.Library, source.Env) (source.Source, error) { return nil, errors.New("no keyring") }
			for _, id := range []string{"loc", "bad"} {
				lib, err := m.Library(ctx, id)
				require.NoError(s, err)
				m.build(lib)
			}
			unchanged := func(ids ...string) {
				for _, id := range ids {
					lib, err := m.Library(ctx, id)
					require.NoError(s, err)
					assert.NotContains(s, lib.Config, source.ConfigSyncFavorites, id)
					assert.NotContains(s, lib.Config, source.ConfigHideAI, id)
				}
			}

			s.Step("the list shows each option only where it applies")
			assert.Equal(s, boolPtr(true), syncOption(s, m, "srv"))
			assert.Nil(s, syncOption(s, m, "loc"))
			assert.Nil(s, hideOption(s, m, "srv"))

			s.Step("a local library, an empty change and a missing filter are refused")
			for name, c := range map[string]struct {
				lib string
				o   Options
			}{
				"local library":          {"loc", Options{SyncFavorites: boolPtr(false)}},
				"nothing given":          {"srv", Options{}},
				"no AI filter to switch": {"srv", Options{HideAI: boolPtr(false)}},
			} {
				_, err := m.SetOptions(ctx, c.lib, c.o)
				assert.Error(s, err, name)
			}
			unchanged("loc", "srv")

			s.Step("a library that failed to build is refused as unavailable")
			_, err := m.SetOptions(ctx, "bad", Options{SyncFavorites: boolPtr(false)})
			require.ErrorIs(s, err, errUnavailable)

			s.Step("the key can't be slipped in through an edit")
			_, err = m.Update(ctx, "srv", "", map[string]any{source.ConfigSyncFavorites: false}, nil)
			require.Error(s, err)
			assert.True(s, m.SyncFavorites("srv"))
			assert.NotEmpty(s, favoriteIDs(s, m))
			unchanged("srv")

			s.Step("a library without favorites hands none out")
			_, err = m.FavoritesFor("loc")
			assert.ErrorContains(s, err, "does not support favorites")
			_, err = m.FavoritesFor("gone")
			assert.Error(s, err)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			tt.run(t, ctx)
		})
	}
}

// Per-library options: their defaults, that they reach the source, and that
// writes made at once keep each other.
func TestLibraryOptions(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"hiding AI is on by default", func(t *testing.T) {
			for name, c := range map[string]struct {
				config map[string]any
				want   bool
			}{
				"nothing stored": {map[string]any{}, true},
				"stored on":      {map[string]any{source.ConfigHideAI: true}, true},
				"stored off":     {map[string]any{source.ConfigHideAI: false}, false},
				"a stray value":  {map[string]any{source.ConfigHideAI: "no"}, true},
			} {
				t.Run(name, func(t *testing.T) {
					m, _, src := aiManager(t, c.config)
					assert.Equal(t, &c.want, hideOption(t, m, "yt"))
					on, n := src.last()
					assert.Equal(t, c.want, on, "the built source is told")
					assert.Equal(t, 1, n)
				})
			}
		}},
		{"setting hide AI", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := t.Context()
			m, store, src := aiManager(s.T, map[string]any{})
			before, err := m.get("yt")
			require.NoError(s, err)

			s.Step("it can't be set through an edit, or with a sync option the library lacks")
			_, err = m.Update(ctx, "yt", "", map[string]any{source.ConfigHideAI: false}, nil)
			require.Error(s, err)
			_, err = m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(false), SyncFavorites: boolPtr(false)})
			require.ErrorIs(s, err, errOwnFavorites)
			assert.Equal(s, boolPtr(true), hideOption(s, m, "yt"), "nothing was applied")

			s.Step("off reaches the running source, is stored and tells every client once")
			var events atomic.Int32
			m.SetPublish(func(string, any) { events.Add(1) })
			m.PublishChanges(ctx)
			events.Store(0)
			send, err := m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(false)})
			require.NoError(s, err, "no sync option is needed")
			assert.Empty(s, send)
			assert.EqualValues(s, 1, events.Load(), "an open window learns of the change, whoever made it")
			on, _ := src.last()
			assert.False(s, on)
			assert.Equal(s, boolPtr(false), hideOption(s, m, "yt"))
			after, err := m.get("yt")
			require.NoError(s, err)
			assert.Same(s, before, after, "the source isn't rebuilt")
			lib, err := m.Library(ctx, "yt")
			require.NoError(s, err)
			assert.Equal(s, false, lib.Config[source.ConfigHideAI])

			s.Step("it survives a restart")
			next := NewManager(store, source.Registry{"ai": func(l source.Library, _ source.Env) (source.Source, error) {
				return &aiSource{plainSource: plainSource{l}}, nil
			}}, source.Env{Secrets: noSecrets{}})
			s.Cleanup(next.Close)
			require.NoError(s, next.Load(ctx))
			next.awaitAll(ctx)
			assert.Equal(s, boolPtr(false), hideOption(s, next, "yt"))

			s.Step("on again reaches the source")
			_, err = m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(true)})
			require.NoError(s, err)
			on, _ = src.last()
			assert.True(s, on)
			assert.Equal(s, boolPtr(true), hideOption(s, m, "yt"))
		}},
		{"an edit's probe knows the metered state", func(t *testing.T) {
			store, err := Open(t.Context(), dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			lib := source.Library{ID: "yt", Kind: "ai", Name: "YT", Enabled: true, Config: map[string]any{}}
			require.NoError(t, store.AddLibrary(t.Context(), lib))
			var mu sync.Mutex
			var metered []bool
			m := NewManager(store, source.Registry{"ai": func(l source.Library, env source.Env) (source.Source, error) {
				mu.Lock()
				defer mu.Unlock()
				metered = append(metered, env.Metered != nil)
				return &aiSource{plainSource: plainSource{l}}, nil
			}}, source.Env{Secrets: noSecrets{}})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(t.Context()))
			m.awaitAll(t.Context())

			mu.Lock()
			metered = nil
			mu.Unlock()
			_, err = m.Update(t.Context(), "yt", "Renamed", nil, nil)
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, metered, "the edit builds a probe")
			assert.NotContains(t, metered, false, "a probe that shares the checks' state must know the connection too")
		}},
		{"metered waits for the connection", func(t *testing.T) {
			m, _, _ := aiManager(t, map[string]any{})
			release := make(chan struct{})
			answer := make(chan bool, 1)
			go func() { answer <- m.env.Metered() }()
			select {
			case <-answer:
				t.Fatal("answered before the catalogs were started")
			case <-time.After(50 * time.Millisecond):
			}
			m.StartCatalogs(t.Context(), CatalogHooks{WatchMetered: func(ctx context.Context, on func(bool)) bool {
				<-release
				return true
			}})
			select {
			case <-answer:
				t.Fatal("answered before the state was known")
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			select {
			case metered := <-answer:
				assert.True(t, metered)
			case <-time.After(testenv.Wait):
				t.Fatal("no answer once the state is known")
			}
		}},
		{"preferring songs is on by default", func(t *testing.T) {
			ctx := t.Context()
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "songs", Name: "YT", Enabled: true, Config: map[string]any{}}))
			var told []bool
			registry := source.Registry{"songs": func(l source.Library, _ source.Env) (source.Source, error) {
				return songSource{plainSource{l}, &told}, nil
			}}
			open := func() (*Manager, *bool) {
				m := NewManager(store, registry, source.Env{Secrets: noSecrets{}})
				t.Cleanup(m.Close)
				require.NoError(t, m.Load(ctx))
				m.awaitAll(ctx)
				infos, err := m.List(ctx)
				require.NoError(t, err)
				return m, infos[len(infos)-1].PreferSongs
			}

			m, on := open()
			assert.Equal(t, boolPtr(true), on)
			_, err = m.Update(ctx, "yt", "", map[string]any{source.ConfigPreferSongs: false}, nil)
			require.Error(t, err, "it is an option of the running source, not an edit")
			_, err = m.SetOptions(ctx, "yt", Options{PreferSongs: boolPtr(false)})
			require.NoError(t, err)
			assert.Equal(t, []bool{true, false}, told)

			_, on = open()
			assert.Equal(t, boolPtr(false), on, "it survives a restart")
			assert.Equal(t, []bool{true, false, false}, told)
		}},
		{"an option set during an update", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(s, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
			var hold, down atomic.Bool
			ping := make(chan struct{})
			close(ping)
			probing, release := make(chan struct{}), make(chan struct{})
			m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
				if hold.CompareAndSwap(true, false) {
					close(probing)
					<-release
				}
				return &fakeServer{lib: l, down: &down, ping: ping}, nil
			}}, source.Env{Secrets: sinkSecrets{}})
			t.Cleanup(m.Close)
			require.NoError(s, m.Load(ctx))
			m.awaitAll(ctx)

			s.Step("an option changes while the update waits for its probe")
			hold.Store(true)
			done := make(chan error, 1)
			go func() {
				_, err := m.Update(ctx, "lib", "Renamed", map[string]any{"edited": true}, nil)
				done <- err
			}()
			<-probing
			require.NoError(s, m.SetConfig(ctx, "lib", "writeMarks", true))
			require.NoError(s, store.SetEnabled(ctx, "lib", false))
			close(release)
			require.NoError(s, <-done)

			s.Step("both changes are stored")
			lib, err := m.Library(ctx, "lib")
			require.NoError(s, err)
			assert.Equal(s, map[string]any{"edited": true, "writeMarks": true}, lib.Config)
			assert.Equal(s, "Renamed", lib.Name)
			assert.False(s, lib.Enabled)
		}},
		{"options set at once", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
			m := NewManager(store, source.Registry{}, source.Env{})
			t.Cleanup(m.Close)
			want := map[string]any{}
			var wg sync.WaitGroup
			for _, key := range strings.Fields("a b c d e f g h") {
				want[key] = true
				wg.Go(func() { assert.NoError(t, m.SetConfig(ctx, "lib", key, true)) })
			}
			wg.Wait()
			lib, err := m.Library(ctx, "lib")
			require.NoError(t, err)
			assert.Equal(t, want, lib.Config)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A home server that gets another address keeps what only the app holds.
func TestANewServerAddressKeepsTheAppsHearts(t *testing.T) {
	ctx := t.Context()
	m, store, server, _ := syncedFavorites(t)
	server.named = true
	_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t1", boolPtr(true), nil))
	off := &clearRecorder{}
	m.SetOffline(off)

	_, err = m.Update(ctx, "srv", "", map[string]any{"url": "http://elsewhere:4533"}, map[string]string{"password": "pw"})
	require.NoError(t, err)
	refs, err := store.LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, []MarkRef{{source.ItemTrack, "t1"}}, refs)
	var rating int
	require.NoError(t, store.db.QueryRowContext(ctx, "SELECT rating FROM marks WHERE id = 't2'").Scan(&rating))
	assert.Equal(t, 3, rating)
	assert.Empty(t, off.cleared)
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, favoriteIDs(t, m))
}

// accountHasIt leaves the marks as a list of the account's that held them does.
func accountHasIt(t testing.TB, store *Store) {
	t.Helper()
	_, err := store.db.ExecContext(t.Context(), "UPDATE marks SET changed_at = 0")
	require.NoError(t, err)
}
