package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/pendingmarks"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/local"
	"github.com/Conava/dux-music/core/internal/testenv"
)

type scanned struct {
	lib  source.Library
	done chan struct{}
}

func (s scanned) Library() source.Library                             { return s.lib }
func (s scanned) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s scanned) StreamURL(context.Context, string) (string, error)   { return "", nil }
func (s scanned) Close() error                                        { return nil }
func (s scanned) Scan(context.Context, func(int, int)) (source.ScanStats, error) {
	close(s.done)
	return source.ScanStats{}, nil
}

// A library added over IPC or the CLI is scanned without a second request.
func TestAddedLibraryIsScanned(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	done := make(chan struct{})
	libs := library.NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return scanned{lib: l, done: done}, nil
	}}, source.Env{})
	t.Cleanup(libs.Close)

	c, peer := net.Pipe()
	t.Cleanup(func() { c.Close(); peer.Close() })
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	handleLibraries(ctx, duxipc.NewConnWriter(c), Request{ID: 1, Method: "libraries.add",
		Params: map[string]any{"kind": "fake", "name": "Music"}}, deps)

	select {
	case <-done:
	case <-time.After(testenv.Wait):
		t.Fatal("the new library wasn't scanned")
	}
}

// A file played by path that a library indexes plays as that library's
// track (cover, now-playing mark); a disabled library or an unknown file
// falls back to the files library.
func TestPlayedPathsMatchLibraryTracks(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	for _, l := range []source.Library{{ID: "on", Enabled: true}, {ID: "off"}} {
		l.Kind, l.Name = "local", l.ID
		require.NoError(t, store.AddLibrary(ctx, l))
		b, err := store.Begin(ctx, l.ID, 1)
		require.NoError(t, err)
		tr := library.IndexedTrack{Path: "/m/" + l.ID + ".flac"}
		tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = l.ID, "t1", "al", "ar"
		require.NoError(t, b.PutTrack(ctx, tr, ""))
		_, err = b.Finish(ctx)
		require.NoError(t, err)
	}

	tests := []struct {
		path string
		want source.Ref
	}{
		{"/m/on.flac", source.Ref{Library: "on", ID: "t1"}},
		{"/m/off.flac", source.Ref{Library: local.FilesLibrary, ID: "/m/off.flac"}},
		{"/elsewhere/x.flac", source.Ref{Library: local.FilesLibrary, ID: "/elsewhere/x.flac"}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			require.Equal(t, tt.want, pathRef(ctx, store, tt.path))
		})
	}
}

// likeServer records the hearts that reach it.
type likeServer struct {
	*syncServer
	mu    sync.Mutex
	liked []string
}

func (s *likeServer) SetFavorite(_ context.Context, kind, id string, fav bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.liked = append(s.liked, fmt.Sprintf("%s:%s:%t", kind, id, fav))
	return nil
}

func (s *likeServer) likes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.liked)
}

func likeDeps(t *testing.T) (Deps, *likeServer) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	server := &likeServer{syncServer: &syncServer{lib: source.Library{ID: "srv", Name: "Server"}}}
	libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	return Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx, Marks: pendingmarks.Open(filepath.Join(t.TempDir(), "marks.json"))}, server
}

// With Sync favorites off a heart stays in the app, and switching it on sends
// the app's hearts to the server.
func TestSyncFavoritesSwitchSendsTheAppsHearts(t *testing.T) {
	deps, server := likeDeps(t)
	ctx := deps.Ctx
	libraries := func(w *ConnWriter, req Request) { handleLibraries(ctx, w, req, deps) }
	marks := func(w *ConnWriter, req Request) { handleMarks(ctx, w, req, deps) }

	data := ask(t, libraries, "libraries.setOptions", map[string]any{"library": "srv", "syncFavorites": false})
	var info library.Info
	require.NoError(t, json.Unmarshal(data, &info))
	require.NotNil(t, info.SyncFavorites)
	assert.False(t, *info.SyncFavorites)

	for _, id := range []string{"a1", "a2"} {
		ask(t, marks, "marks.setFavorite", map[string]any{"library": "srv", "kind": "album", "id": id, "favorite": true})
	}
	assert.Empty(t, server.likes(), "a heart with sync off stays in the app")
	hearts, err := deps.Libraries.Store().LocalFavorites(ctx, "srv")
	require.NoError(t, err)
	assert.Len(t, hearts, 2, "kept in the app's marks")

	data = ask(t, libraries, "libraries.setOptions", map[string]any{"library": "srv", "syncFavorites": "true"})
	require.NoError(t, json.Unmarshal(data, &info))
	assert.True(t, *info.SyncFavorites)
	require.Eventually(t, func() bool { return len(server.likes()) == 2 }, testenv.Wait, 10*time.Millisecond)
	assert.ElementsMatch(t, []string{"album:a1:true", "album:a2:true"}, server.likes())
}

func TestSetOptionsRefusesABadValue(t *testing.T) {
	deps, _ := likeDeps(t)
	for name, params := range map[string]map[string]any{
		"not a bool": {"library": "srv", "syncFavorites": "maybe"},
		"missing":    {"library": "srv"},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			go handleLibraries(deps.Ctx, duxipc.NewConnWriter(a), Request{ID: 1, Method: "libraries.setOptions", Params: params}, deps)
			var reply struct{ Error string }
			require.NoError(t, json.NewDecoder(b).Decode(&reply))
			assert.Contains(t, reply.Error, "syncFavorites")
		})
	}
}

