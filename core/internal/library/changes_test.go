package library

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// usedIndex is a cache that tells a look from a use.
type usedIndex struct {
	Offline
	used *atomic.Int32
}

func (o usedIndex) Cached(context.Context, source.Ref) (player.Stream, bool) {
	o.used.Add(1)
	return player.Stream{}, true
}
func (o usedIndex) Has(_ context.Context, ref source.Ref) (bool, bool) { return ref.ID == "kept", true }
func (o usedIndex) Buffered(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (o usedIndex) Changes() uint64 { return 0 }

func TestAskingWhatCanPlayUsesNoCopy(t *testing.T) {
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(t, &wait, &asked)
	off := usedIndex{used: new(atomic.Int32)}
	m.SetOffline(off)
	m.mu.Lock()
	m.down["srv"] = true
	m.mu.Unlock()

	ctx := context.Background()
	assert.Empty(t, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "kept"}).Code)
	assert.Equal(t, CodeServerUnreachable, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "gone"}).Code)
	assert.False(t, m.Skip(source.Ref{Library: "srv", ID: "kept"}))
	assert.Zero(t, off.used.Load())
}

// listingServer is a catalogServer that also has playlists.
type listingServer struct {
	*catalogServer
	lists   *[]source.Playlist
	listErr *error
}

func (s listingServer) Playlists(context.Context) ([]source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.lists, *s.listErr
}

func (s listingServer) Playlist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{}, source.ErrNotFound
}

// counting is a source that counts how often it is asked about availability.
type counting struct {
	fakeServer
	library, track *atomic.Int32
}

func (c counting) Unavailable() Reason {
	c.library.Add(1)
	return Reason{Code: CodeFolderMissing, Message: "gone"}
}

func (c counting) TrackUnavailable(context.Context, string) Reason {
	c.track.Add(1)
	return Reason{}
}

