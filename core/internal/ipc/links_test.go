package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// linkServer knows links of the form "svc:<kind>:<id>"; an id "gone" doesn't exist.
type linkServer struct {
	*syncServer
	source.OnlineCatalog
}

func (s *linkServer) ParseLink(link string) (source.LinkTarget, bool) {
	p := strings.Split(link, ":")
	if len(p) != 3 || p[0] != "svc" {
		return source.LinkTarget{}, false
	}
	return source.LinkTarget{Kind: p[1], ID: p[2]}, true
}
func (s *linkServer) ShareLink(kind, id string) (string, bool) {
	return "svc:" + kind + ":" + id, id != "private"
}
func gone(id string) error {
	if id == "gone" {
		return source.ErrNotFound
	}
	return nil
}
func (s *linkServer) Track(_ context.Context, id string) (source.Track, error) {
	return source.Track{Library: "srv", ID: id, Title: "Song", Artist: "Band"}, gone(id)
}
func (s *linkServer) CatalogAlbum(_ context.Context, id string) (source.Album, error) {
	return source.Album{Library: "srv", ID: id, Name: "Record", Artist: "Band", Tracks: []source.Track{{ID: "a1"}, {ID: "a2"}}}, gone(id)
}
func (s *linkServer) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	return source.ArtistPage{Artist: source.Artist{Library: "srv", ID: id, Name: "Band"}, TopTracks: []source.Track{{ID: "top"}}}, gone(id)
}
func (s *linkServer) CatalogPlaylist(_ context.Context, id string) (source.Playlist, error) {
	p := source.Playlist{Library: "srv", ID: id, Name: "Mix", Tracks: []source.Track{{ID: "p1", AlbumID: "x"}, {ID: "p2", AlbumID: "y"}}}
	// an album's own playlist: every track is of the one album
	if strings.HasPrefix(id, "OLAK5uy_") {
		p.Tracks = []source.Track{{ID: "p1", AlbumID: "rec"}, {ID: "p2", AlbumID: "rec"}}
	}
	return p, gone(id)
}

type fakeLinkPlayer struct {
	mu  sync.Mutex
	got []string
}

func (p *fakeLinkPlayer) add(how string, tracks []source.Track) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range tracks {
		how += " " + t.ID
	}
	p.got = append(p.got, how)
}
func (p *fakeLinkPlayer) Play(_ context.Context, t []source.Track, _ int, _ player.Origin) error {
	p.add("play", t)
	return nil
}
func (p *fakeLinkPlayer) Enqueue(_ context.Context, t []source.Track, _ bool) error {
	p.add("queue", t)
	return nil
}

func linkRegistry(t *testing.T, enabled bool) (*Registry, *fakeLinkPlayer, *Bus) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	factory := func(lib source.Library, _ source.Env) (source.Source, error) {
		return &linkServer{syncServer: &syncServer{lib: lib}}, nil
	}
	if enabled {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	}
	libs := library.NewManager(store, source.Registry{"fake": factory}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r, pl := NewRegistry(), &fakeLinkPlayer{}
	RegisterLinks(r, deps, pl)
	return r, pl, deps.Bus
}

func linkAnswer(t *testing.T, r *Registry, method string, params map[string]any) (out struct {
	Kind, Library, Title, Link string
}) {
	t.Helper()
	got := call(t, r, method, params)
	require.Empty(t, got.Error, got.raw)
	require.NoError(t, json.Unmarshal(got.Result, &out))
	return out
}

func TestALinkResolvesToExactlyWhatItNames(t *testing.T) {
	r, _, _ := linkRegistry(t, true)
	for link, want := range map[string][2]string{
		"svc:track:t1":            {"track", "Song"},
		"svc:album:al":            {"album", "Record"},
		"svc:artist:ar":           {"artist", "Band"},
		"svc:playlist:PL1":        {"playlist", "Mix"},
		"svc:playlist:OLAK5uy_al": {"album", "Record"},
	} {
		got := linkAnswer(t, r, "links.resolve", map[string]any{"link": " " + link + " "})
		assert.Equal(t, want, [2]string{got.Kind, got.Title}, link)
		assert.Equal(t, "srv", got.Library, link)
	}
}

func TestALinkThatCannotBeOpenedSaysWhy(t *testing.T) {
	with, _, _ := linkRegistry(t, true)
	without, _, _ := linkRegistry(t, false)
	for _, tt := range []struct {
		r    *Registry
		link string
		code string
	}{
		{with, "svc:track:gone", "linkNotFound"},
		{with, "svc:playlist:gone", "linkNotFound"},
		{with, "https://example.com/x", "linkUnsupported"},
		{with, "", "linkUnsupported"},
		{without, "svc:album:al", "linkNoLibrary"},
		{without, "https://example.com/x", "linkUnsupported"},
	} {
		got := call(t, tt.r, "links.resolve", map[string]any{"link": tt.link})
		assert.Equal(t, tt.code, got.Code, "%s: %s", tt.link, got.raw)
	}
}

func TestOpeningALinkPlaysQueuesOrHandsItToTheWindow(t *testing.T) {
	r, pl, bus := linkRegistry(t, true)
	events := make(chan any, 4)
	bus.On(t.Context(), func(_ string, data any) { events <- data }, TopicUI)

	for _, p := range [][2]string{{"svc:album:al", "play"}, {"svc:playlist:PL1", "queue"}, {"svc:artist:ar", "play"}, {"svc:track:t1", "queue"}, {"svc:track:t2", "open"}} {
		linkAnswer(t, r, "links.open", map[string]any{"link": p[0], "action": p[1]})
	}
	assert.Equal(t, []string{"play a1 a2", "queue p1 p2", "play top", "queue t1", "play t2"}, pl.got)

	linkAnswer(t, r, "links.open", map[string]any{"link": "svc:album:al"})
	select {
	case e := <-events:
		assert.Equal(t, "map[action:openLink]", fmt.Sprint(e))
	case <-time.After(testenv.Wait):
		require.FailNow(t, "the window isn't told")
	}
	// a window that starts for it asks, and gets it once
	assert.Equal(t, "album", linkAnswer(t, r, "links.pending", nil).Kind)
	assert.Equal(t, "", linkAnswer(t, r, "links.pending", nil).Kind)

	got := call(t, r, "links.open", map[string]any{"link": "svc:album:al", "action": "erase"})
	assert.NotEmpty(t, got.Error)
}

func TestShareLinkComesFromTheLibrary(t *testing.T) {
	r, _, _ := linkRegistry(t, true)
	got := linkAnswer(t, r, "links.share", map[string]any{"library": "srv", "kind": "album", "id": "al"})
	assert.Equal(t, "svc:album:al", got.Link)
	assert.NotEmpty(t, call(t, r, "links.share", map[string]any{"library": "srv", "kind": "album", "id": "private"}).Error)
	assert.NotEmpty(t, call(t, r, "links.share", map[string]any{"library": "nope", "kind": "album", "id": "al"}).Error)
}
