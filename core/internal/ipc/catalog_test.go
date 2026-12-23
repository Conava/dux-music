package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// syncServer lists one track and turns unreachable when down is set.
type syncServer struct {
	lib  source.Library
	down bool
	// more lists this many tracks besides the first.
	more int
}

func (s *syncServer) Library() source.Library { return s.lib }
func (s *syncServer) Track(context.Context, string) (source.Track, error) {
	return source.Track{}, errors.New("unreachable")
}
func (s *syncServer) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *syncServer) Close() error                                      { return nil }
func (s *syncServer) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{}, nil
}
func (s *syncServer) Artists(context.Context) ([]source.Artist, error) {
	return []source.Artist{{ID: "ar", Name: "Stored artist"}}, s.err()
}
func (s *syncServer) Albums(context.Context, string) ([]source.Album, error) {
	return []source.Album{{ID: "al", Name: "Stored album"}}, s.err()
}
func (s *syncServer) Album(context.Context, string) (source.Album, error) {
	return source.Album{}, s.err()
}
func (s *syncServer) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, s.err()
}
func (s *syncServer) TrackPage(_ context.Context, q source.TrackQuery) (source.TrackPage, error) {
	page := source.TrackPage{Total: 1 + s.more}
	if q.Offset == 0 {
		page.Tracks = []source.Track{{ID: "t", Title: "Stored", AlbumID: "al", Album: "Stored album"}}
		for i := range s.more {
			page.Tracks = append(page.Tracks, source.Track{ID: fmt.Sprintf("t%d", i), AlbumID: "al"})
		}
	}
	return page, s.err()
}
func (s *syncServer) CatalogChanged(context.Context, string) (bool, string, error) {
	return true, "stamp", s.err()
}
func (s *syncServer) CatalogBusy(context.Context) bool { return false }
func (s *syncServer) SetFavorite(context.Context, string, string, bool) error {
	return s.err()
}
func (s *syncServer) Favorites(context.Context) (source.SearchResult, error) {
	return source.SearchResult{}, s.err()
}
func (s *syncServer) err() error {
	if s.down {
		return errors.New("connection refused")
	}
	return nil
}

// dbPath is a fresh library database, copied from one migrated once.
func dbPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", path, func(path string) (*library.Store, error) {
		return library.Open(context.Background(), path)
	})
	return path
}

// ask sends one request to handle and returns its reply.
func ask(t *testing.T, handle func(w *ConnWriter, req Request), method string, params map[string]any) json.RawMessage {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go handle(duxipc.NewConnWriter(a), Request{ID: 1, Method: method, Params: params})
	line := make(chan []byte, 1)
	go func() {
		sc := bufio.NewScanner(b)
		sc.Buffer(nil, 1<<20)
		sc.Scan()
		line <- sc.Bytes()
	}()
	select {
	case data := <-line:
		var reply struct {
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		require.NoError(t, json.Unmarshal(data, &reply), string(data))
		require.Empty(t, reply.Error)
		return reply.Result
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no reply to "+method)
		return nil
	}
}

// Only a scan someone asked for and confirmed may remove most of a server's
// rows: a walk by itself can't tell a deletion from an unmounted disk. The
// ask is an event with what would go, and no failure toast.
func TestOnlyAConfirmedScanTakesAMuchSmallerList(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	server := &syncServer{lib: source.Library{ID: "srv", Name: "Server"}, more: 3}
	libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	var mu sync.Mutex
	var events []map[string]any
	deps.Bus.On(ctx, func(_ string, data any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, data.(map[string]any))
	}, library.TopicLibraries)
	seen := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
	count := func() int {
		n, err := store.TrackCount(ctx, "srv")
		require.NoError(t, err)
		return n
	}
	scan(deps, "srv", false)
	require.Equal(t, 4, count())

	server.more = 0
	SyncCatalog(deps, "srv")
	assert.Equal(t, 4, count())
	scan(deps, "srv", false)
	assert.Equal(t, 4, count(), "nothing goes before the confirmation")
	want := map[string]any{"type": "scanConfirm", "library": "srv", "tracks": 3, "favorites": 0, "empty": false, "shrunk": true}
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(seen(), func(ev map[string]any) bool { return maps.Equal(ev, want) })
	}, testenv.Wait, time.Millisecond)
	for _, ev := range seen() {
		assert.NotEqual(t, "scanFailed", ev["type"])
	}
	scanAs(deps, "srv", false, &library.ClearPending{Tracks: 3})
	assert.Equal(t, 1, count())
}

