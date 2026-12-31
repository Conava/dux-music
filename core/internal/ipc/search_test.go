package ipc

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/searches"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// suggester answers "<query> live" once it is let; asked and ended say what reached it.
type suggester struct {
	*syncServer
	let   chan struct{}
	asked chan string
	ended chan error
}

func (s *suggester) SearchSuggestions(ctx context.Context, q string) ([]string, error) {
	s.asked <- q
	select {
	case <-s.let:
		s.ended <- nil
		return []string{q + " live", q}, nil
	case <-ctx.Done():
		s.ended <- ctx.Err()
		return nil, ctx.Err()
	}
}

type searchFixture struct {
	r              *Registry
	server         *suggester
	online, record atomic.Bool
}

func searchSetup(t testing.TB) *searchFixture {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	f := &searchFixture{}
	f.online.Store(true)
	f.record.Store(true)
	f.server = &suggester{syncServer: &syncServer{}, let: make(chan struct{}, 8), asked: make(chan string, 8), ended: make(chan error, 8)}
	libs := library.NewManager(store, source.Registry{"fake": func(lib source.Library, _ source.Env) (source.Source, error) {
		f.server.lib = lib
		return f.server, nil
	}}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	f.r = NewRegistry()
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	scan(*deps, "srv", false)
	recent := searches.Open(filepath.Join(t.TempDir(), "searches.json"))
	RegisterSearch(f.r, deps, SearchDeps{
		Recent: func() *searches.Recent { return recent },
		Online: f.online.Load,
		Record: f.record.Load,
	})
	return f
}

func (f *searchFixture) list(t testing.TB, method, query string) []string {
	t.Helper()
	got := call(t, f.r, method, map[string]any{"query": query})
	require.Empty(t, got.Error, got.raw)
	var out []string
	require.NoError(t, json.Unmarshal(got.Result, &out))
	return out
}

func recv[T any](t testing.TB, c chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(testenv.Wait):
		require.FailNow(t, "nothing came")
	}
	return v
}

func TestOnlineSuggestions(t *testing.T) {
	f := searchSetup(t)
	steps := testenv.NewSteps(t)

	steps.Step("a newer text or a cancel ends the request before it")
	first := make(chan []string, 1)
	go func() { first <- f.list(t, "search.online", "daf") }()
	recv(t, f.server.asked)
	second := make(chan []string, 1)
	go func() { second <- f.list(t, "search.online", "daft") }()
	assert.ErrorIs(steps, recv(t, f.server.ended), context.Canceled, "a newer text cancels the request")
	assert.Empty(steps, recv(t, first))
	recv(t, f.server.asked)
	call(t, f.r, "search.cancel", nil)
	assert.ErrorIs(steps, recv(t, f.server.ended), context.Canceled)
	assert.Empty(steps, recv(t, second))
	f.server.let <- struct{}{}
	assert.Equal(steps, []string{"daft live"}, f.list(t, "search.online", "daft"), "the typed text itself is no suggestion")
	recv(t, f.server.asked)
	recv(t, f.server.ended)

	steps.Step("an answer is dropped when online search is turned off meanwhile")
	got := make(chan []string, 1)
	go func() { got <- f.list(t, "search.online", "punk") }()
	recv(t, f.server.asked)
	f.online.Store(false)
	f.server.let <- struct{}{}
	assert.Empty(steps, recv(t, got))

	steps.Step("nothing is asked when switched off, for one letter or a link")
	assert.Empty(steps, f.list(t, "search.online", "daft"))
	f.online.Store(true)
	assert.Empty(steps, f.list(t, "search.online", "d"))
	assert.Empty(steps, f.list(t, "search.online", "https://youtu.be/dQw4w9WgXcQ"))
	assert.Empty(steps, f.server.asked)
}

func TestSearchHistoryAndTheIndexSuggest(t *testing.T) {
	f := searchSetup(t)
	assert.Equal(t, []string{"Stored album"}, f.list(t, "search.suggest", "stored al"))
	assert.Empty(t, f.list(t, "search.suggest", "s"))

	// searches are kept, and shown, only while history is recorded
	call(t, f.r, "search.remember", map[string]any{"query": "one"})
	f.record.Store(false)
	call(t, f.r, "search.remember", map[string]any{"query": "two"})
	assert.JSONEq(t, `[]`, string(call(t, f.r, "search.recent", nil).Result), "old searches are hidden")
	f.record.Store(true)
	assert.Equal(t, []string{"one"}, f.list(t, "search.recent", ""), "but kept")
	call(t, f.r, "search.remember", map[string]any{"query": "three"})
	call(t, f.r, "search.forget", map[string]any{"query": "one"})
	assert.Equal(t, []string{"three"}, f.list(t, "search.recent", ""))
	call(t, f.r, "search.clear", nil)
	assert.Empty(t, f.list(t, "search.recent", ""))
}
