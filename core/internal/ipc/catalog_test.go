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

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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
func dbPath(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", path, func(path string) (*library.Store, error) {
		return library.Open(context.Background(), path)
	})
	return path
}

// ask sends one request to handle and returns its reply.
func ask(t testing.TB, handle func(w *ConnWriter, req Request), method string, params map[string]any) json.RawMessage {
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

	// Items by id, as an event names them: what is gone is left out.
	data = ask(t, browse, "browse.items", map[string]any{"library": "srv", "tracks": []any{page.Tracks[0].ID, "gone"}, "albums": []any{"al"}})
	var items struct {
		source.SearchResult
		Moves map[string]string `json:"moves"`
	}
	require.NoError(t, json.Unmarshal(data, &items))
	assert.Equal(t, page.Tracks, items.Tracks)
	assert.Equal(t, albums, items.Albums)
	assert.Contains(t, string(data), `"artists":[]`)
	assert.Contains(t, string(data), `"moves":{}`)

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
func call(t testing.TB, r *Registry, method string, params map[string]any) reply {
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

func newCatalogRig(t testing.TB) *catalogRig {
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

// One search over every library, then one kind of it paged to the end; none of
// it while online search is off.
func TestSearchingTheCatalog(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newCatalogRig(t)

	s.Step("every library that can search has its own entry, in library order")
	got := call(s, rig.r, "catalog.search", map[string]any{"query": "x"})
	require.Empty(s, got.Error)
	var entries []map[string]any
	require.NoError(s, json.Unmarshal(got.Result, &entries))
	require.Len(s, entries, 2, "the plain library has no entry")
	assert.Equal(s, "a", entries[0]["library"])
	assert.Len(s, entries[0]["albums"], 1)
	assert.Empty(s, entries[0]["error"])
	assert.Equal(s, 10, rig.a.askedN, "default per kind")

	s.Step("a failing library costs only its own entry")
	assert.Equal(s, "b", entries[1]["library"])
	assert.Equal(s, "it broke", entries[1]["error"])
	assert.Equal(s, "boom", entries[1]["code"])

	s.Step("a page of one kind asks with the cleaned query and names the next page")
	got = call(s, rig.r, "catalog.searchPage", map[string]any{"library": "a", "query": " q\x00 ", "type": "tracks"})
	require.Empty(s, got.Error, got.raw)
	var page struct {
		Library, Type, Cursor string
		Items                 []source.Track
	}
	require.NoError(s, json.Unmarshal(got.Result, &page))
	assert.Equal(s, "a", page.Library)
	assert.Equal(s, "tracks", page.Type)
	assert.Equal(s, "next", page.Cursor)
	require.Len(s, page.Items, 1)
	assert.Equal(s, "tracks/q/", rig.a.askedID, "empty first cursor")

	s.Step("the cursor leads to the last page")
	got = call(s, rig.r, "catalog.searchPage", map[string]any{"library": "a", "query": "q", "type": "tracks", "cursor": "next"})
	require.Empty(s, got.Error, got.raw)
	assert.Equal(s, "tracks/q/next", rig.a.askedID, "the cursor goes through as given")
	assert.JSONEq(s, `{"library":"a","type":"tracks","cursor":"","items":[]}`, string(got.Result))

	s.Step("a source's code reaches the reply")
	got = call(s, rig.r, "catalog.searchPage", map[string]any{"library": "b", "query": "q", "type": "albums"})
	assert.Equal(s, "boom", got.Code)

	s.Step("with online search off no catalog is asked")
	{
		prefs, err := settings.Open(s.TempDir())
		require.NoError(s, err)
		rig.deps.Settings = prefs
		rig.a.askedN = 0
		got := call(s, rig.r, "catalog.search", map[string]any{"query": "x"})
		assert.Equal(s, "onlineSearchOff", got.Code, "a new installation that hasn't answered")
		_, err = prefs.Confirm()
		require.NoError(s, err)
		_, err = prefs.Set(map[string]any{"onlineSearch": false})
		require.NoError(s, err)

		for method, params := range map[string]map[string]any{
			"catalog.search":     {"query": "x"},
			"catalog.searchPage": {"library": "a", "query": "x", "type": "tracks"},
		} {
			got := call(s, rig.r, method, params)
			assert.Equal(s, "online search is turned off", got.Error, method)
			assert.Equal(s, "onlineSearchOff", got.Code, method)
		}
		assert.Zero(s, rig.a.askedN, "the catalog wasn't asked")

		_, err = prefs.Set(map[string]any{"onlineSearch": true})
		require.NoError(s, err)
		require.Empty(s, call(s, rig.r, "catalog.search", map[string]any{"query": "x"}).Error)
		assert.NotZero(s, rig.a.askedN)
	}
}

// What a catalog call can't answer is refused and doesn't reach the source; what it
// can is asked with cleaned input and answers with arrays.
func TestCatalogRefusals(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newCatalogRig(t)
	type params = map[string]any
	const unsupported = "does not support"
	for name, tc := range map[string]struct {
		method string
		params params
		want   string
		asks   bool
	}{
		"search without a query":        {method: "catalog.search", params: params{"query": "  "}},
		"search limit zero":             {method: "catalog.search", params: params{"query": "x", "limit": 0.0}},
		"search limit over 50":          {method: "catalog.search", params: params{"query": "x", "limit": 51.0}},
		"album without id":              {method: "catalog.album", params: params{"library": "a", "id": "\x00"}},
		"artist albums no section":      {method: "catalog.artistAlbums", params: params{"library": "a", "id": "x"}},
		"radio limit over 100":          {method: "catalog.radio", params: params{"library": "a", "id": "x", "limit": 101.0}},
		"recommendations no library":    {method: "catalog.recommendations", params: params{}},
		"album, unsupported":            {method: "catalog.album", params: params{"library": "c", "id": "x"}, want: unsupported},
		"artist, unsupported":           {method: "catalog.artist", params: params{"library": "c", "id": "x"}, want: unsupported},
		"radio, unsupported":            {method: "catalog.radio", params: params{"library": "c", "id": "x"}, want: unsupported},
		"recommendations, unsupported":  {method: "catalog.recommendations", params: params{"library": "c"}, want: unsupported},
		"explore, unsupported":          {method: "catalog.explore", params: params{"library": "c"}, want: unsupported},
		"search page unknown type":      {method: "catalog.searchPage", params: params{"library": "a", "query": "q", "type": "genres"}},
		"search page missing type":      {method: "catalog.searchPage", params: params{"library": "a", "query": "q"}},
		"search page empty query":       {method: "catalog.searchPage", params: params{"library": "a", "query": " \x00", "type": "tracks"}},
		"search page missing library":   {method: "catalog.searchPage", params: params{"query": "q", "type": "tracks"}},
		"search page, unsupported":      {method: "catalog.searchPage", params: params{"library": "c", "query": "q", "type": "tracks"}, want: unsupported},
		"releases unknown sort":         {method: "catalog.artistReleases", params: params{"library": "a", "id": "ar", "sort": "plays"}, want: "sort must be newest or popular"},
		"releases, unsupported":         {method: "catalog.artistReleases", params: params{"library": "c", "id": "ar"}, want: unsupported},
		"songs cursor of letters":       {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "cursor": "abc"}, want: "invalid cursor"},
		"songs negative cursor":         {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "cursor": "-1"}, want: "invalid cursor"},
		"songs cursor too long":         {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "cursor": "99999999"}, want: "invalid cursor"},
		"songs padded cursor":           {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "cursor": " 1"}, want: "invalid cursor"},
		"songs cursor past the end":     {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "cursor": "151"}, want: "invalid cursor", asks: true},
		"songs unknown sort":            {method: "catalog.artistSongs", params: params{"library": "a", "id": "ar", "sort": "popular"}, want: "sort must be newest or plays"},
		"songs without id":              {method: "catalog.artistSongs", params: params{"library": "a"}, want: "id is required"},
		"songs, unsupported":            {method: "catalog.artistSongs", params: params{"library": "c", "id": "ar"}, want: unsupported},
		"songs, the source fails":       {method: "catalog.artistSongs", params: params{"library": "b", "id": "ar"}, want: "it broke"},
		"shelf unknown id":              {method: "catalog.homeShelf", params: params{"library": "a", "id": "listen-again"}},
		"shelf, unsupported":            {method: "catalog.homeShelf", params: params{"library": "c", "id": source.ShelfMixes}},
		"shelf cursor the source hates": {method: "catalog.homeShelf", params: params{"library": "a", "id": source.ShelfDiscover, "cursor": "nope"}},
		"shelf that cannot page":        {method: "catalog.homeShelf", params: params{"library": "c", "id": source.ShelfDiscover, "cursor": "p1"}},
		"shelf unknown id with cursor":  {method: "catalog.homeShelf", params: params{"library": "a", "id": "listen-again", "cursor": "p1"}},
		"AI marks, unsupported":         {method: "catalog.aiMarks", params: params{"library": "c", "tracks": []any{}}},
		"AI marks tracks not a list":    {method: "catalog.aiMarks", params: params{"library": "a", "tracks": "x"}},
		"AI marks without library":      {method: "catalog.aiMarks", params: params{"tracks": []any{}}},
	} {
		s.Run(name, func(s *testing.T) {
			rig.a.askedID = ""
			got := call(s, rig.r, tc.method, tc.params)
			require.NotEmpty(s, got.Error, got.raw)
			assert.Contains(s, got.Error, tc.want)
			if !tc.asks {
				assert.Empty(s, rig.a.askedID, "a refused request doesn's reach the source")
			}
		})
	}

	s.Step("a capable library is asked and answers with lists")
	{

		s.Step("an album is asked for by its cleaned id and answers with tracks")
		got := call(s, rig.r, "catalog.album", map[string]any{"library": "a", "id": "x\x00y"})
		require.Empty(s, got.Error)
		assert.Equal(s, "xy", rig.a.askedID)
		assert.Contains(s, string(got.Result), `"tracks"`)

		s.Step("a radio has a default length")
		got = call(s, rig.r, "catalog.radio", map[string]any{"library": "a", "id": "seed"})
		require.Empty(s, got.Error)
		assert.Equal(s, 50, rig.a.askedN)

		s.Step("a source's code reaches the reply")
		got = call(s, rig.r, "catalog.album", map[string]any{"library": "b", "id": "x"})
		assert.Equal(s, "boom", got.Code)

		s.Step("a section with nothing in it is an empty list")
		got = call(s, rig.r, "catalog.artistAlbums", map[string]any{"library": "a", "id": "x", "section": "albums"})
		require.Empty(s, got.Error)
		assert.JSONEq(s, `[]`, string(got.Result))
		assert.Equal(s, "x/albums", rig.a.askedID)

		s.Step("explore and artist pages carry no null")
		got = call(s, rig.r, "catalog.explore", map[string]any{"library": "a"})
		require.Empty(s, got.Error)
		var page map[string]json.RawMessage
		require.NoError(s, json.Unmarshal(got.Result, &page))
		for _, k := range []string{"charts", "newReleases", "moods", "genres"} {
			assert.NotEqual(s, "null", string(page[k]), k)
		}
		got = call(s, rig.r, "catalog.artist", map[string]any{"library": "a", "id": "x"})
		require.Empty(s, got.Error)
		assert.NotContains(s, string(got.Result), "null")
	}
}

