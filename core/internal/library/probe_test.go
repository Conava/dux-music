package library

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// loudServer is a server source that may know a track's gain itself.
type loudServer struct {
	*catalogServer
	gain float64
	has  bool
}

func (s loudServer) LoudnessGain(context.Context, string) (float64, bool) { return s.gain, s.has }
func (s loudServer) Silence(context.Context, string) loudness.Silence     { return loudness.Silence{} }

// loudLocal is a source without a server: it measures its own files.
type loudLocal struct{ fakeServer }

func (loudLocal) LoudnessGain(context.Context, string) (float64, bool) { return -3, true }
func (loudLocal) Silence(context.Context, string) loudness.Silence     { return loudness.Silence{} }

// probeOffline answers every stream probe with a fixed gain and no cached copy.
type probeOffline struct {
	Offline
	gain   float64
	probed chan source.Ref
}

func (o probeOffline) Cached(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (o probeOffline) Buffered(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (o probeOffline) ProbedGain(context.Context, source.Ref) (float64, bool) { return 0, false }
func (o probeOffline) Probe(_ context.Context, ref source.Ref) (float64, error) {
	o.probed <- ref
	return o.gain, nil
}

func loudManager(t *testing.T, src func(l source.Library) source.Source, config map[string]any) *Manager {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true, Config: config}))
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return src(l), nil
	}}, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	return m
}

// guessOffline has a copy without a gain when cached is set, and may have
// probed one.
type guessOffline struct {
	probeOffline
	cached bool
	probed *float64
}

func (o guessOffline) Cached(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{URL: "/copy"}, o.cached
}
func (o guessOffline) ProbedGain(context.Context, source.Ref) (float64, bool) {
	if o.probed == nil {
		return 0, false
	}
	return *o.probed, true
}
func (o guessOffline) TypicalGain(context.Context, string) float64 { return -11 }

// fakeServerless is a source without a server.
type fakeServerless struct{ s fakeServer }

func (f fakeServerless) Library() source.Library { return f.s.lib }
func (f fakeServerless) Track(ctx context.Context, id string) (source.Track, error) {
	return f.s.Track(ctx, id)
}
func (f fakeServerless) StreamURL(context.Context, string) (string, error) { return "/music/x", nil }
func (f fakeServerless) Close() error                                      { return nil }

// Where a track's gain comes from when the source has none.
func TestLoudnessGain(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A server's stream is measured unless its source already has the track's
		// gain, which the stream then carries; a library that measures its own files is
		// never probed.
		{"probing skips what has one", func(t *testing.T) {
			for name, tc := range map[string]struct {
				src    func(l source.Library) source.Source
				config map[string]any
				probed bool
			}{
				"server without a gain": {func(l source.Library) source.Source {
					s := newCatalogServer(1)
					s.lib = l
					return loudServer{catalogServer: s}
				}, map[string]any{"url": "http://a"}, true},
				"server with a gain": {func(l source.Library) source.Source {
					s := newCatalogServer(1)
					s.lib = l
					return loudServer{catalogServer: s, gain: -5, has: true}
				}, map[string]any{"url": "http://a"}, false},
				"local library": {func(l source.Library) source.Source {
					return loudLocal{fakeServer{lib: l}}
				}, map[string]any{}, false},
			} {
				t.Run(name, func(t *testing.T) {
					m := loudManager(t, tc.src, tc.config)
					off := probeOffline{gain: -7, probed: make(chan source.Ref, 1)}
					m.SetOffline(off)
					got := make(chan float64, 1)
					m.Probe(context.Background(), source.Ref{Library: "lib", ID: "t0"}, func(g float64) { got <- g })
					if name == "server with a gain" {
						st, err := m.Stream(context.Background(), source.Ref{Library: "lib", ID: "t0"})
						require.NoError(t, err)
						require.NotNil(t, st.GainDB)
						assert.Equal(t, -5.0, *st.GainDB)
					}
					select {
					case g := <-got:
						assert.True(t, tc.probed, "probed")
						assert.Equal(t, -7.0, g)
					case <-time.After(300 * time.Millisecond):
						assert.False(t, tc.probed, "not probed")
					}
				})
			}
		}},
		// A server track with no gain that a measurement can reach comes with the
		// library's typical gain as an estimate, kept apart from a known one.
		{"a stream estimates it", func(t *testing.T) {
			meter := loudness.Find(false)
			if !meter.Available() {
				t.Skip("ffmpeg not installed")
			}
			server := func(has bool) func(l source.Library) source.Source {
				return func(l source.Library) source.Source {
					s := newCatalogServer(1)
					s.lib = l
					return loudServer{catalogServer: s, gain: -5, has: has}
				}
			}
			local := func(l source.Library) source.Source { return fakeServerless{fakeServer{lib: l}} }
			remote := map[string]any{"url": "http://a"}
			for name, tc := range map[string]struct {
				src          func(l source.Library) source.Source
				config       map[string]any
				off          guessOffline
				meter        *loudness.Meter
				known, guess *float64
			}{
				"server without a gain":      {server(false), remote, guessOffline{}, meter, nil, new(-11.0)},
				"server with a gain":         {server(true), remote, guessOffline{}, meter, new(-5.0), nil},
				"probed before":              {server(false), remote, guessOffline{probed: new(-7.0)}, meter, new(-7.0), nil},
				"copy without a gain":        {server(false), remote, guessOffline{cached: true}, meter, nil, new(-11.0)},
				"copy probed before":         {server(false), remote, guessOffline{cached: true, probed: new(-7.0)}, meter, new(-7.0), nil},
				"local library":              {local, map[string]any{}, guessOffline{}, meter, nil, nil},
				"nothing to measure it with": {server(false), remote, guessOffline{}, nil, nil, nil},
			} {
				t.Run(name, func(t *testing.T) {
					m := loudManager(t, tc.src, tc.config)
					m.env.Meter = tc.meter
					m.SetOffline(tc.off)
					st, err := m.Stream(context.Background(), source.Ref{Library: "lib", ID: "t0"})
					require.NoError(t, err)
					assert.Equal(t, tc.known, st.GainDB)
					assert.Equal(t, tc.guess, st.GuessDB)
				})
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