// Over IPC a synced server can be rescanned, is browsed from the index with
// the server down, and a heart set before a walk is there right after it.
func TestSyncedServerOverIPC(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	server := &syncServer{lib: source.Library{ID: "srv", Name: "Server"}}
	libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	done := make(chan map[string]any, 4)
	deps.Bus.On(ctx, func(_ string, data any) {
		if ev := data.(map[string]any); ev["type"] == "scanDone" {
			done <- ev
		}
	}, library.TopicLibraries)
	libraries := func(w *ConnWriter, req Request) { handleLibraries(ctx, w, req, deps) }
	browse := func(w *ConnWriter, req Request) { handleBrowse(ctx, w, req, deps) }
	marks := func(w *ConnWriter, req Request) { handleMarks(ctx, w, req, deps) }

	ask(t, libraries, "libraries.scan", map[string]any{"library": "srv"})
	select {
	case <-done:
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no scanDone")
	}

	ask(t, marks, "marks.setFavorite", map[string]any{"library": "srv", "kind": "album", "id": "al", "favorite": true})
	server.down = true
	data := ask(t, browse, "browse.albums", map[string]any{"library": "srv"})
	var albums []source.Album
	require.NoError(t, json.Unmarshal(data, &albums))
	require.Len(t, albums, 1)
	assert.Equal(t, "Stored album", albums[0].Name)
	assert.True(t, albums[0].Favorite, "written through")
	data = ask(t, browse, "browse.tracks", map[string]any{"library": "srv"})
	var page source.TrackPage
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Tracks, 1)

	// A failed sync says whether anyone asked for it: only then a toast.
	failed := make(chan bool, 2)
	deps.Bus.On(ctx, func(_ string, data any) {
		if ev := data.(map[string]any); ev["type"] == "scanFailed" {
			failed <- ev["background"].(bool)
		}
	}, library.TopicLibraries)
	SyncCatalog(deps, "srv")
	assert.True(t, <-failed)
	scan(deps, "srv", false)
	assert.False(t, <-failed)
}

// reply is one raw answer: the result, or the error with its code.
type reply struct {
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
	Code   string          `json:"code"`
	raw    string
}

// call sends one request through the registry and returns the answer
// whether it is a result or an error.
func call(t *testing.T, r *Registry, method string, params map[string]any) reply {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go r.route(context.Background(), duxipc.NewConnWriter(a), Request{ID: 1, Method: method, Params: params})
	line := make(chan []byte, 1)
	go func() {
		sc := bufio.NewScanner(b)
		sc.Buffer(nil, 1<<20)
		sc.Scan()
		line <- append([]byte(nil), sc.Bytes()...)
	}()
	select {
	case data := <-line:
		var out reply
		require.NoError(t, json.Unmarshal(data, &out), string(data))
		out.raw = string(data)
		return out
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no reply to "+method)
		return reply{}
	}
}

// memSecrets is a Secrets in memory.
type memSecrets struct {
	mu sync.Mutex
	m  map[string]map[string]string
}

func (s *memSecrets) Get(lib, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[lib][key]
	if !ok {
		return "", source.ErrNoSecret
	}
	return v, nil
}

func (s *memSecrets) Set(lib, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]map[string]string{}
	}
	if s.m[lib] == nil {
		s.m[lib] = map[string]string{}
	}
	s.m[lib][key] = value
	return nil
}

func (s *memSecrets) Delete(lib string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, lib)
	return nil
}

// plainSource is a library with nothing optional.
type plainSource struct{ lib source.Library }

func (s *plainSource) Library() source.Library { return s.lib }
func (s *plainSource) Track(context.Context, string) (source.Track, error) {
	return source.Track{}, errors.New("unused")
}
func (s *plainSource) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *plainSource) Close() error                                      { return nil }

// onlineSource answers every discovery interface; fail makes them all fail.
type onlineSource struct {
	plainSource
	fail error
	// asked records the last id and count a call received.
	askedID string
	askedN  int
	shelf   source.Shelf
	// prio is the priority the last album or recommendations call ran at.
	prio source.Priority
	// seeAll records whether the last shelf read came from a "See all" page.
	seeAll atomic.Bool
	// checks counts CheckMarkedAI calls; checked says a late verdict came in.
	checks  atomic.Int32
	checked atomic.Bool
}