// A home shelf is read, paged and annotated without writing into the source's copy.
func TestReadingAHomeShelf(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newCatalogRig(t)

	s.Step("a shelf the account lacks is empty, not an error")
	got := call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover})
	require.Empty(s, got.Error, got.raw)
	assert.JSONEq(s, `{"id":"discover","title":"","items":[]}`, string(got.Result))

	s.Step("the source is told when the read is for a See all page")
	call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes})
	assert.False(s, rig.a.seeAll.Load())
	call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes, "all": true})
	assert.True(s, rig.a.seeAll.Load())

	s.Step("a cursor reads the next page, which names the one after")
	got = call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover, "cursor": "p1"})
	require.Empty(s, got.Error, got.raw)
	var page source.Shelf
	require.NoError(s, json.Unmarshal(got.Result, &page))
	require.Len(s, page.Items, 1)
	assert.Equal(s, "t-p1", page.Items[0].Track.ID)
	assert.Equal(s, "p2", page.Cursor)

	s.Step("the last page names no next one")
	got = call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfDiscover, "cursor": "p2"})
	require.Empty(s, got.Error, got.raw)
	assert.NotContains(s, string(got.Result), "cursor")

	s.Step("annotating a reply leaves the source's shelf alone")
	{
		shared := source.Shelf{ID: source.ShelfMixes, Items: []source.ShelfItem{
			{Type: source.ItemAlbum, Album: &source.Album{ID: "al"}},
			{Type: source.ItemArtist, Artist: &source.Artist{ID: "ar"}},
		}}
		rig.a.shelf = shared
		stats := &countStats{}
		rig.deps.Stats = stats
		got := call(s, rig.r, "catalog.homeShelf", map[string]any{"library": "a", "id": source.ShelfMixes})
		require.Empty(s, got.Error, got.raw)
		assert.Equal(s, 1, stats.albums, "the album item is annotated")
		assert.Equal(s, 1, stats.artists, "the artist item is annotated")
		assert.NotSame(s, shared.Items[0].Album, stats.lastAlbum, "a copy was annotated")
		assert.Zero(s, shared.Items[0].Album.PlayCount)
	}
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

