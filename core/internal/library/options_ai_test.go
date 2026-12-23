package library

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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

func hideOption(t *testing.T, m *Manager, id string) *bool {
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

func TestHidingAIIsOnUnlessTheLibraryHoldsAFalse(t *testing.T) {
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
}

func TestSettingHideAIKeepsTheSourceAndSurvivesARestart(t *testing.T) {
	ctx := t.Context()
	m, store, src := aiManager(t, map[string]any{})
	before, err := m.get("yt")
	require.NoError(t, err)

	send, err := m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(false)})
	require.NoError(t, err, "no sync option is needed")
	assert.Empty(t, send)
	on, _ := src.last()
	assert.False(t, on)
	assert.Equal(t, boolPtr(false), hideOption(t, m, "yt"))
	after, err := m.get("yt")
	require.NoError(t, err)
	assert.Same(t, before, after, "the source isn't rebuilt")
	lib, err := m.Library(ctx, "yt")
	require.NoError(t, err)
	assert.Equal(t, false, lib.Config[source.ConfigHideAI])

	next := NewManager(store, source.Registry{"ai": func(l source.Library, _ source.Env) (source.Source, error) {
		return &aiSource{plainSource: plainSource{l}}, nil
	}}, source.Env{Secrets: noSecrets{}})
	t.Cleanup(next.Close)
	require.NoError(t, next.Load(ctx))
	next.awaitAll(ctx)
	assert.Equal(t, boolPtr(false), hideOption(t, next, "yt"))

	_, err = m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(true)})
	require.NoError(t, err)
	on, _ = src.last()
	assert.True(t, on)
	assert.Equal(t, boolPtr(true), hideOption(t, m, "yt"))
}

func TestHideAIIsRefusedWhereTheSourceHasNoFilter(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := syncedFavorites(t)
	_, err := m.SetOptions(ctx, "srv", Options{HideAI: boolPtr(false)})
	require.Error(t, err)
	lib, err := m.Library(ctx, "srv")
	require.NoError(t, err)
	assert.NotContains(t, lib.Config, source.ConfigHideAI)
	assert.Nil(t, hideOption(t, m, "srv"))
}

func TestHideAIWithSyncFavoritesIsRefusedAsOneWhenSyncDoesntApply(t *testing.T) {
	ctx := t.Context()
	m, _, src := aiManager(t, map[string]any{})
	_, err := m.SetOptions(ctx, "yt", Options{HideAI: boolPtr(false), SyncFavorites: boolPtr(false)})
	require.ErrorIs(t, err, errOwnFavorites)
	_, n := src.last()
	assert.Equal(t, 1, n, "nothing was applied")
	assert.Equal(t, boolPtr(true), hideOption(t, m, "yt"))
}

func TestUpdateRefusesTheHideAIKey(t *testing.T) {
	ctx := t.Context()
	m, _, _ := aiManager(t, map[string]any{})
	_, err := m.Update(ctx, "yt", "", map[string]any{source.ConfigHideAI: false}, nil)
	require.Error(t, err)
	assert.Equal(t, boolPtr(true), hideOption(t, m, "yt"))
}

func TestChangingHideAITellsEveryClient(t *testing.T) {
	m, _, _ := aiManager(t, map[string]any{})
	var events atomic.Int32
	m.SetPublish(func(topic string, data any) { events.Add(1) })
	m.PublishChanges(t.Context())
	events.Store(0)

	_, err := m.SetOptions(t.Context(), "yt", Options{HideAI: boolPtr(false)})
	require.NoError(t, err)
	assert.EqualValues(t, 1, events.Load(), "an open window learns of the change, whoever made it")
}

func TestMeteredIsAskedOnlyOnceTheConnectionIsKnown(t *testing.T) {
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
}

func TestEditingALibraryBuildsItsProbeWithTheMeteredState(t *testing.T) {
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
}