func (s *onlineSource) CatalogSearch(_ context.Context, q string, limit int) (source.CatalogResult, error) {
	s.askedN = limit
	if s.fail != nil {
		return source.CatalogResult{}, s.fail
	}
	return source.CatalogResult{Albums: []source.Album{{ID: "al", Name: "Found " + q}}}, nil
}
func (s *onlineSource) CatalogAlbum(ctx context.Context, id string) (source.Album, error) {
	s.askedID, s.prio = id, source.PriorityOf(ctx)
	return source.Album{ID: id, Name: "Live", Tracks: []source.Track{{ID: "t1", Title: "One"}}}, s.fail
}
func (s *onlineSource) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	return source.ArtistPage{Artist: source.Artist{ID: id}}, s.fail
}
func (s *onlineSource) CatalogArtistAlbums(_ context.Context, id, section string) ([]source.Album, error) {
	s.askedID = id + "/" + section
	return nil, s.fail
}
func (s *onlineSource) CatalogPlaylist(_ context.Context, id string) (source.Playlist, error) {
	return source.Playlist{ID: id}, s.fail
}
func (s *onlineSource) Recommendations(ctx context.Context) ([]source.Shelf, error) {
	s.prio = source.PriorityOf(ctx)
	return []source.Shelf{{ID: "f", Title: "Feed", Items: []source.ShelfItem{{Type: "album", Album: &source.Album{ID: "a"}}}}}, s.fail
}
func (s *onlineSource) Explore(context.Context) (source.ExplorePage, error) {
	return source.ExplorePage{Moods: []source.Category{{ID: "m", Name: "Calm"}}}, s.fail
}
func (s *onlineSource) ExploreCategory(context.Context, string) ([]source.Shelf, error) {
	return nil, s.fail
}
func (s *onlineSource) Radio(_ context.Context, id string, n int) ([]source.Track, error) {
	s.askedID, s.askedN = id, n
	return []source.Track{{ID: id}}, s.fail
}

// CatalogSearchPage pages "q" in two pages of one track, then ends; the
// cursor it was given is recorded.
func (s *onlineSource) CatalogSearchPage(_ context.Context, q, kind, cursor string) (source.CatalogPage, error) {
	s.askedID = kind + "/" + q + "/" + cursor
	if s.fail != nil {
		return source.CatalogPage{}, s.fail
	}
	if cursor == "" {
		return source.CatalogPage{Tracks: []source.Track{{ID: "t1"}}, Cursor: "next"}, nil
	}
	return source.CatalogPage{}, nil
}
func (s *onlineSource) CatalogArtistReleases(_ context.Context, id, sort string) ([]source.Album, error) {
	s.askedID = id + "/" + sort
	return []source.Album{{ID: "new", Year: 2024}, {ID: "old", Year: 2020}}, s.fail
}

// artistSongCount is how many songs every artist of onlineSource has.
const artistSongCount = 150

// CatalogArtistSongs pages through artistSongCount songs named by their
// position; the arguments it was given are recorded.
func (s *onlineSource) CatalogArtistSongs(_ context.Context, id, sort string, offset, limit int) ([]source.Track, int, error) {
	s.askedID = fmt.Sprintf("%s/%s/%d/%d", id, sort, offset, limit)
	if s.fail != nil {
		return nil, 0, s.fail
	}
	if offset > artistSongCount {
		return nil, 0, errors.New("invalid cursor")
	}
	end := min(offset+limit, artistSongCount)
	var page []source.Track
	for i := offset; i < end; i++ {
		page = append(page, source.Track{ID: fmt.Sprint("s", i)})
	}
	if end == artistSongCount {
		return page, -1, nil
	}
	return page, end, nil
}

// HomeShelf answers a mix shelf with an artist and nothing for the others.
// The shared shelf is what the real source caches.
func (s *onlineSource) HomeShelf(ctx context.Context, id string) (source.Shelf, error) {
	s.seeAll.Store(source.IsSeeAll(ctx))
	if id != source.ShelfMixes {
		return source.Shelf{ID: id}, s.fail
	}
	return s.shelf, s.fail
}

// HomeShelfPage answers the discover shelf with one page per cursor: "p1" leads to "p2", which ends the list.
func (s *onlineSource) HomeShelfPage(_ context.Context, id, cursor string) (source.Shelf, error) {
	if id != source.ShelfDiscover || (cursor != "p1" && cursor != "p2") {
		return source.Shelf{}, errors.New("invalid cursor")
	}
	page := source.Shelf{ID: id, Items: []source.ShelfItem{{Type: source.ItemTrack, Track: &source.Track{ID: "t-" + cursor}}}}
	if cursor == "p1" {
		page.Cursor = "p2"
	}
	return page, s.fail
}

