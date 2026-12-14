package library

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/loudness"
	"github.com/Conava/dux-player/core/internal/player"
	"github.com/Conava/dux-player/core/internal/source"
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

// A server's stream is measured unless its source already has the track's
// gain; a library that measures its own files is never probed.
func TestProbeSkipsOnlyWhatHasAGain(t *testing.T) {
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
			select {
			case g := <-got:
				assert.True(t, tc.probed, "probed")
				assert.Equal(t, -7.0, g)
			case <-time.After(300 * time.Millisecond):
				assert.False(t, tc.probed, "not probed")
			}
		})
	}
}

// A stream carries the gain its source knows.
func TestStreamCarriesTheSourceGain(t *testing.T) {
	m := loudManager(t, func(l source.Library) source.Source {
		s := newCatalogServer(1)
		s.lib = l
		return loudServer{catalogServer: s, gain: -5.5, has: true}
	}, map[string]any{"url": "http://a"})
	st, err := m.Stream(context.Background(), source.Ref{Library: "lib", ID: "t0"})
	require.NoError(t, err)
	require.NotNil(t, st.GainDB)
	assert.Equal(t, -5.5, *st.GainDB)
}
