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

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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

func newPagedRig(t *testing.T) (*Registry, *pagedSource, <-chan map[string]string) {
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
	events := make(chan map[string]string, 4)
	deps.Bus.On(ctx, func(_ string, data any) {
		if m, ok := data.(map[string]string); ok {
			events <- m
		}
	}, TopicPlaylistLoad, TopicPlaylists)
	return r, src, events
}

func TestAPlaylistReplyCarriesItsFirstPageAndTheRestFollowsAsAnEvent(t *testing.T) {
	for _, method := range []string{"catalog.playlist", "playlists.get"} {
		t.Run(method, func(t *testing.T) {
			r, src, events := newPagedRig(t)
			got := call(t, r, method, map[string]any{"library": "p", "id": "PL1", "first": true})
			require.Empty(t, got.Error, got.raw)
			var pl source.Playlist
			require.NoError(t, json.Unmarshal(got.Result, &pl))
			assert.True(t, pl.Partial, "more is coming")
			assert.Len(t, pl.Tracks, 1)
			assert.Equal(t, method == "catalog.playlist", src.catalog)
			select {
			case ev := <-events:
				require.FailNow(t, "the event came before the rest was read", "%v", ev)
			case <-time.After(20 * time.Millisecond):
			}

			src.rest <- nil
			select {
			case ev := <-events:
				assert.Equal(t, map[string]string{"type": "playlistComplete", "library": "p", "id": "PL1"}, ev)
			case <-time.After(testenv.Wait):
				require.FailNow(t, "no playlistComplete")
			}
		})
	}
}

func TestAPlaylistWhoseRestFailsPublishesPlaylistFailed(t *testing.T) {
	r, src, events := newPagedRig(t)
	got := call(t, r, "catalog.playlist", map[string]any{"library": "p", "id": "PL1", "first": "true"})
	require.Empty(t, got.Error, got.raw)
	src.rest <- errors.New("stalled")
	select {
	case ev := <-events:
		assert.Equal(t, map[string]string{"type": "playlistFailed", "library": "p", "id": "PL1"}, ev)
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no playlistFailed")
	}
}

func TestACompletePlaylistReplyHasNoPartialAndNoEvent(t *testing.T) {
	r, src, events := newPagedRig(t)
	src.rest = nil
	got := call(t, r, "catalog.playlist", map[string]any{"library": "p", "id": "PL1", "first": true})
	require.Empty(t, got.Error, got.raw)
	assert.NotContains(t, got.raw, "partial")
	select {
	case ev := <-events:
		require.FailNow(t, "unexpected event", "%v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// Without first the reply is the whole list, as it was before first pages
// existed, and nothing is published.
func TestAPlaylistIsReadWholeUnlessTheCallerAsksForItsFirstPage(t *testing.T) {
	r, src, events := newPagedRig(t)
	got := call(t, r, "catalog.playlist", map[string]any{"library": "p", "id": "PL1"})
	require.Empty(t, got.Error, got.raw)
	assert.NotContains(t, got.raw, "partial")
	assert.Equal(t, "PL1", src.wholeID, "read in one piece")
	got = call(t, r, "playlists.get", map[string]any{"library": "p", "id": "PL1", "first": false})
	require.Empty(t, got.Error, got.raw)
	assert.NotContains(t, got.raw, "partial")
	select {
	case ev := <-events:
		require.FailNow(t, "unexpected event", "%v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// The end events have a topic of their own: the playlist edit topic makes
// other services resync.
func TestPlaylistEndEventsLeaveThePlaylistsTopicAlone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := NewBus()
	seen := make(chan string, 4)
	b.On(ctx, func(topic string, _ any) { seen <- topic }, TopicPlaylists, TopicPlaylistLoad)
	deps := Deps{Bus: b}
	src := &pagedSource{rest: make(chan error, 1)}
	src.rest <- nil
	_, err := readPlaylist(ctx, deps, src, "p", "PL1", true, true, nil)
	require.NoError(t, err)
	select {
	case topic := <-seen:
		assert.Equal(t, TopicPlaylistLoad, topic)
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no event")
	}
	select {
	case topic := <-seen:
		require.FailNow(t, "a second event", topic)
	case <-time.After(50 * time.Millisecond):
	}
}