// catalogRig is a manager over fake kinds: "online" libraries named A and B
// (B's calls fail) and a "plain" one named C.
type catalogRig struct {
	r       *Registry
	a, b    *onlineSource
	secrets *memSecrets
	libs    *library.Manager
	deps    *Deps
}

func newCatalogRig(t *testing.T) *catalogRig {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	rig := &catalogRig{
		a:       &onlineSource{},
		b:       &onlineSource{fail: source.CodeError{Code: "boom", Message: "it broke"}},
		secrets: &memSecrets{},
	}
	byID := map[string]source.Source{
		"a": rig.a, "b": rig.b, "c": &plainSource{},
	}
	rig.a.lib = source.Library{ID: "a", Name: "A"}
	rig.b.lib = source.Library{ID: "b", Name: "B"}
	for id, name := range map[string]string{"a": "A", "b": "B", "c": "C"} {
		kind := "online"
		if id == "c" {
			kind = "plain"
		}
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: kind, Name: name, Enabled: true}))
	}
	factory := func(lib source.Library, _ source.Env) (source.Source, error) { return byID[lib.ID], nil }
	rig.libs = library.NewManager(store, source.Registry{"online": factory, "plain": factory}, source.Env{Secrets: rig.secrets})
	t.Cleanup(rig.libs.Close)
	require.NoError(t, rig.libs.Load(ctx))
	rig.deps = &Deps{Bus: NewBus(), Libraries: rig.libs, Ctx: ctx}
	rig.r = NewRegistry()
	RegisterCatalog(rig.r, rig.deps)
	return rig
}

// Search asks every library that can search, in library order, and a
// failing one only costs its own entry.
func TestCatalogSearchAnswersForCapableLibrariesOnly(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.search", map[string]any{"query": "x"})
	require.Empty(t, got.Error)
	var entries []map[string]any
	require.NoError(t, json.Unmarshal(got.Result, &entries))
	require.Len(t, entries, 2, "the plain library has no entry")
	assert.Equal(t, "a", entries[0]["library"])
	assert.Len(t, entries[0]["albums"], 1)
	assert.Empty(t, entries[0]["error"])
	assert.Equal(t, "b", entries[1]["library"])
	assert.Equal(t, "it broke", entries[1]["error"])
	assert.Equal(t, "boom", entries[1]["code"])
	assert.Equal(t, 10, rig.a.askedN, "default per kind")
}

func TestCatalogRefusesBadParams(t *testing.T) {
	rig := newCatalogRig(t)
	for name, tc := range map[string]struct {
		method string
		params map[string]any
	}{
		"search without a query":     {"catalog.search", map[string]any{"query": "  "}},
		"search limit zero":          {"catalog.search", map[string]any{"query": "x", "limit": 0.0}},
		"search limit over 50":       {"catalog.search", map[string]any{"query": "x", "limit": 51.0}},
		"album without id":           {"catalog.album", map[string]any{"library": "a", "id": "\x00"}},
		"artist albums no section":   {"catalog.artistAlbums", map[string]any{"library": "a", "id": "x"}},
		"radio limit over 100":       {"catalog.radio", map[string]any{"library": "a", "id": "x", "limit": 101.0}},
		"recommendations no library": {"catalog.recommendations", map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			got := call(t, rig.r, tc.method, tc.params)
			assert.NotEmpty(t, got.Error, got.raw)
		})
	}
}

// A library without the capability answers with a readable error; a
// capable one is asked with the cleaned id.
func TestCatalogCallsNeedTheCapability(t *testing.T) {
	rig := newCatalogRig(t)
	for _, tc := range []struct {
		method string
		params map[string]any
	}{
		{"catalog.album", map[string]any{"library": "c", "id": "x"}},
		{"catalog.artist", map[string]any{"library": "c", "id": "x"}},
		{"catalog.radio", map[string]any{"library": "c", "id": "x"}},
		{"catalog.recommendations", map[string]any{"library": "c"}},
		{"catalog.explore", map[string]any{"library": "c"}},
	} {
		got := call(t, rig.r, tc.method, tc.params)
		assert.Contains(t, got.Error, "does not support", tc.method)
	}

	got := call(t, rig.r, "catalog.album", map[string]any{"library": "a", "id": "x\x00y"})
	require.Empty(t, got.Error)
	assert.Equal(t, "xy", rig.a.askedID)
	assert.Contains(t, string(got.Result), `"tracks"`)

	got = call(t, rig.r, "catalog.radio", map[string]any{"library": "a", "id": "seed"})
	require.Empty(t, got.Error)
	assert.Equal(t, 50, rig.a.askedN, "default radio length")

	got = call(t, rig.r, "catalog.album", map[string]any{"library": "b", "id": "x"})
	assert.Equal(t, "boom", got.Code, "a source's code reaches the reply")
}

