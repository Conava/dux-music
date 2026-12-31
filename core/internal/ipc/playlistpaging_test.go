package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// pagedSource answers a playlist with its first track and ends the rest when
// rest gets a value: nil completes it, an error fails it.
type pagedSource struct {
	onlineSource
	rest chan error

	mu      sync.Mutex
	catalog bool
	wholeID string
}

func (s *pagedSource) CatalogPlaylist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{}, errors.New("a reply must not read fresh")
}

func (s *pagedSource) ReadPlaylist(_ context.Context, id string, catalog bool) (source.Playlist, error) {
	s.wholeID = id
	return source.Playlist{ID: id, Tracks: []source.Track{{ID: "t1"}, {ID: "t2"}}}, nil
}

func (s *pagedSource) Playlists(context.Context) ([]source.Playlist, error) { return nil, nil }
func (s *pagedSource) Playlist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{}, errors.New("the whole list was asked for")
}

func (s *pagedSource) PlaylistFirst(_ context.Context, id string, catalog bool, done func(source.Playlist, error)) (source.Playlist, error) {
	s.mu.Lock()
	s.catalog = catalog
	s.mu.Unlock()
	if s.rest == nil {
		return source.Playlist{ID: id, Tracks: []source.Track{{ID: "t1"}}}, nil
	}
	go func() {
		if err := <-s.rest; err != nil {
			done(source.Playlist{}, err)
			return
		}
		done(source.Playlist{ID: id}, nil)
	}()
	return source.Playlist{ID: id, Partial: true, Tracks: []source.Track{{ID: "t1"}}}, nil
}

// playlistEnd is an event of one of the two playlist topics.
type playlistEnd struct {
	topic string
	data  map[string]string
}

func newPagedRig(t testing.TB) (*Registry, *pagedSource, <-chan playlistEnd) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	src := &pagedSource{rest: make(chan error, 1)}
	src.lib = source.Library{ID: "p", Name: "P"}
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "paged", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"paged": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r := NewRegistry()
	RegisterCatalog(r, deps)
	RegisterLibraries(r, deps)
	events := make(chan playlistEnd, 4)
	deps.Bus.On(ctx, func(topic string, data any) {
		if m, ok := data.(map[string]string); ok {
			events <- playlistEnd{topic, m}
		}
	}, TopicPlaylistLoad, TopicPlaylists)
	return r, src, events
}

// A caller that asks for the first page gets it at once and hears how the rest
// ended, on a topic of its own: the playlist edit topic makes other services
// resync.
func TestAPlaylistReplyCarriesItsFirstPageAndTheRestFollowsAsAnEvent(t *testing.T) {
	s := testenv.NewSteps(t)
	r, src, events := newPagedRig(t)
	rest := src.rest
	get := func(method string, params map[string]any) source.Playlist {
		params["library"], params["id"] = "p", "PL1"
		got := call(s, r, method, params)
		require.Empty(s, got.Error, got.raw)
		var pl source.Playlist
		require.NoError(s, json.Unmarshal(got.Result, &pl))
		return pl
	}
	quiet := func(wait time.Duration) {
		select {
		case ev := <-events:
			require.FailNow(s, "unexpected event", "%v", ev)
		case <-time.After(wait):
		}
	}
	ended := func(kind string) {
		select {
		case ev := <-events:
			assert.Equal(s, playlistEnd{TopicPlaylistLoad, map[string]string{"type": kind, "library": "p", "id": "PL1"}}, ev)
		case <-time.After(testenv.Wait):
			require.FailNow(s, "no "+kind)
		}
	}

	s.Step("without first the reply is the whole list and nothing is published")
	assert.False(s, get("catalog.playlist", map[string]any{}).Partial)
	assert.Equal(s, "PL1", src.wholeID, "read in one piece")
	assert.False(s, get("playlists.get", map[string]any{"first": false}).Partial)
	quiet(50 * time.Millisecond)

	s.Step("a playlist that fits its first page has no partial and no event")
	src.rest = nil
	assert.False(s, get("catalog.playlist", map[string]any{"first": true}).Partial)
	quiet(50 * time.Millisecond)
	src.rest = rest

	s.Step("a longer one answers with its first page and says more is coming")
	for _, method := range []string{"catalog.playlist", "playlists.get"} {
		pl := get(method, map[string]any{"first": true})
		assert.True(s, pl.Partial, method)
		assert.Len(s, pl.Tracks, 1, method)
		assert.Equal(s, method == "catalog.playlist", src.catalog)
		quiet(20 * time.Millisecond)
		rest <- nil
		ended("playlistComplete")
	}

	s.Step("a rest that fails publishes playlistFailed, on the load topic alone")
	get("catalog.playlist", map[string]any{"first": "true"})
	rest <- errors.New("stalled")
	ended("playlistFailed")
	quiet(50 * time.Millisecond)
}
