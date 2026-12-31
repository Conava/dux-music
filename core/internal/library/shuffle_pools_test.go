package library

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// a source that draws its own random tracks, as a local folder or a Subsonic server does
type randomSource struct {
	fakeServer
	n int
}

func (s randomSource) TrackCount(context.Context) (int, error) { return s.n, nil }
func (s randomSource) RandomTracks(_ context.Context, n int) ([]source.Track, error) {
	var out []source.Track
	for i := 0; i < min(n, s.n); i++ {
		out = append(out, source.Track{Library: s.lib.ID, ID: fmt.Sprint(i)})
	}
	return out, nil
}

// Which libraries a shuffle draws from.
func TestShufflePools(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A shuffle over everything draws from a local library, a server and a library
		// whose catalog is only synced into the store, in proportion to their tracks.
		{"synced catalogs too", func(t *testing.T) {
			ctx := context.Background()
			store := serverStore(t)
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "rand", Name: "Local", Enabled: true}))
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "sub", Kind: "rand", Name: "Subsonic", Enabled: true}))
			var tracks []source.Track
			for i := 0; i < 100; i++ {
				tracks = append(tracks, source.Track{Library: "srv", ID: fmt.Sprint("t", i), Title: "T", AlbumID: "al", ArtistID: "ar", Artist: "A", Album: "Al"})
			}
			put(t, store, 1, []source.Artist{{Library: "srv", ID: "ar", Name: "A"}}, []source.Album{{Library: "srv", ID: "al", Name: "Al", Artist: "A", ArtistID: "ar"}}, tracks)
			require.NoError(t, store.SetCatalogSynced(ctx, "srv", "stamp"))
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "none", Kind: "catalogonly", Name: "No account", Enabled: true}))

			counts := map[string]int{"loc": 100, "sub": 100}
			reg := source.Registry{
				"fake": func(l source.Library, _ source.Env) (source.Source, error) { return fakeServer{lib: l}, nil },
				"rand": func(l source.Library, _ source.Env) (source.Source, error) {
					return randomSource{fakeServer{lib: l}, counts[l.ID]}, nil
				},
				"catalogonly": func(l source.Library, _ source.Env) (source.Source, error) { return fakeServer{lib: l}, nil },
			}
			m := NewManager(store, reg, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			m.awaitAll(ctx)

			sh, err := m.ShuffleSource(ctx, "tracks", "")
			require.NoError(t, err)
			seen := map[string]int{}
			for i := 0; i < 300; i++ {
				batch, err := sh.Feed.Next(ctx, 1)
				require.NoError(t, err)
				for _, tr := range batch {
					seen[tr.Library]++
				}
			}
			assert.Greater(t, seen["loc"], 40)
			assert.Greater(t, seen["sub"], 40)
			assert.Greater(t, seen["srv"], 40, "the synced catalog takes part")
			assert.Zero(t, seen["none"], "an unsynced library counts as empty")

			_, err = m.ShuffleSource(ctx, "library", "srv")
			assert.NoError(t, err, "a synced library shuffles as a whole")
			_, err = m.ShuffleSource(ctx, "library", "none")
			assert.Error(t, err, "a library without synced tracks can't")

			infos, err := m.List(ctx)
			require.NoError(t, err)
			for _, info := range infos {
				want := info.ID != "none"
				assert.Equal(t, want, slices.Contains(info.Capabilities, source.CapRandomTracks), info.ID)
			}
		}},
		// A synced catalog that is down, signed out or switched off is left out of the
		// shuffle and of the capability, and comes back when it recovers.
		{"not from those that can't deliver", func(t *testing.T) {
			ctx := context.Background()
			store := serverStore(t)
			ids := []string{"ok", "down", "out", "off"}
			for _, id := range ids {
				require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: "fake", Name: id, Enabled: true}))
				b := store.BeginCatalog(id, 1, 1<<40)
				for i := 0; i < 20; i++ {
					require.NoError(t, b.PutServerTrack(ctx, source.Track{Library: id, ID: fmt.Sprint("t", i), Title: "T", AlbumID: "al", ArtistID: "ar", Artist: "A", Album: "Al"}, false))
				}
				_, err := b.Finish(ctx)
				require.NoError(t, err)
				require.NoError(t, store.SetCatalogSynced(ctx, id, "stamp"))
			}
			m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) { return fakeServer{lib: l}, nil }}, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			m.awaitAll(ctx)

			drawn := func() map[string]int {
				sh, err := m.ShuffleSource(ctx, "tracks", "")
				require.NoError(t, err)
				seen := map[string]int{}
				for i := 0; i < 200; i++ {
					batch, err := sh.Feed.Next(ctx, 1)
					require.NoError(t, err)
					for _, tr := range batch {
						seen[tr.Library]++
					}
				}
				return seen
			}
			shufflable := func() map[string]bool {
				infos, err := m.List(ctx)
				require.NoError(t, err)
				out := map[string]bool{}
				for _, info := range infos {
					out[info.ID] = slices.Contains(info.Capabilities, source.CapRandomTracks)
				}
				return out
			}
			assert.Len(t, drawn(), 4)

			m.mu.Lock()
			m.down["down"] = true
			m.refused["out"] = true
			m.mu.Unlock()
			require.NoError(t, m.SetEnabled(ctx, "off", false))
			seen := drawn()
			assert.Len(t, seen, 1, "only the one that delivers")
			assert.Positive(t, seen["ok"])
			caps := shufflable()
			assert.True(t, caps["ok"])
			assert.False(t, caps["down"])
			assert.False(t, caps["out"])
			assert.False(t, caps["off"])

			m.mu.Lock()
			delete(m.down, "down")
			m.mu.Unlock()
			assert.Positive(t, drawn()["down"], "it comes back when it recovers")
			assert.True(t, shufflable()["down"])
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
