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

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/searches"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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

func searchSetup(t *testing.T) *searchFixture {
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

func (f *searchFixture) list(t *testing.T, method, query string) []string {
	t.Helper()
	got := call(t, f.r, method, map[string]any{"query": query})
	require.Empty(t, got.Error, got.raw)
	var out []string
	require.NoError(t, json.Unmarshal(got.Result, &out))
	return out
}

func recv[T any](t *testing.T, c chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(testenv.Wait):
		require.FailNow(t, "nothing came")
	}
	return v
}

func TestOnlineSuggestionsStopWhenTheTextChanges(t *testing.T) {
	f := searchSetup(t)
	first := make(chan []string, 1)
	go func() { first <- f.list(t, "search.online", "daf") }()
	recv(t, f.server.asked)

	second := make(chan []string, 1)
	go func() { second <- f.list(t, "search.online", "daft") }()
	assert.ErrorIs(t, recv(t, f.server.ended), context.Canceled, "a newer text cancels the request")
	assert.Empty(t, recv(t, first))

	recv(t, f.server.asked)
	call(t, f.r, "search.cancel", nil)
	assert.ErrorIs(t, recv(t, f.server.ended), context.Canceled)
	assert.Empty(t, recv(t, second))

	f.server.let <- struct{}{}
	assert.Equal(t, []string{"daft live"}, f.list(t, "search.online", "daft"), "the typed text itself is no suggestion")
}

func TestNothingOnlineIsAskedWhenSwitchedOffTooShortOrALink(t *testing.T) {
	f := searchSetup(t)
	assert.Empty(t, f.list(t, "search.online", "d"))
	assert.Empty(t, f.list(t, "search.online", "https://youtu.be/dQw4w9WgXcQ"))
	f.online.Store(false)
	assert.Empty(t, f.list(t, "search.online", "daft"))
	assert.Empty(t, f.server.asked)
}

func TestOwnLibrariesSuggestFromTheirIndex(t *testing.T) {
	f := searchSetup(t)
	assert.Equal(t, []string{"Stored album"}, f.list(t, "search.suggest", "stored al"))
	assert.Empty(t, f.list(t, "search.suggest", "s"))
}

func TestSearchesAreRememberedOnlyWhileHistoryIsRecorded(t *testing.T) {
	f := searchSetup(t)
	call(t, f.r, "search.remember", map[string]any{"query": "one"})
	f.record.Store(false)
	call(t, f.r, "search.remember", map[string]any{"query": "two"})
	f.record.Store(true)
	assert.Equal(t, []string{"one"}, f.list(t, "search.recent", ""))
	call(t, f.r, "search.remember", map[string]any{"query": "three"})
	call(t, f.r, "search.forget", map[string]any{"query": "one"})
	assert.Equal(t, []string{"three"}, f.list(t, "search.recent", ""))
	call(t, f.r, "search.clear", nil)
	assert.Empty(t, f.list(t, "search.recent", ""))
}

func TestAnAnswerIsDroppedWhenOnlineSearchIsTurnedOffMeanwhile(t *testing.T) {
	f := searchSetup(t)
	got := make(chan []string, 1)
	go func() { got <- f.list(t, "search.online", "daft") }()
	recv(t, f.server.asked)
	f.online.Store(false)
	f.server.let <- struct{}{}
	assert.Empty(t, recv(t, got))
}

func TestOldSearchesAreHiddenButKeptWhileHistoryIsOff(t *testing.T) {
	f := searchSetup(t)
	call(t, f.r, "search.remember", map[string]any{"query": "one"})
	f.record.Store(false)
	assert.JSONEq(t, `[]`, string(call(t, f.r, "search.recent", nil).Result))
	f.record.Store(true)
	assert.JSONEq(t, `["one"]`, string(call(t, f.r, "search.recent", nil).Result))
}
