package cache

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

type remote interface {
	source.Source
	source.Pinger
	source.StreamGate
	source.PlaylistReader
}

// online is the fake server as a service used without an account: a catalog
// and nothing saved, so it never syncs.
type online struct {
	remote
	s *server
	// hidden is what a filter leaves out of an artist's songs unless the
	// reader asks for the whole list.
	hidden atomic.Value
}

func (o *online) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	return source.CatalogResult{}, nil
}
func (o *online) CatalogAlbum(ctx context.Context, id string) (source.Album, error) {
	a, err := o.s.Album(ctx, id)
	a.Name = "Album " + id
	return a, err
}
func (o *online) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	return source.ArtistPage{Artist: source.Artist{ID: id, Name: "Artist " + id}, SongsID: "songs"}, nil
}
func (o *online) CatalogArtistAlbums(context.Context, string, string) ([]source.Album, error) {
	return nil, nil
}
func (o *online) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	return o.s.Playlist(ctx, id)
}
func (o *online) CatalogArtistSongs(ctx context.Context, _, _ string, _, _ int) ([]source.Track, int, error) {
	o.s.mu.Lock()
	defer o.s.mu.Unlock()
	ids := []string{"a", "c", "x"}
	if h, _ := o.hidden.Load().(string); h != "" && !source.IsWhole(ctx) {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == h })
	}
	return o.s.tracks(ids), -1, o.s.err()
}

// ArtistSongsLimited says so of every artist.
func (o *online) ArtistSongsLimited(string) bool { return true }

type gateless interface {
	source.Source
	source.Browser
	source.PlaylistReader
}

// plain is the fake server without a gate, as a user's own.
type plain struct{ gateless }

func (p *plain) Ping(context.Context) (source.ServerInfo, error) {
	s := p.gateless.(*server)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return source.ServerInfo{}, errors.New("HTTP 502")
	}
	return source.ServerInfo{}, nil
}

func (e *env) addPlain(t *testing.T) (string, *server) {
	t.Helper()
	lib, err := e.m.Add(context.Background(), "plain", "Plain", map[string]any{}, nil)
	require.NoError(t, err)
	src, err := e.m.Get(lib.ID)
	require.NoError(t, err)
	e.c.poll = 5 * time.Millisecond
	return lib.ID, src.(*plain).gateless.(*server)
}

// syncing is the fake server with a catalog to sync.
type syncing struct{ *server }

func (syncing) CatalogChanged(context.Context, string) (bool, string, error) { return false, "x", nil }
func (syncing) CatalogBusy(context.Context) bool                             { return false }

func (c *catalog) reads(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listed[id]
}

func (e *env) addOnline(t *testing.T) string {
	t.Helper()
	lib, err := e.m.Add(context.Background(), "online", "Online", map[string]any{}, nil)
	require.NoError(t, err)
	return lib.ID
}

func (e *env) item(t *testing.T, lib, kind, id string) transfer.Item {
	t.Helper()
	st, err := e.c.State(context.Background(), []transfer.Ref{{Library: lib, Kind: kind, ID: id}}, nil)
	require.NoError(t, err)
	return st.Items[0]
}

func (e *env) track(t *testing.T, lib, id string) transfer.Track {
	t.Helper()
	st, err := e.c.State(context.Background(), nil, []source.Ref{{Library: lib, ID: id}})
	require.NoError(t, err)
	return st.Tracks[0]
}

func (e *env) eventually(t *testing.T, want transfer.Item) {
	t.Helper()
	require.EventuallyWithT(t, func(ct *assert.CollectT) { assert.Equal(ct, want, e.item(t, want.Library, want.Kind, want.ID)) },
		testenv.Wait, 5*time.Millisecond)
}