// Lists the UI iterates are arrays even when the source had nothing.
func TestCatalogAnswersWithEmptyListsNotNull(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.artistAlbums", map[string]any{"library": "a", "id": "x", "section": "albums"})
	require.Empty(t, got.Error)
	assert.JSONEq(t, `[]`, string(got.Result))
	assert.Equal(t, "x/albums", rig.a.askedID)

	got = call(t, rig.r, "catalog.explore", map[string]any{"library": "a"})
	require.Empty(t, got.Error)
	var page map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(got.Result, &page))
	for _, k := range []string{"charts", "newReleases", "moods", "genres"} {
		assert.NotEqual(t, "null", string(page[k]), k)
	}

	got = call(t, rig.r, "catalog.artist", map[string]any{"library": "a", "id": "x"})
	require.Empty(t, got.Error)
	assert.NotContains(t, string(got.Result), "null")
}

func TestCatalogSearchPagePagesToTheEnd(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.searchPage", map[string]any{"library": "a", "query": " q\x00 ", "type": "tracks"})
	require.Empty(t, got.Error, got.raw)
	var page struct {
		Library, Type, Cursor string
		Items                 []source.Track
	}
	require.NoError(t, json.Unmarshal(got.Result, &page))
	assert.Equal(t, "a", page.Library)
	assert.Equal(t, "tracks", page.Type)
	assert.Equal(t, "next", page.Cursor)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "tracks/q/", rig.a.askedID, "cleaned query, empty first cursor")

	got = call(t, rig.r, "catalog.searchPage", map[string]any{"library": "a", "query": "q", "type": "tracks", "cursor": "next"})
	require.Empty(t, got.Error, got.raw)
	assert.Equal(t, "tracks/q/next", rig.a.askedID, "the cursor goes through as given")
	assert.JSONEq(t, `{"library":"a","type":"tracks","cursor":"","items":[]}`, string(got.Result))

	got = call(t, rig.r, "catalog.searchPage", map[string]any{"library": "b", "query": "q", "type": "albums"})
	assert.Equal(t, "boom", got.Code, "a source's code reaches the reply")
}

func TestCatalogSearchPageRefusesBadParams(t *testing.T) {
	rig := newCatalogRig(t)
	for name, params := range map[string]map[string]any{
		"unknown type":    {"library": "a", "query": "q", "type": "genres"},
		"missing type":    {"library": "a", "query": "q"},
		"empty query":     {"library": "a", "query": " \x00", "type": "tracks"},
		"missing library": {"query": "q", "type": "tracks"},
		"no capability":   {"library": "c", "query": "q", "type": "tracks"},
	} {
		t.Run(name, func(t *testing.T) {
			got := call(t, rig.r, "catalog.searchPage", params)
			assert.NotEmpty(t, got.Error, got.raw)
		})
	}
	got := call(t, rig.r, "catalog.searchPage", map[string]any{"library": "c", "query": "q", "type": "tracks"})
	assert.Contains(t, got.Error, "does not support")
}

func TestCatalogArtistReleasesKeepsTheSourceOrder(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.artistReleases", map[string]any{"library": "a", "id": "ar"})
	require.Empty(t, got.Error, got.raw)
	var albums []source.Album
	require.NoError(t, json.Unmarshal(got.Result, &albums))
	require.Len(t, albums, 2)
	assert.Equal(t, "new", albums[0].ID)
	assert.Equal(t, "ar/newest", rig.a.askedID, "newest is the default")

	got = call(t, rig.r, "catalog.artistReleases", map[string]any{"library": "a", "id": "ar", "sort": "popular"})
	require.Empty(t, got.Error, got.raw)
	assert.Equal(t, "ar/popular", rig.a.askedID)

	got = call(t, rig.r, "catalog.artistReleases", map[string]any{"library": "a", "id": "ar", "sort": "plays"})
	assert.Equal(t, "sort must be newest or popular", got.Error)

	got = call(t, rig.r, "catalog.artistReleases", map[string]any{"library": "c", "id": "ar"})
	assert.Contains(t, got.Error, "does not support")
}