// A walk and a check name what the open lists show differently now.
func TestChangesAreSaid(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"by a walk", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(3)
			m, store := catalogManager(t, server)
			scan := func(m *Manager) (string, *source.Items) {
				stats, err := m.Scan(ctx, "srv", nil)
				require.NoError(s, err)
				if stats.Changed == nil {
					return "unknown", stats.Items
				}
				return strconv.FormatBool(*stats.Changed), stats.Items
			}
			says := func(m *Manager, changed string, items *source.Items) {
				t.Helper()
				got, named := scan(m)
				assert.Equal(s, changed, got)
				assert.Equal(s, items, named)
			}
			none := &source.Items{Tracks: []string{}, Albums: []string{}, Artists: []string{}}

			s.Step("the first walk changes, and names nothing: the lists came live from the server before")
			says(m, "true", nil)

			s.Step("a walk that reads the same does not")
			says(m, "false", none)

			s.Step("a track's edit names it, and its album where that shows it")
			for _, tc := range []struct {
				edit           func()
				tracks, albums []string
			}{
				{func() { server.tracks[0].Title = "New" }, []string{"t0"}, []string{}},
				{func() { server.tracks[1].Rating = 4 }, []string{"t1"}, []string{}},
				{func() { server.tracks[1].PlayCount = 7 }, []string{"t1"}, []string{}},
				{func() { server.tracks = server.tracks[:2] }, []string{"t2"}, []string{"al"}},
			} {
				server.set(tc.edit)
				says(m, "true", &source.Items{Tracks: tc.tracks, Albums: tc.albums, Artists: []string{}})
				says(m, "false", none)
			}

			s.Step("a new album names its artist too, whose album count it moves")
			server.set(func() {
				refs := []source.ArtistRef{{ID: "ar", Name: "Artist"}}
				server.moreAlbums = []source.Album{{Library: "srv", ID: "al2", Name: "Second", Artist: "Artist", ArtistID: "ar", Artists: refs}}
				server.tracks = append(server.tracks, source.Track{ID: "n", Title: "N", AlbumID: "al2", Album: "Second", ArtistID: "ar", Artist: "Artist", AlbumArtist: "Artist", Artists: refs})
			})
			says(m, "true", &source.Items{Tracks: []string{"n"}, Albums: []string{"al2"}, Artists: []string{"ar"}})

			s.Step("what was stored between two walks is named by the second")
			require.NoError(s, store.AddPlay(ctx, "srv", "t0", 5))
			server.set(func() { server.tracks[0].PlayCount, server.tracks[0].LastPlayed = 1, 5 })
			_, named := scan(m)
			assert.Equal(s, []string{"t0"}, named.Tracks)

			s.Step("a walk after a failed one names what both stored")
			server.set(func() { server.tracks[0].Title, server.pageErr = "Newer", errors.New("boom") })
			_, err := m.Scan(ctx, "srv", nil)
			require.Error(s, err)
			server.set(func() { server.pageErr = nil })
			says(m, "true", &source.Items{Tracks: []string{"t0"}, Albums: []string{}, Artists: []string{}})

			s.Step("too much to name")
			big := newCatalogServer(maxNamed + 1)
			m, _ = catalogManager(t, big)
			says(m, "true", nil)
			big.set(func() {
				for i := range big.tracks {
					big.tracks[i].Year = 1999
				}
			})
			says(m, "true", nil)

			s.Step("playlists count, once they were read before")
			lists, listErr := []source.Playlist{{ID: "p", Name: "Mix", TrackCount: 1}}, error(nil)
			listing := newCatalogServer(3)
			m, _ = catalogManagerOf(t, listing, listingServer{listing, &lists, &listErr})
			says(m, "true", nil)
			says(m, "false", none)
			listing.set(func() { lists[0].TrackCount = 2 })
			says(m, "true", none)
			says(m, "false", none)
			listing.set(func() { listErr = errors.New("boom") })
			says(m, "unknown", none)
		}},
		// The folder watcher names tracks only; the event says what else the lists
		// show differently. Older clients read its added, changed and removed.
		{"by a watched change", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(t, server)
			events := make(chan map[string]any, 8)
			m.SetPublish(func(topic string, data any) {
				if ev, ok := data.(map[string]any); ok && topic == TopicLibraries && ev["type"] == "indexChanged" {
					events <- ev
				}
			})
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)

			s.Step("a new track in a new album")
			require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "new", Name: "New", Tracks: []source.Track{{ID: "x", Title: "X"}}}, true))
			store.Changed("srv", &Delta{Added: []string{"x"}})
			want := map[string]any{"type": "indexChanged", "library": "srv", "added": []string{"x"}, "changed": []string(nil), "removed": []string(nil),
				"items": &source.Items{Tracks: []string{"x"}, Albums: []string{"new"}, Artists: []string{}}}
			assert.Equal(s, want, <-events)

			s.Step("tracks the watcher couldn't name")
			require.NoError(s, store.ApplyPlays(ctx, "srv", []source.Track{{ID: "t1", PlayCount: 3}}))
			store.Changed("srv", nil)
			assert.Equal(s, map[string]any{"type": "indexChanged", "library": "srv",
				"items": &source.Items{Tracks: []string{"t1"}, Albums: []string{}, Artists: []string{}}}, <-events)

			s.Step("a removed library is forgotten")
			require.NoError(s, m.Remove(ctx, "srv"))
			store.Changed("srv", nil)
			assert.NotContains(s, <-events, "items")
		}},
		{"read back by name", func(t *testing.T) {
			ctx := context.Background()
			m, store := catalogManager(t, newCatalogServer(3))
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			require.NoError(t, store.AddServerAlbum(ctx, "srv", source.Album{ID: "off", Name: "Unlisted", Tracks: []source.Track{{ID: "x", Title: "X"}}}, false))

			got, err := store.Items(ctx, "srv", source.Items{Tracks: []string{"t2", "gone"}, Albums: []string{"al", "off", "gone"}, Artists: []string{"ar", "gone"}})
			require.NoError(t, err)
			require.Len(t, got.Tracks, 1)
			assert.Equal(t, "Track 2", got.Tracks[0].Title)
			require.Len(t, got.Albums, 1, "an album off the album list is in no list")
			assert.Equal(t, 3, got.Albums[0].TrackCount)
			require.Len(t, got.Artists, 1)
			assert.Equal(t, 1, got.Artists[0].AlbumCount)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