// With Sync favorites off, catalog replies show the app's hearts.
func TestAnnotateOverlaysTheAppsHearts(t *testing.T) {
	deps, _ := likeDeps(t)
	ctx := deps.Ctx
	_, err := deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(false)})
	require.NoError(t, err)
	f, err := deps.Libraries.FavoritesFor("srv")
	require.NoError(t, err)
	require.NoError(t, f.SetFavorite(ctx, "track", "t1", true))

	tracks := []source.Track{{Library: "srv", ID: "t1", Favorite: false}, {Library: "srv", ID: "t2", Favorite: true}}
	annotate(deps, &tracks)
	assert.True(t, tracks[0].Favorite)
	assert.False(t, tracks[1].Favorite, "the service's like doesn't show")
}

// A source hands out values it caches; the app's hearts laid over a reply
// with Sync favorites off must not reach the cache, or they would still show
// once the switch is back on.
func TestOverlayLeavesCachedValuesAlone(t *testing.T) {
	deps, _ := likeDeps(t)
	ctx := deps.Ctx
	_, err := deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(false)})
	require.NoError(t, err)
	f, err := deps.Libraries.FavoritesFor("srv")
	require.NoError(t, err)
	for _, kind := range []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist} {
		require.NoError(t, f.SetFavorite(ctx, kind, "x", true))
	}

	track := source.Track{Library: "srv", ID: "x"}
	album := source.Album{Library: "srv", ID: "x", Tracks: []source.Track{track}}
	artist := source.Artist{Library: "srv", ID: "x"}
	playlist := source.Playlist{Library: "srv", ID: "p", Tracks: []source.Track{track}}
	page := source.ArtistPage{
		Artist: source.Artist{Library: "srv", ID: "y"}, TopTracks: []source.Track{track},
		Sections: []source.ArtistSection{{ID: "s", Albums: []source.Album{album}}}, Related: []source.Artist{artist},
	}
	shelves := []source.Shelf{{ID: "f", Items: []source.ShelfItem{{Type: source.ItemAlbum, Album: &album}}}}
	albums := []source.Album{album}
	tracks := []source.Track{track}
	artists := []source.Artist{artist}
	playlists := []source.Playlist{playlist}
	result := source.CatalogResult{Albums: albums, Tracks: tracks, Artists: artists, Playlists: playlists}
	explore := source.ExplorePage{Charts: shelves, NewReleases: albums}

	snapshot := func() string {
		b, err := json.Marshal([]any{album, playlist, page, shelves, albums, tracks, artists, playlists, result, explore})
		require.NoError(t, err)
		return string(b)
	}
	before := snapshot()
	replies := map[string]func() any{
		"album":     func() any { return albumReply(deps, album) },
		"playlist":  func() any { return playlistReply(deps, playlist) },
		"artist":    func() any { return artistReply(deps, page) },
		"albums":    func() any { return albumsReply(deps, albums) },
		"tracks":    func() any { return trackList(deps, tracks) },
		"artists":   func() any { return artistsReply(deps, artists) },
		"playlists": func() any { return playlistsReply(deps, playlists) },
		"result":    func() any { return resultReply(deps, result) },
		"shelves":   func() any { return shelvesReply(deps, shelves) },
		"explore":   func() any { return exploreReply(deps, explore) },
	}
	for name, reply := range replies {
		got, err := json.Marshal(reply())
		require.NoError(t, err)
		assert.Contains(t, string(got), `"favorite":true`, "%s shows the app's heart", name)
		require.Equal(t, before, snapshot(), "%s left the cached value alone", name)
	}

	_, err = deps.Libraries.SetOptions(ctx, "srv", library.Options{SyncFavorites: new(true)})
	require.NoError(t, err)
	got := artistReply(deps, page)
	assert.False(t, got.TopTracks[0].Favorite, "the service's state shows again")
	assert.False(t, got.Sections[0].Albums[0].Tracks[0].Favorite)
}

// The subfolders switch is an option of the kinds that declare it: it reaches
// their config, and another kind refuses it.
func TestKindOnlyParams(t *testing.T) {
	kinds := map[string][]string{"files": {source.ConfigSubfolders}}
	p := map[string]any{"subfolders": false}
	config := map[string]any{}
	require.NoError(t, kindOnlyParams(kinds, p, config, "files"))
	assert.Equal(t, false, config[source.ConfigSubfolders])

	config = map[string]any{}
	require.Error(t, kindOnlyParams(kinds, p, config, "subsonic"))
	assert.Empty(t, config)

	require.NoError(t, kindOnlyParams(kinds, map[string]any{}, config, "subsonic"))
	assert.Empty(t, config)
}

// emptyServer lists nothing and returns nil slices, as a source with no rows does.
type emptyServer struct{ *syncServer }

func (emptyServer) Artists(context.Context) ([]source.Artist, error) { return nil, nil }
func (emptyServer) Albums(context.Context, string) ([]source.Album, error) {
	return nil, nil
}
func (emptyServer) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}

// An empty browse list is [] on the wire; the UI reads null as a missing reply.
func TestBrowseAnswersEmptyListsAsArrays(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	srv := emptyServer{&syncServer{lib: source.Library{ID: "srv", Name: "Server"}}}
	libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return srv, nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	browse := func(w *ConnWriter, req Request) { handleBrowse(ctx, w, req, deps) }

	for method, want := range map[string]string{
		"browse.artists": `[]`,
		"browse.albums":  `[]`,
		"browse.search":  `{"artists":[],"albums":[],"tracks":[]}`,
	} {
		got := ask(t, browse, method, map[string]any{"library": "srv", "query": "x"})
		assert.JSONEq(t, want, string(got), method)
	}
}
