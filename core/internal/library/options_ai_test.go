package library

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// aiSource is a source with an AI filter and nothing else: no favorites.
type aiSource struct {
	plainSource
	mu    sync.Mutex
	calls []bool
}

func (s *aiSource) SetHideAI(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, on)
}

func (s *aiSource) LeaveOutAI(_ context.Context, tracks []source.Track) []source.Track { return tracks }

func (s *aiSource) last() (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return false, 0
	}
	return s.calls[len(s.calls)-1], len(s.calls)
}

func hideOption(t testing.TB, m *Manager, id string) *bool {
	t.Helper()
	infos, err := m.List(t.Context())
	require.NoError(t, err)
	for _, info := range infos {
		if info.ID == id {
			return info.HideAI
		}
	}
	t.Fatalf("no library %s", id)
	return nil
}

func aiManager(t *testing.T, config map[string]any) (*Manager, *Store, *aiSource) {
	t.Helper()
	store, err := Open(t.Context(), dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := source.Library{ID: "yt", Kind: "ai", Name: "YT", Enabled: true, Config: config}
	require.NoError(t, store.AddLibrary(t.Context(), lib))
	src := &aiSource{plainSource: plainSource{lib}}
	m := NewManager(store, source.Registry{"ai": func(l source.Library, _ source.Env) (source.Source, error) { return src, nil }},
		source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(t.Context()))
	m.awaitAll(t.Context())
	return m, store, src
}