func TestCatalogHomeShelf(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover})
	require.Empty(t, got.Error, got.raw)
	assert.JSONEq(t, `{"id":"discover","title":"","items":[]}`, string(got.Result), "a shelf the account lacks is empty, not an error")

	for name, params := range map[string]map[string]any{
		"unknown id":    {"library": "a", "id": "listen-again"},
		"no capability": {"library": "c", "id": source.ShelfMixes},
	} {
		got = call(t, rig.r, "catalog.homeShelf", params)
		assert.NotEmpty(t, got.Error, name)
	}
}

func TestCatalogHomeShelfTellsTheSourceWhenItIsASeeAllPage(t *testing.T) {
	rig := newCatalogRig(t)
	call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes})
	assert.False(t, rig.a.seeAll.Load())
	call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes, "all": true})
	assert.True(t, rig.a.seeAll.Load())
}

func TestCatalogHomeShelfPagesByCursor(t *testing.T) {
	rig := newCatalogRig(t)
	got := call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover, "cursor": "p1"})
	require.Empty(t, got.Error, got.raw)
	var page source.Shelf
	require.NoError(t, json.Unmarshal(got.Result, &page))
	require.Len(t, page.Items, 1)
	assert.Equal(t, "t-p1", page.Items[0].Track.ID)
	assert.Equal(t, "p2", page.Cursor)

	got = call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover, "cursor": "p2"})
	require.Empty(t, got.Error, got.raw)
	assert.NotContains(t, string(got.Result), "cursor", "the last page names no next one")

	for name, params := range map[string]map[string]any{
		"a cursor the source refuses": {"library": "a", "id": source.ShelfDiscover, "cursor": "nope"},
		"a source that cannot page":   {"library": "c", "id": source.ShelfDiscover, "cursor": "p1"},
		"an unknown shelf":            {"library": "a", "id": "listen-again", "cursor": "p1"},
	} {
		got = call(t, rig.r, "catalog.homeShelf", params)
		assert.NotEmpty(t, got.Error, name)
	}
}

// The source hands out a cached shelf: annotating a reply must not write
// into it, and artist items are annotated like the rest.
func TestCatalogHomeShelfLeavesTheSourceShelfAlone(t *testing.T) {
	rig := newCatalogRig(t)
	shared := source.Shelf{ID: source.ShelfMixes, Items: []source.ShelfItem{
		{Type: source.ItemAlbum, Album: &source.Album{ID: "al"}},
		{Type: source.ItemArtist, Artist: &source.Artist{ID: "ar"}},
	}}
	rig.a.shelf = shared
	stats := &countStats{}
	rig.deps.Stats = stats
	got := call(t, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes})
	require.Empty(t, got.Error, got.raw)
	assert.Equal(t, 1, stats.albums, "the album item is annotated")
	assert.Equal(t, 1, stats.artists, "the artist item is annotated")
	assert.NotSame(t, shared.Items[0].Album, stats.lastAlbum, "a copy was annotated")
	assert.Zero(t, shared.Items[0].Album.PlayCount)
}

// countStats records what annotate was asked to annotate and stamps albums.
type countStats struct {
	albums, artists int
	lastAlbum       *source.Album
}

func (c *countStats) Annotate(v any) {
	switch x := v.(type) {
	case *source.Album:
		c.albums++
		c.lastAlbum = x
		x.PlayCount = 9
	case *source.Artist:
		c.artists++
	}
}