func TestALibraryWithoutAnAccountKeepsAlbumsPlaylistsAndArtists(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)

	s.Step("each kind of rule keeps its tracks and says so, and lets go of them")
	for _, tt := range []struct {
		kind, id, name string
		tracks         []string
	}{
		{KindAlbum, "A1", "Album A1", []string{"a", "b"}},
		{KindPlaylist, "P", "List P", []string{"b", "d"}},
		{KindArtist, "R", "Artist R", []string{"a", "c", "x"}},
	} {
		require.NoError(s, e.c.AddRule(ctx, lib, Rule{Kind: tt.kind, ID: tt.id}))
		e.settle(s.T)
		assert.ElementsMatch(s, tt.tracks, cached(s.T, e.c), tt.kind)
		assert.Equal(s, transfer.Item{Ref: transfer.Ref{Library: lib, Kind: tt.kind, ID: tt.id}, Name: tt.name, State: transfer.Done,
			Done: len(tt.tracks), Total: len(tt.tracks), Limited: tt.kind == KindArtist}, e.item(s.T, lib, tt.kind, tt.id))
		require.NoError(s, e.c.RemoveRule(ctx, lib, Rule{Kind: tt.kind, ID: tt.id}))
		e.settle(s.T)
		assert.Equal(s, transfer.Idle, e.item(s.T, lib, tt.kind, tt.id).State)
	}
	assert.Error(s, e.c.AddRule(ctx, lib, Rule{Kind: KindEverything}), "there is no library to keep")

	s.Step("so has a single track, once it is kept by hand")
	x := transfer.Ref{Library: lib, Kind: source.ItemTrack, ID: "x"}
	assert.Equal(s, transfer.Item{Ref: x, State: transfer.Idle}, e.item(s.T, lib, source.ItemTrack, "x"))
	require.NoError(s, e.c.Keep(ctx, []source.Ref{{Library: lib, ID: "x"}}, true))
	e.settle(s.T)
	assert.Equal(s, transfer.Item{Ref: x, State: transfer.Done, Done: 1, Total: 1}, e.item(s.T, lib, source.ItemTrack, "x"))
	require.NoError(s, e.c.Keep(ctx, []source.Ref{{Library: lib, ID: "x"}}, false))

	s.Step("a playlist of this device has a state too")
	e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) {
		return []source.Track{{Library: e.lib, ID: "a"}, {Library: lib, ID: "x"}}, nil
	}
	require.NoError(s, e.c.AddRule(ctx, "", playlist("mix")))
	e.settle(s.T)
	assert.Equal(s, transfer.Item{Ref: transfer.Ref{Kind: KindPlaylist, ID: "mix"}, State: transfer.Done, Done: 2, Total: 2}, e.item(s.T, "", KindPlaylist, "mix"))
}

func TestStateFollowsTheQueue(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.c.poll = 5 * time.Millisecond
	var mu sync.Mutex
	var seen []transfer.Item
	var at []time.Time
	e.c.notify.Every = 20 * time.Millisecond
	e.c.cfg.Publish = func(topic string, data any) {
		mu.Lock()
		defer mu.Unlock()
		if topic == TopicState {
			at = append(at, time.Now())
			seen = append(seen, data.(transfer.Event).Items...)
		}
	}
	hold := make(chan struct{})
	e.cat.set(func(c *catalog) { c.hold["a"] = hold })
	e.c.Start()
	require.NoError(t, e.c.AddRule(ctx, e.lib, album("A1")))
	ref := transfer.Ref{Library: e.lib, Kind: KindAlbum, ID: "A1"}
	// Once the server has the request: a is Active before its stream is looked up,
	// which the refusal below would still reach.
	require.Eventually(t, func() bool { return e.hits("a") == 1 }, testenv.Wait, time.Millisecond)
	assert.Equal(t, transfer.Active, e.track(t, e.lib, "a").State)
	assert.Equal(t, transfer.Item{Ref: ref, State: transfer.Active, Total: 2}, e.item(t, e.lib, KindAlbum, "A1"))
	assert.Equal(t, transfer.Pending, e.track(t, e.lib, "b").State)
	assert.Equal(t, transfer.Idle, e.track(t, e.lib, "c").State)
	st, err := e.c.Status(context.Background())
	require.NoError(t, err)
	require.NotNil(t, st.Downloading)
	assert.Equal(t, "a", st.Downloading.ID)

	e.cat.set(func(c *catalog) { c.refuse, c.wait = source.ErrBotCheck, time.Hour })
	close(hold)
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Waiting, Code: "botCheck", Done: 1, Total: 2})
	assert.Equal(t, "botCheck", e.track(t, e.lib, "b").Code)
	told := func(it transfer.Item) bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(seen, func(x transfer.Item) bool { return assert.ObjectsAreEqual(it, x) })
	}
	waits := transfer.Item{Ref: ref, State: transfer.Waiting, Code: "botCheck", Done: 1, Total: 2}
	require.Eventually(t, func() bool { return told(waits) }, testenv.Wait, time.Millisecond)
	e.cat.set(func(c *catalog) { c.refuse, c.wait = nil, 0 })
	done := transfer.Item{Ref: ref, State: transfer.Done, Done: 2, Total: 2}
	e.eventually(t, done)
	require.Eventually(t, func() bool { return told(done) }, testenv.Wait, time.Millisecond)
	time.Sleep(200 * time.Millisecond) // the last event
	mu.Lock()
	events := len(at)
	for i := 1; i < events; i++ {
		assert.GreaterOrEqual(t, at[i].Sub(at[i-1]), 18*time.Millisecond)
	}
	mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	assert.Len(t, at, events, "nothing is reported while nothing changes")
	mu.Unlock()
}