// An artist page's two lists: the releases, then every song by cursor, where
// the cursor is the offset of the next one.
func TestBrowsingAnArtistsReleasesAndSongs(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newCatalogRig(t)

	s.Step("releases come newest first unless asked otherwise, in the source's order")
	got := call(s, rig.r, "catalog.artistReleases", map[string]any{"library": "a", "id": "ar"})
	require.Empty(s, got.Error, got.raw)
	var albums []source.Album
	require.NoError(s, json.Unmarshal(got.Result, &albums))
	require.Len(s, albums, 2)
	assert.Equal(s, "new", albums[0].ID)
	assert.Equal(s, "ar/newest", rig.a.askedID)
	got = call(s, rig.r, "catalog.artistReleases", map[string]any{"library": "a", "id": "ar", "sort": "popular"})
	require.Empty(s, got.Error, got.raw)
	assert.Equal(s, "ar/popular", rig.a.askedID)

	s.Step("every song comes once and the last page ends with an empty cursor")
	type page struct {
		Library string         `json:"library"`
		Cursor  string         `json:"cursor"`
		Items   []source.Track `json:"items"`
	}
	var ids []string
	cursors := []string{}
	for cursor, n := "", 0; n < 5; n++ {
		got := call(s, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar", "sort": "plays", "cursor": cursor})
		require.Empty(s, got.Error, got.raw)
		var p page
		require.NoError(s, json.Unmarshal(got.Result, &p))
		assert.Equal(s, "a", p.Library)
		for _, tr := range p.Items {
			ids = append(ids, tr.ID)
		}
		cursors = append(cursors, p.Cursor)
		if cursor = p.Cursor; cursor == "" {
			break
		}
	}
	assert.Equal(s, []string{"100", ""}, cursors)
	require.Len(s, ids, artistSongCount)
	assert.Equal(s, "s0", ids[0])
	assert.Equal(s, "s149", ids[artistSongCount-1])
	assert.Equal(s, "ar/plays/100/100", rig.a.askedID)

	s.Step("songs start newest from the top by default")
	got = call(s, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar"})
	require.Empty(s, got.Error, got.raw)
	assert.Equal(s, "ar/newest/0/100", rig.a.askedID)

	s.Step("a cursor at the end is an empty last page")
	got = call(s, rig.r, "catalog.artistSongs", map[string]any{"library": "a", "id": "ar", "cursor": "150"})
	require.Empty(s, got.Error, got.raw)
	assert.JSONEq(s, `{"library":"a","cursor":"","items":[]}`, string(got.Result))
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
	s := testenv.NewSteps(t)
	rig := newCatalogRig(t)
	RegisterLibraries(rig.r, rig.deps)

	s.Step("each method has its priority")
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
		assert.Equal(s, tc.want, rig.r.priority(Request{Method: tc.method, Params: tc.params}), tc.method, tc.params)
	}

	s.Step("the source's call runs at it")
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
		got := call(s, rig.r, tc.method, tc.params)
		require.Empty(s, got.Error, got.raw)
		assert.Equal(s, tc.want, rig.a.prio, tc.wantName)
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