// The cursor is the offset of the next song; every song comes once, and the
// last page ends with an empty cursor.
func TestCatalogArtistSongsPagesByCursor(t *testing.T) {
	rig := newCatalogRig(t)
	type page struct {
		Library string         `json:"library"`
		Cursor  string         `json:"cursor"`
		Items   []source.Track `json:"items"`
	}
	var ids []string
	cursors := []string{}
	for cursor, n := "", 0; n < 5; n++ {
		got := call(t, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar", "sort": "plays", "cursor": cursor})
		require.Empty(t, got.Error, got.raw)
		var p page
		require.NoError(t, json.Unmarshal(got.Result, &p))
		assert.Equal(t, "a", p.Library)
		for _, tr := range p.Items {
			ids = append(ids, tr.ID)
		}
		cursors = append(cursors, p.Cursor)
		if cursor = p.Cursor; cursor == "" {
			break
		}
	}
	assert.Equal(t, []string{"100", ""}, cursors)
	assert.Len(t, ids, artistSongCount)
	assert.Equal(t, "s0", ids[0])
	assert.Equal(t, "s149", ids[artistSongCount-1])
	assert.Equal(t, "ar/plays/100/100", rig.a.askedID)

	got := call(t, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar"})
	require.Empty(t, got.Error, got.raw)
	assert.Equal(t, "ar/newest/0/100", rig.a.askedID, "newest from the start is the default")

	got = call(t, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar", "cursor": "150"})
	require.Empty(t, got.Error, got.raw)
	assert.JSONEq(t, `{"library":"a","cursor":"","items":[]}`, string(got.Result), "a cursor at the end is an empty last page")
}

func TestCatalogArtistSongsRefusesBadRequests(t *testing.T) {
	rig := newCatalogRig(t)
	for name, c := range map[string]struct {
		params map[string]any
		want   string
	}{
		"letters":        {map[string]any{"library": "a", "id": "ar", "cursor": "abc"}, "invalid cursor"},
		"negative":       {map[string]any{"library": "a", "id": "ar", "cursor": "-1"}, "invalid cursor"},
		"too long":       {map[string]any{"library": "a", "id": "ar", "cursor": "99999999"}, "invalid cursor"},
		"padded":         {map[string]any{"library": "a", "id": "ar", "cursor": " 1"}, "invalid cursor"},
		"past the end":   {map[string]any{"library": "a", "id": "ar", "cursor": "151"}, "invalid cursor"},
		"unknown sort":   {map[string]any{"library": "a", "id": "ar", "sort": "popular"}, "sort must be newest or plays"},
		"no id":          {map[string]any{"library": "a"}, "id is required"},
		"no capability":  {map[string]any{"library": "c", "id": "ar"}, ""},
		"source failure": {map[string]any{"library": "b", "id": "ar"}, "it broke"},
	} {
		t.Run(name, func(t *testing.T) {
			rig.a.askedID = ""
			got := call(t, rig.r, "catalog.artistSongs", c.params)
			require.NotEmpty(t, got.Error, got.raw)
			if c.want != "" {
				assert.Equal(t, c.want, got.Error)
			}
			if name != "past the end" {
				assert.Empty(t, rig.a.askedID, "a refused request doesn't reach the source")
			}
		})
	}
	got := call(t, rig.r, "catalog.artistSongs", map[string]any{"library": "c", "id": "ar"})
	assert.Contains(t, got.Error, "does not support")
}

// A browse call for a library that is gone or can't be built answers with a
// code, so the UI can tell a removed library from a real failure.
func TestBrowseErrorsCarryTheirCode(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "locked", Kind: "online", Name: "Locked", Enabled: true}))
	factory := func(source.Library, source.Env) (source.Source, error) {
		return nil, library.Reason{Code: library.CodeKeyringLocked, Message: "The keyring is locked"}
	}
	libs := library.NewManager(store, source.Registry{"online": factory}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterLibraries(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})
	for name, tc := range map[string]struct {
		library, code string
	}{
		"removed library":   {"gone", library.CodeNotFound},
		"library not built": {"locked", library.CodeKeyringLocked},
	} {
		t.Run(name, func(t *testing.T) {
			got := call(t, r, "browse.albums", map[string]any{"library": tc.library})
			assert.NotEmpty(t, got.Error, got.raw)
			assert.Equal(t, tc.code, got.Code, got.raw)
		})
	}
}

// A page the user opened goes ahead of background loads at the service's rate
// limit, a request marked prefetch goes behind everything.
func TestRequestsRunAtThePriorityOfTheirKind(t *testing.T) {
	rig := newCatalogRig(t)
	for _, tc := range []struct {
		method   string
		params   map[string]any
		want     source.Priority
		wantName string
	}{
		{"catalog.album", map[string]any{"library": "a", "id": "x"}, source.PriorityForeground, "an opened album"},
		{"catalog.album", map[string]any{"library": "a", "id": "x", "prefetch": true}, source.PriorityPrefetch, "a prefetched album"},
		{"catalog.album", map[string]any{"library": "a", "id": "x", "prefetch": "true"}, source.PriorityPrefetch, "a prefetch from the CLI"},
		{"catalog.album", map[string]any{"library": "a", "id": "x", "prefetch": false}, source.PriorityForeground, "prefetch off"},
		{"catalog.recommendations", map[string]any{"library": "a"}, source.PriorityBackground, "home shelves"},
		{"catalog.recommendations", map[string]any{"library": "a", "prefetch": true}, source.PriorityPrefetch, "prefetched home shelves"},
	} {
		got := call(t, rig.r, tc.method, tc.params)
		require.Empty(t, got.Error, got.raw)
		assert.Equal(t, tc.want, rig.a.prio, tc.wantName)
	}
}

func TestRequestPriorityByMethod(t *testing.T) {
	r, _, _ := newPagedRig(t)
	for _, tc := range []struct {
		method string
		params map[string]any
		want   source.Priority
	}{
		{"catalog.search", nil, source.PriorityForeground},
		{"catalog.searchPage", nil, source.PriorityForeground},
		{"catalog.artist", nil, source.PriorityForeground},
		{"catalog.artistSongs", nil, source.PriorityForeground},
		{"catalog.artistReleases", nil, source.PriorityForeground},
		{"catalog.artistAlbums", nil, source.PriorityForeground},
		{"catalog.playlist", nil, source.PriorityForeground},
		{"catalog.explore", nil, source.PriorityForeground},
		{"catalog.category", nil, source.PriorityForeground},
		{"catalog.radio", nil, source.PriorityForeground},
		{"playlists.get", nil, source.PriorityForeground},
		{"catalog.homeShelf", nil, source.PriorityBackground},
		{"catalog.homeShelf", map[string]any{"page": true}, source.PriorityForeground},
		{"catalog.homeShelf", map[string]any{"page": true, "prefetch": true}, source.PriorityPrefetch},
		{"catalog.recommendations", nil, source.PriorityBackground},
		{"catalog.aiMarks", nil, source.PriorityBackground},
		{"playlists.list", nil, source.PriorityBackground},
		{"playlists.update", nil, source.PriorityForeground},
		{"playlists.update", map[string]any{"prefetch": true}, source.PriorityForeground},
		{"libraries.list", nil, source.PriorityBackground},
	} {
		assert.Equal(t, tc.want, r.priority(Request{Method: tc.method, Params: tc.params}), tc.method, tc.params)
	}
}

// MarkedAI says "ai-" tracks are AI at once and "late-" ones unknown until
// CheckMarkedAI has run for them.
func (s *onlineSource) MarkedAI(_ context.Context, q source.AIQuery) source.AIVerdicts {
	var out source.AIVerdicts
	for _, t := range q.Tracks {
		switch {
		case strings.HasPrefix(t.ID, "ai-") || s.checked.Load() && strings.HasPrefix(t.ID, "late-"):
			out.Tracks = append(out.Tracks, t.ID)
		case strings.HasPrefix(t.ID, "late-"):
			out.Unknown = append(out.Unknown, t.ID)
		}
	}
	return out
}

func (s *onlineSource) CheckMarkedAI(ctx context.Context, q source.AIQuery) source.AIVerdicts {
	s.checks.Add(1)
	s.checked.Store(true)
	return s.MarkedAI(ctx, q)
}

func TestAIMarksAnswerAtOnceAndTheLateOnesComeAsAnEvent(t *testing.T) {
	rig := newCatalogRig(t)
	events := make(chan map[string]any, 4)
	rig.deps.Bus.On(t.Context(), func(_ string, data any) { events <- data.(map[string]any) }, TopicCatalogAI)

	got := call(t, rig.r, "catalog.aiMarks", map[string]any{"library": "a", "tracks": []any{
		map[string]any{"id": "ai-1", "artist": "UCx"}, map[string]any{"id": "late-1"}, map[string]any{"id": "clean-1"}}})
	require.Empty(t, got.Error)
	assert.JSONEq(t, `{"tracks":["ai-1"],"artists":[],"pending":true}`, string(got.Result))

	select {
	case ev := <-events:
		assert.Equal(t, "a", ev["library"])
		assert.ElementsMatch(t, []string{"ai-1", "late-1"}, ev["tracks"])
	case <-time.After(testenv.Wait):
		require.FailNow(t, "no event for the late verdict")
	}

	got = call(t, rig.r, "catalog.aiMarks", map[string]any{"library": "a", "tracks": []any{map[string]any{"id": "ai-2"}}})
	assert.JSONEq(t, `{"tracks":["ai-2"],"artists":[],"pending":false}`, string(got.Result))
	select {
	case ev := <-events:
		require.FailNow(t, "an answer with nothing unknown sends no event", "%v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAIMarksRefuseWhatIsNotAMarkerOrBadParams(t *testing.T) {
	rig := newCatalogRig(t)
	assert.NotEmpty(t, call(t, rig.r, "catalog.aiMarks", map[string]any{"library": "c", "tracks": []any{}}).Error)
	assert.NotEmpty(t, call(t, rig.r, "catalog.aiMarks", map[string]any{"library": "a", "tracks": "x"}).Error)
	assert.NotEmpty(t, call(t, rig.r, "catalog.aiMarks", map[string]any{"tracks": []any{}}).Error)
}
