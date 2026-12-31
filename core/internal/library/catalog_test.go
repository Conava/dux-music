package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func init() { pagePause = 0 }

// catalogServer is a server with a catalog, as far as the Manager can tell.
type catalogServer struct {
	lib source.Library

	mu      sync.Mutex
	tracks  []source.Track
	total   int // what pages report; 0 is len(tracks)
	pageErr error
	failAt  int // page offset that fails with pageErr
	busy    bool
	changed bool
	stamp   string
	stamps  []string // what CatalogChanged was asked
	walks   int      // walks started: Artists calls
	live    atomic.Int32
	hearts  atomic.Int32 // favorites sent to the server
	pingErr error
	// named has Track answer with the listed title instead of "live".
	named bool
	// trackErr fails Track alone; trackHold keeps it waiting until it closes.
	trackErr error
	// trackErrs fails Track for single ids.
	trackErrs map[string]error
	trackHold chan struct{}
	onPage    func()
	// onBusy runs once a walk has read its last page.
	onBusy    func()
	pageCtx   context.Context
	favorite  source.SearchResult
	favErr    error
	favCalls  int
	recent    []source.Track
	recentErr error
	ping      chan struct{}
	// estimated marks pages' Total as a guess; albumTracks is what the album
	// list says it holds.
	estimated   bool
	albumTracks int
	// cut marks the lists as longer than the app reads.
	cut bool
	// reported is a refusal the source ran into by itself.
	reported atomic.Bool
	// albumByID answers Album for ids other than "al"; albumMissing refuses them.
	albumByID    map[string]source.Album
	albumMissing bool
	// moreAlbums are listed besides "al".
	moreAlbums []source.Album
	// favHold, when set, keeps Favorites waiting until it closes; favEntered
	// closes as it starts waiting.
	favHold, favEntered chan struct{}
}

func newCatalogServer(n int) *catalogServer {
	s := &catalogServer{stamp: "s1"}
	for i := range n {
		s.tracks = append(s.tracks, source.Track{ID: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Track %d", i), AlbumID: "al", Album: "Album", ArtistID: "ar",
			Artist: "Artist", AlbumArtist: "Artist", TrackNo: i, Composer: "Bach", Bitrate: 320, Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}}})
	}
	return s
}

func (s *catalogServer) Library() source.Library {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lib
}
func (s *catalogServer) Track(_ context.Context, id string) (source.Track, error) {
	s.live.Add(1)
	s.mu.Lock()
	hold := s.trackHold
	s.mu.Unlock()
	if hold != nil {
		<-hold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := cmp.Or(s.pingErr, s.trackErr, s.trackErrs[id]); err != nil {
		return source.Track{}, err
	}
	title, artist := "live", ""
	for _, t := range s.tracks {
		if s.named && t.ID == id {
			title, artist = t.Title, t.Artist
		}
	}
	return source.Track{Library: s.lib.ID, ID: id, Title: title, Artist: artist}, nil
}
func (s *catalogServer) StreamURL(context.Context, string) (string, error) {
	return "http://srv/x", nil
}
func (s *catalogServer) Close() error { return nil }
func (s *catalogServer) Ping(context.Context) (source.ServerInfo, error) {
	if s.ping != nil {
		<-s.ping
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return source.ServerInfo{}, s.pingErr
}
func (s *catalogServer) Artists(context.Context) ([]source.Artist, error) {
	s.live.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.walks++
	return []source.Artist{{Library: s.lib.ID, ID: "ar", Name: "Artist"}}, nil
}
func (s *catalogServer) Albums(context.Context, string) ([]source.Album, error) {
	s.live.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]source.Album{{Library: s.lib.ID, ID: "al", Name: "Album", Artist: "Artist", ArtistID: "ar", TrackCount: s.albumTracks,
		Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}}}}, s.moreAlbums...), nil
}
func (s *catalogServer) Album(_ context.Context, id string) (source.Album, error) {
	s.live.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.albumByID[id]; ok {
		return a, nil
	}
	if s.albumMissing && id != "al" {
		return source.Album{}, source.ErrNotFound
	}
	return source.Album{Library: s.lib.ID, ID: "al", Name: "live"}, nil
}
func (s *catalogServer) Search(context.Context, string, int) (source.SearchResult, error) {
	s.live.Add(1)
	return source.SearchResult{}, nil
}

// holdPage keeps the next page from answering until its walk is cancelled, or
// for long enough to fail the test when nothing cancels it. The channel closes
// once the walk is there.
func (s *catalogServer) holdPage() <-chan struct{} {
	entered := make(chan struct{})
	s.set(func() {
		s.onPage = func() {
			s.onPage = nil
			close(entered)
			ctx := s.pageCtx
			s.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			s.mu.Lock()
		}
	})
	return entered
}

func (s *catalogServer) TrackPage(ctx context.Context, q source.TrackQuery) (source.TrackPage, error) {
	s.live.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pageCtx = ctx
	if s.onPage != nil {
		s.onPage()
	}
	if s.pageErr != nil && q.Offset >= s.failAt {
		return source.TrackPage{}, s.pageErr
	}
	total := s.total
	if total == 0 {
		total = len(s.tracks)
	}
	limit := min(q.Limit, 2)
	return source.TrackPage{Total: total, Tracks: source.Window(s.tracks, q.Offset, limit), Estimated: s.estimated, Cut: s.cut}, nil
}
func (s *catalogServer) ListsCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cut
}
func (s *catalogServer) CatalogChanged(_ context.Context, stamp string) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stamps = append(s.stamps, stamp)
	return s.changed || stamp == "", s.stamp, s.pingErr
}
func (s *catalogServer) CatalogBusy(context.Context) bool {
	s.mu.Lock()
	hook := s.onBusy
	s.onBusy = nil
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

func (s *catalogServer) Favorites(context.Context) (source.SearchResult, error) {
	s.mu.Lock()
	hold, entered := s.favHold, s.favEntered
	s.mu.Unlock()
	if hold != nil {
		close(entered)
		<-hold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.favCalls++
	return s.favorite, s.favErr
}

// pickerServer is a catalogServer whose session holds several accounts,
// told apart by the accountIndex key alone.
type pickerServer struct{ *catalogServer }

func (pickerServer) Accounts(context.Context) ([]source.AccountChoice, error) { return nil, nil }
func (pickerServer) SameAccount(a, b map[string]any) bool {
	return fmt.Sprint(a["accountIndex"]) == fmt.Sprint(b["accountIndex"])
}
func (s *catalogServer) SignInRefused() bool { return s.reported.Load() }
func (s *catalogServer) SetFavorite(context.Context, string, string, bool) error {
	s.hearts.Add(1)
	return nil
}
func (s *catalogServer) RecentPlays(context.Context) ([]source.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recent, s.recentErr
}

func (s *catalogServer) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// catalogManager runs one library on server, built at once.
func catalogManager(t *testing.T, server *catalogServer) (*Manager, *Store) {
	t.Helper()
	return catalogManagerOf(t, server, server)
}

// catalogManagerOf serves the library from src, which wraps server.
func catalogManagerOf(t *testing.T, server *catalogServer, src source.Source) (*Manager, *Store) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true, Config: map[string]any{"url": "http://a", "username": "dani"}}
	require.NoError(t, store.AddLibrary(ctx, lib))
	server.lib = lib
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		server.set(func() { server.lib = l })
		return src, nil
	}}, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	return m, store
}

type noSecrets struct{}

func (noSecrets) Get(string, string) (string, error) { return "", source.ErrNoSecret }
func (noSecrets) Set(string, string, string) error   { return nil }
func (noSecrets) Delete(string) error                { return nil }

func stored(t testing.TB, s *Store) int {
	t.Helper()
	n, err := s.TrackCount(context.Background(), "srv")
	require.NoError(t, err)
	return n
}

// Each way of not knowing the whole catalog keeps every row; the last
// complete sync stays what is read.
func TestWalkDoesNotSweepWithoutProof(t *testing.T) {
	pageFailed := errors.New("HTTP 500")
	for _, tt := range []struct {
		name    string
		breakIt func(s *catalogServer)
		wantErr bool
		synced  bool
	}{
		{"a page failed", func(s *catalogServer) { s.pageErr, s.failAt = pageFailed, 2 }, true, false},
		{"fewer tracks than the server's total", func(s *catalogServer) { s.tracks = s.tracks[:5]; s.total = 6 }, true, false},
		{"the server is scanning", func(s *catalogServer) { s.tracks = s.tracks[:5]; s.busy = true }, true, false},
		{"under half of what is stored", func(s *catalogServer) { s.tracks = s.tracks[:2] }, false, true},
		{"nothing listed", func(s *catalogServer) { s.tracks = nil }, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(6)
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			_, before, err := store.CatalogState(ctx, "srv")
			require.NoError(t, err)
			server.set(func() { server.stamp = "s2"; tt.breakIt(server) })

			_, err = m.Sync(ctx, "srv", nil)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, 6, stored(t, store))
			assert.True(t, store.Synced(ctx, "srv"))
			stamp, after, err := store.CatalogState(ctx, "srv")
			require.NoError(t, err)
			if tt.synced {
				assert.Equal(t, "s2", stamp)
			} else {
				assert.Equal(t, "s1", stamp, "the next check walks again")
				assert.Equal(t, before, after)
			}
		})
	}
}

// Sync now may empty the app's copy, but only once the user has confirmed
// it: without the confirmation the sync reports what it would remove and
// removes nothing. A list that can't be trusted to be whole removes nothing
// either way.
func TestSyncNowAsksBeforeRemoving(t *testing.T) {
	ids := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf("t%d", i))
		}
		return out
	}
	for _, tt := range []struct {
		name      string
		breakIt   func(s *catalogServer)
		confirmed bool
		told      ClearPending
		left      int
		pending   *ClearPending
		fails     bool
	}{
		{"empty list asks", func(s *catalogServer) { s.tracks = nil; s.favorite = source.SearchResult{} }, false, ClearPending{}, 6, &ClearPending{Tracks: 6, Favorites: 4, Empty: true}, false},
		{"empty list, confirmed, empties", func(s *catalogServer) { s.tracks = nil; s.favorite = source.SearchResult{} }, true, ClearPending{Tracks: 6, Favorites: 4}, 0, nil, false},
		{"under half asks", func(s *catalogServer) { s.tracks = s.tracks[:2] }, false, ClearPending{}, 6, &ClearPending{Tracks: 4, Shrunk: true}, false},
		{"under half, confirmed, is taken", func(s *catalogServer) { s.tracks = s.tracks[:2] }, true, ClearPending{Tracks: 4}, 2, nil, false},
		{"shorter favorites ask", func(s *catalogServer) { s.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t0"}}} }, false, ClearPending{}, 6, &ClearPending{Favorites: 3}, false},
		{"the server lost more after the question asks again", func(s *catalogServer) { s.tracks = nil; s.favorite = source.SearchResult{} }, true, ClearPending{Tracks: 4}, 6, &ClearPending{Tracks: 6, Favorites: 4, Empty: true}, false},
		{"one short of the total fails even when confirmed", func(s *catalogServer) { s.tracks = s.tracks[:2]; s.total = 3 }, true, ClearPending{Tracks: 9, Favorites: 9}, 6, nil, true},
		{"a scanning server fails even when confirmed", func(s *catalogServer) { s.tracks = nil; s.busy = true }, true, ClearPending{Tracks: 9, Favorites: 9}, 6, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(6)
			liked := source.SearchResult{}
			for i := range 4 {
				server.tracks[i].Favorite = true
				liked.Tracks = append(liked.Tracks, source.Track{ID: server.tracks[i].ID})
			}
			server.favorite = liked
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			server.set(func() {
				server.stamp = "s2"
				server.favorite = liked
				tt.breakIt(server)
			})
			scan := m.Scan
			if tt.confirmed {
				scan = func(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
					return m.ScanConfirmed(ctx, id, tt.told, progress)
				}
			}
			_, err = scan(ctx, "srv", nil)
			var pending *ClearPending
			switch {
			case tt.pending != nil:
				require.ErrorAs(t, err, &pending)
				assert.Contains(t, err.Error(), "would remove")
				assert.Equal(t, *tt.pending, *pending)
			case tt.fails:
				require.Error(t, err)
				assert.NotErrorAs(t, err, &pending)
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tt.left, stored(t, store))
			marked, err := store.FavoriteMarks(ctx, "srv", source.ItemTrack, ids(6))
			require.NoError(t, err)
			if tt.pending != nil || tt.fails {
				assert.Len(t, marked, 4, "a refused sync leaves the favorites")
				stamp, _, err := store.CatalogState(ctx, "srv")
				require.NoError(t, err)
				assert.Equal(t, "s1", stamp, "the next check walks again")
			}
			if tt.name == "empty list, confirmed, empties" {
				assert.Empty(t, marked, "the favorites go with the tracks")
			}
		})
	}
}

// watched runs a check with hooks that record what happened.
type watched struct {
	t      *testing.T
	m      *Manager
	server *catalogServer
	mu     sync.Mutex
	syncs  []string
	calls  []string
	marks  []map[string]any
}

func watchChecks(t *testing.T, m *Manager, server *catalogServer, hooks CatalogHooks) *watched {
	w := &watched{t: t, m: m, server: server}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hooks.Sync = func(id string) {
		w.mu.Lock()
		w.syncs = append(w.syncs, id)
		w.mu.Unlock()
		_, _ = m.Sync(ctx, id, nil)
	}
	if hooks.Flush == nil {
		hooks.Flush = func(context.Context) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.calls = append(w.calls, "flush")
		}
	}
	m.StartCatalogs(ctx, hooks)
	m.SetPublish(func(topic string, data any) {
		if topic == TopicMarks {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.marks = append(w.marks, data.(map[string]any))
		}
	})
	return w
}

func (w *watched) check() { w.m.catalogCheck("srv", w.server, true) }

// gapOver ends the wait after the last walk.
func (w *watched) gapOver() {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	delete(w.m.nextWalk, "srv")
}

// checking says whether a check still runs, which goes on after its walk is stored.
func (w *watched) checking() bool {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	return w.m.checks["srv"] || w.m.scanning["srv"]
}

func (w *watched) walks() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.syncs)
}

// A server whose disk is unmounted answers with a short favorites list, and
// believing it would delete offline copies. Half of what is stored still
// counts as an answer.
func TestShortFavoritesListChangesNothing(t *testing.T) {
	for _, tt := range []struct {
		name     string
		listed   []source.Track
		cut      bool
		hearts   int
		unmarked int
	}{
		{"empty", nil, false, 4, 0},
		{"under half", []source.Track{{ID: "t0"}}, false, 4, 0},
		{"half", []source.Track{{ID: "t0"}, {ID: "t1"}}, false, 2, 2},
		{"cut off by the app", []source.Track{{ID: "t0"}, {ID: "t1"}, {ID: "t2"}}, true, 4, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(4)
			for i := range server.tracks {
				server.tracks[i].Favorite = true
			}
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			w := watchChecks(t, m, server, CatalogHooks{})
			server.set(func() { server.favorite = source.SearchResult{Tracks: tt.listed, Cut: tt.cut} })
			w.check()

			hearts := 0
			for i := range 4 {
				got, err := store.Track(ctx, "srv", fmt.Sprintf("t%d", i))
				require.NoError(t, err)
				if got.Favorite {
					hearts++
				}
			}
			assert.Equal(t, tt.hearts, hearts)
			unmarked := 0
			for _, e := range w.marks {
				ids, _ := e["ids"].([]string)
				unmarked += len(ids)
			}
			assert.Equal(t, tt.unmarked, unmarked)
		})
	}
}

// clearRecorder notes which libraries had their downloads cleared.
type clearRecorder struct {
	Offline
	cleared []string
}

func (o *clearRecorder) Clear(_ context.Context, lib string) error {
	o.cleared = append(o.cleared, lib)
	return nil
}

// fakeOffline holds a cached copy of one track.
type fakeOffline struct {
	Offline
	cached string
}

func (o fakeOffline) Cached(_ context.Context, ref source.Ref) (player.Stream, bool) {
	return player.Stream{URL: "/cache/x"}, ref.ID == o.cached
}
func (o fakeOffline) Has(_ context.Context, ref source.Ref) (bool, bool) {
	return ref.ID == o.cached, true
}
func (o fakeOffline) Changes() uint64 { return 0 }
func (o fakeOffline) Buffered(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (o fakeOffline) Snapshot(_ context.Context, ref source.Ref) (source.Track, bool) {
	return source.Track{Library: ref.Library, ID: ref.ID, Title: "snapshot"}, ref.ID == o.cached
}

// onlineServer is a catalog server that also answers online lookups.
type onlineServer struct {
	*catalogServer
	albums  map[string]source.Album
	artists map[string]source.Artist
	calls   atomic.Int32
}

func (o *onlineServer) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	return source.CatalogResult{}, nil
}
func (o *onlineServer) CatalogAlbum(_ context.Context, id string) (source.Album, error) {
	o.calls.Add(1)
	if a, ok := o.albums[id]; ok {
		return a, nil
	}
	return source.Album{}, source.ErrNotFound
}
func (o *onlineServer) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	o.calls.Add(1)
	if a, ok := o.artists[id]; ok {
		return source.ArtistPage{Artist: a}, nil
	}
	return source.ArtistPage{}, source.ErrNotFound
}
func (o *onlineServer) CatalogArtistAlbums(context.Context, string, string) ([]source.Album, error) {
	return nil, nil
}
func (o *onlineServer) CatalogPlaylist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{}, source.ErrNotFound
}

func favoriteItemIDs(t *testing.T, m *Manager) (albums, artists []string) {
	t.Helper()
	res, err := m.Favorites(context.Background())
	require.NoError(t, err)
	for _, a := range res.Albums {
		albums = append(albums, a.ID)
	}
	for _, a := range res.Artists {
		artists = append(artists, a.ID)
	}
	return albums, artists
}

func ids(albums []source.Album) []string {
	var out []string
	for _, a := range albums {
		out = append(out, a.ID)
	}
	return out
}

// Only the confirmed Sync now may remove: a library never read has nothing to
// confirm, and a sync nobody asked for keeps what it has.
func TestASyncNobodyConfirmedRemovesNothing(t *testing.T) {
	for _, tt := range []struct {
		name    string
		breakIt func(s *catalogServer)
	}{
		{"an empty list in the background", func(s *catalogServer) { s.tracks = nil }},
		{"under half in the background", func(s *catalogServer) { s.tracks = s.tracks[:2] }},
		{"a list cut off by the app", func(s *catalogServer) { s.tracks, s.cut = s.tracks[:5], true }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(6)
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			server.set(func() { server.stamp = "s2"; tt.breakIt(server) })
			_, err = m.Sync(ctx, "srv", nil)
			assert.NotErrorAs(t, err, new(*ClearPending))
			assert.Equal(t, 6, stored(t, store))
		})
	}
}

// A new server or an account without music has nothing to lose: its empty
// answer is a complete sync, whoever asked for it.
func TestAnEmptyServerSyncs(t *testing.T) {
	for name, sync := range map[string]func(*Manager, context.Context) error{
		"by itself": func(m *Manager, ctx context.Context) error {
			_, err := m.Sync(ctx, "srv", nil)
			return err
		},
		"with Sync now": func(m *Manager, ctx context.Context) error {
			_, err := m.Scan(ctx, "srv", nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(0)
			m, store := catalogManager(t, server)
			require.NoError(t, sync(m, ctx))
			assert.True(t, store.Synced(ctx, "srv"))
			require.NoError(t, sync(m, ctx), "and again")

			server.set(func() { server.stamp, server.tracks = "s2", newCatalogServer(3).tracks })
			require.NoError(t, sync(m, ctx))
			assert.Equal(t, 3, stored(t, store), "the first music shows up")
		})
	}
}

// Between walks a check sends what is queued here, then reads the server's
// hearts and plays, then writes the differences; a queued change wins.
func TestCheckTakesOtherDevicesChanges(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(4)
	server.tracks[0].Favorite = true
	server.tracks[1].Favorite = true
	m, store := catalogManager(s.T, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(s, err)

	queue := map[string]bool{}
	var w *watched
	w = watchChecks(s.T, m, server, CatalogHooks{
		// The server's list holds nothing new until the flush reached it.
		Flush: func(context.Context) {
			w.mu.Lock()
			w.calls = append(w.calls, "flush")
			w.mu.Unlock()
			server.set(func() {
				server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t2"}, {ID: "t3"}}, Albums: []source.Album{{ID: "al"}}}
			})
		},
		Pending: func(_, _, id string) bool { return id == "t1" || id == "t3" },
		TracksMarked: func(_ context.Context, _ string, ids []string, favorite bool) {
			for _, id := range ids {
				queue[id] = favorite
			}
		},
	})
	server.set(func() { server.recent = []source.Track{{ID: "t2", PlayCount: 9, LastPlayed: 90}} })
	track := func(id string) IndexedTrack {
		got, err := store.Track(ctx, "srv", id)
		require.NoError(s, err)
		return got
	}

	s.Step("the flush goes out before the server's list is read")
	w.check()
	w.mu.Lock()
	assert.Equal(s, []string{"flush"}, w.calls)
	w.mu.Unlock()
	assert.True(s, track("t2").Favorite, "set elsewhere, and in the list only after the flush")

	s.Step("the list is written over the index, but not over queued changes")
	assert.False(s, track("t0").Favorite, "taken away elsewhere")
	assert.True(s, track("t1").Favorite, "queued here")
	assert.False(s, track("t3").Favorite, "queued here")
	album, err := store.Album(ctx, "srv", "al")
	require.NoError(s, err)
	assert.True(s, album.Favorite)
	assert.Equal(s, 9, track("t2").PlayCount)
	assert.Equal(s, int64(90), track("t2").LastPlayed)

	s.Step("each difference is published, and the tracks are handed on")
	differences := []map[string]any{
		{"library": "srv", "kind": "track", "ids": []string{"t0"}, "favorite": false},
		{"library": "srv", "kind": "track", "ids": []string{"t2"}, "favorite": true},
		{"library": "srv", "kind": "album", "ids": []string{"al"}, "favorite": true},
	}
	w.mu.Lock()
	assert.ElementsMatch(s, differences, w.marks)
	w.marks = nil
	w.mu.Unlock()
	assert.Equal(s, map[string]bool{"t0": false, "t2": true}, queue, "tracks only")

	s.Step("a check that finds nothing new is quiet, and a failed read changes nothing")
	w.check()
	server.set(func() { server.favErr = errors.New("HTTP 500") })
	w.check()
	w.mu.Lock()
	defer w.mu.Unlock()
	assert.Empty(s, w.marks)
	assert.True(s, track("t2").Favorite)
}

// What the server reports was read a while ago: it never lands over a change
// made here since, or over a change of who the library belongs to.
func TestAReadNeverUndoesANewerMark(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context, m *Manager, store *Store, server *catalogServer)
	}{
		// Likes read from the old account while the account changes never land
		// after the change.
		{"likes of the old account don't land after a change", func(t *testing.T, ctx context.Context, m *Manager, store *Store, server *catalogServer) {
			hold, entered := make(chan struct{}), make(chan struct{})
			server.set(func() {
				server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}}}
				server.favHold, server.favEntered = hold, entered
			})
			read := make(chan error, 1)
			go func() { read <- m.refreshMarks(ctx, "srv", server, CatalogHooks{}) }()
			<-entered
			server.set(func() { server.favHold = nil })
			_, err := m.Update(ctx, "srv", "", map[string]any{"username": "robin"}, nil)
			require.NoError(t, err)
			close(hold)
			require.NoError(t, <-read)
			fav, err := store.Favorites(ctx, "srv")
			require.NoError(t, err)
			assert.Empty(t, fav.Tracks)
			var marks int
			require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM marks").Scan(&marks))
			assert.Zero(t, marks, "the old account's likes came in after the change")
		}},
		// Likes read by a source an edit has since replaced never land.
		{"likes read by a replaced source don't land", func(t *testing.T, ctx context.Context, m *Manager, store *Store, server *catalogServer) {
			old := newCatalogServer(2)
			old.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}}}
			old.recent = []source.Track{{ID: "t1", PlayCount: 9}}
			require.NoError(t, m.refreshMarks(ctx, "srv", old, CatalogHooks{}))
			var marks int
			require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM marks").Scan(&marks))
			assert.Zero(t, marks)
		}},
		// What was queued for the old account is dropped before the new account's
		// source exists, so no flush can send it through that source.
		{"queued marks are dropped before the new account's source", func(t *testing.T, ctx context.Context, m *Manager, store *Store, server *catalogServer) {
			var builds atomic.Int32
			build := m.registry["fake"]
			m.registry["fake"] = func(l source.Library, e source.Env) (source.Source, error) {
				builds.Add(1)
				return build(l, e)
			}
			atDrop := int32(-1)
			m.StartCatalogs(t.Context(), CatalogHooks{DropPending: func(string) { atDrop = builds.Load() }})
			_, err := m.Update(ctx, "srv", "", map[string]any{"username": "robin"}, nil)
			require.NoError(t, err)
			assert.Equal(t, int32(1), atDrop, "dropped after the library's own build, not only the edit's probe")
			assert.Equal(t, int32(2), builds.Load())
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			tt.run(t, ctx, m, store, server)
		})
	}
}

// A mark changed, queued or sent while a walk reads its pages keeps its value.
func TestAWalkKeepsWhatIsNewerThanItsPages(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context)
	}{
		// A mark set here while the walk reads older pages keeps its value, and so
		// does one queued for the server.
		{"a change made and one queued during the walk", func(t *testing.T, ctx context.Context) {
			server := newCatalogServer(4)
			server.tracks[1].Favorite = true
			server.tracks[2].Favorite = true
			m, store := catalogManager(t, server)
			_, err := m.Sync(ctx, "srv", nil)
			require.NoError(t, err)

			off := false
			queued := func(_, _, id string) bool { return id == "t2" }
			m.pending.Store(&queued)
			server.set(func() {
				server.stamp = "s2"
				server.onPage = func() {
					require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t1", &off, nil))
					server.onPage = nil
				}
				server.tracks[2].Favorite = false
			})
			_, err = m.Sync(ctx, "srv", nil)
			require.NoError(t, err)
			t1, err := store.Track(ctx, "srv", "t1")
			require.NoError(t, err)
			assert.False(t, t1.Favorite, "this device's change is newer than the page")
			t2, err := store.Track(ctx, "srv", "t2")
			require.NoError(t, err)
			assert.True(t, t2.Favorite, "a queued change outranks the server")
		}},
		// A heart queued when the walk starts and sent while it reads the pages can
		// be missing from them; it is no longer queued when its page is stored.
		{"a heart sent during the walk", func(t *testing.T, ctx context.Context) {
			server := newCatalogServer(4)
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			on := true
			require.NoError(t, store.SetMark(ctx, "srv", source.ItemTrack, "t3", &on, nil))
			_, err = store.db.ExecContext(ctx, "UPDATE marks SET changed_at = changed_at - 60")
			require.NoError(t, err)

			var sending atomic.Bool
			sending.Store(true)
			queued := func(_, _, id string) bool { return id == "t3" && sending.Load() }
			m.pending.Store(&queued)
			server.set(func() {
				server.stamp = "s2"
				server.onPage = func() {
					sending.Store(false)
					server.onPage = nil
				}
			})
			_, err = m.Sync(ctx, "srv", nil)
			require.NoError(t, err)
			t3, err := store.Track(ctx, "srv", "t3")
			require.NoError(t, err)
			assert.True(t, t3.Favorite)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			tt.run(t, ctx)
		})
	}
}

// Whatever takes a library's rows away stops its walk and its writes first.
func TestWhatTakesAWalkOrAWriteAway(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context)
	}{
		// Whatever takes a library's walk away stops it before the rows go.
		{"an edit or removal stops the running walk", func(t *testing.T, ctx context.Context) {
			// A walk held until it is cancelled, then the other account's rows are gone.
			switched := func(t *testing.T, m *Manager, store *Store, server *catalogServer) {
				ctx := context.Background()
				_, err := m.Update(ctx, "srv", "", nil, map[string]string{"password": "new"})
				require.NoError(t, err)
				assert.True(t, store.Synced(ctx, "srv"), "a new password for the same account keeps the rows")
				entered := server.holdPage()
				walked := make(chan error, 1)
				go func() { _, err := m.Scan(ctx, "srv", nil); walked <- err }()
				<-entered
				_, err = m.Update(ctx, "srv", "", map[string]any{"username": "robin"}, nil)
				require.NoError(t, err)
				require.Error(t, <-walked)
				assert.False(t, store.Synced(ctx, "srv"))
				assert.Zero(t, stored(t, store))
			}
			// The walk ignores the cancel for longer than the request lasts.
			gaveUp := func(t *testing.T, m *Manager, store *Store, server *catalogServer) {
				ctx := context.Background()
				entered := make(chan struct{})
				server.set(func() {
					server.stamp = "s2"
					server.onPage = func() {
						server.onPage = nil
						close(entered)
						server.mu.Unlock()
						time.Sleep(300 * time.Millisecond)
						server.mu.Lock()
					}
				})
				walked := make(chan error, 1)
				go func() { _, err := m.Scan(ctx, "srv", nil); walked <- err }()
				<-entered
				short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				_, err := m.Update(short, "srv", "", map[string]any{"username": "robin"}, nil)
				require.NoError(t, err)
				<-walked
				assert.False(t, store.Synced(ctx, "srv"))
				assert.Zero(t, stored(t, store))
			}
			removed := func(t *testing.T, m *Manager, _ *Store, server *catalogServer) {
				ctx := context.Background()
				entered := server.holdPage()
				walked := make(chan error, 1)
				go func() { _, err := m.Scan(ctx, "srv", nil); walked <- err }()
				<-entered
				require.NoError(t, m.Remove(ctx, "srv"))
				require.ErrorIs(t, <-walked, context.Canceled)
			}
			for _, tt := range []struct {
				name string
				run  func(*testing.T, *Manager, *Store, *catalogServer)
			}{
				{"another account", switched},
				{"another account, the request's deadline passes first", gaveUp},
				{"removed", removed},
			} {
				t.Run(tt.name, func(t *testing.T) {
					server := newCatalogServer(4)
					m, store := catalogManager(t, server)
					_, err := m.Scan(context.Background(), "srv", nil)
					require.NoError(t, err)
					tt.run(t, m, store, server)
				})
			}
		}},
		// A change of where a library's writes go cancels the one under way, waits for
		// it and refuses the next.
		{"writes end with their library", func(t *testing.T, ctx context.Context) {
			off := false
			for name, change := range map[string]func(context.Context, *Manager) error{
				"another account": func(ctx context.Context, m *Manager) error {
					_, err := m.Update(ctx, "srv", "", map[string]any{"username": "kim"}, map[string]string{"password": "p"})
					return err
				},
				"favorites switched": func(ctx context.Context, m *Manager) error {
					_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: &off})
					return err
				},
				"turned off": func(ctx context.Context, m *Manager) error { return m.SetEnabled(ctx, "srv", false) },
				"removed":    func(ctx context.Context, m *Manager) error { return m.Remove(ctx, "srv") },
			} {
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					m, _ := catalogManager(t, newCatalogServer(1))
					w := m.Writes("srv")
					started, release := make(chan struct{}), make(chan struct{})
					cancelled := make(chan struct{})
					go func() {
						_ = w.Do(func(ctx context.Context) error {
							close(started)
							<-ctx.Done()
							close(cancelled)
							<-release
							return nil
						})
					}()
					<-started
					changed := make(chan error, 1)
					go func() { changed <- change(ctx, m) }()
					select {
					case <-cancelled:
					case <-time.After(testenv.Wait):
						t.Fatal("the write under way wasn't cancelled")
					}
					select {
					case <-changed:
						t.Fatal("the change didn't wait for the write")
					case <-time.After(50 * time.Millisecond):
					}
					close(release)
					require.NoError(t, <-changed)
					assert.ErrorIs(t, w.Do(func(context.Context) error { t.Error("a write after the change"); return nil }), ErrLibraryChanged)
				})
			}
		}},
		// What leaves the account alone leaves the writes going.
		{"writes go on through a rename", func(t *testing.T, ctx context.Context) {
			m, _ := catalogManager(t, newCatalogServer(1))
			w := m.Writes("srv")
			on := true
			_, err := m.Update(ctx, "srv", "Renamed", nil, nil)
			require.NoError(t, err)
			_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: &on})
			require.NoError(t, err)
			require.NoError(t, w.Do(func(ctx context.Context) error { return ctx.Err() }))
		}},
		// A walk running when sync goes off is stopped before the favorites are
		// cleared, so none of its pages write a like afterwards, and a new sync
		// starts.
		{"switching favorites sync off stops the walk", func(t *testing.T, ctx context.Context) {
			m, _, server, _ := syncedFavorites(t)
			var syncs atomic.Int32
			m.StartCatalogs(ctx, CatalogHooks{Sync: func(string) { syncs.Add(1) }})
			server.set(func() { server.stamp = "s2" })
			entered := server.holdPage()
			walked := make(chan error, 1)
			go func() { _, err := m.Scan(context.Background(), "srv", nil); walked <- err }()
			<-entered

			_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: boolPtr(false)})
			require.NoError(t, err)
			require.ErrorIs(t, <-walked, context.Canceled)
			assert.Empty(t, favoriteIDs(t, m))
			require.Eventually(t, func() bool { return syncs.Load() == 1 }, testenv.Wait, time.Millisecond)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			tt.run(t, ctx)
		})
	}
}

// Rows and queued marks belong to the server and account they were read
// from, and a change of those is completed or undone.
func TestAnAccountChange(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// What a library was read from decides whether its rows and queued marks
		// still belong to it.
		{"what counts as another account", func(t *testing.T) {
			for _, tt := range []struct {
				name   string
				config map[string]any
				same   bool
				// what was queued and cached goes with another account only
				dropped, cleared bool
				// the stored library's own config keys, replacing the username
				stored map[string]any
				// the session holds several accounts
				picker bool
			}{
				{"a trailing slash", map[string]any{"url": "http://a/"}, true, false, false, nil, false},
				{"https on the same host", map[string]any{"url": "https://a"}, true, false, false, nil, false},
				{"the username in other case", map[string]any{"username": "Dani"}, true, false, false, nil, false},
				{"another path on the host", map[string]any{"url": "http://a/b"}, true, false, false, nil, false},
				{"another host", map[string]any{"url": "http://b"}, true, false, false, nil, false},
				{"another user", map[string]any{"username": "robin"}, false, true, false, nil, false},
				{"another user on another host", map[string]any{"url": "http://b", "username": "robin"}, false, true, true, nil, false},
				{"an account where none was stored", map[string]any{"username": "robin"}, false, true, false, map[string]any{"url": "http://a"}, false},
				{"an account for a library without one", map[string]any{"username": "robin"}, true, false, false, map[string]any{"url": "http://a", "anonymous": true}, false},
				{"another account of the session with the same name", map[string]any{"accountIndex": 1}, false, true, false, nil, true},
				{"the session's account chosen again", map[string]any{"accountIndex": nil}, true, false, false, nil, true},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					server := newCatalogServer(2)
					server.named = true
					var src source.Source = server
					if tt.picker {
						src = pickerServer{server}
					}
					m, store := catalogManagerOf(t, server, src)
					_, err := m.Scan(ctx, "srv", nil)
					require.NoError(t, err)
					if tt.stored != nil {
						lib, err := m.library(ctx, "srv")
						require.NoError(t, err)
						lib.Config = tt.stored
						require.NoError(t, store.UpdateLibrary(ctx, lib))
					}
					off := &clearRecorder{}
					m.SetOffline(off)
					var dropped []string
					m.StartCatalogs(t.Context(), CatalogHooks{DropPending: func(lib string) { dropped = append(dropped, lib) }})

					_, err = m.Update(ctx, "srv", "", tt.config, map[string]string{"password": "pw"})
					require.NoError(t, err)
					assert.Equal(t, tt.same, store.Synced(ctx, "srv"))
					if tt.cleared {
						assert.Equal(t, []string{"srv"}, off.cleared)
					} else {
						assert.Empty(t, off.cleared)
					}
					if !tt.dropped {
						assert.Empty(t, dropped)
					} else {
						assert.Equal(t, []string{"srv"}, dropped)
					}
				})
			}
		}},
		// A change that can't be stored leaves nothing behind; one stored but not yet
		// cleared is finished after the next start, and no walk runs on the old rows.
		{"a change stopped partway", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(s.T, server)

			s.Step("the app's own catalog marks never reach the server as its stamp")
			require.NoError(s, store.SetCatalogStamp(ctx, "srv", stampForget))
			_, err := m.walkDue(ctx, "srv", server)
			require.NoError(s, err)
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			server.set(func() {
				require.NotEmpty(s, server.stamps)
				for _, stamp := range server.stamps {
					assert.NotContains(s, stamp, "dmusic:")
				}
			})

			s.Step("an account change that can't be stored leaves no mark to act on")
			_, err = m.Update(ctx, "srv", "", map[string]any{"username": "robin", "unstorable": make(chan int)}, nil)
			require.Error(s, err)
			pending, err := store.PendingForgets(ctx)
			require.NoError(s, err)
			assert.Empty(s, pending)
			assert.True(s, store.Synced(ctx, "srv"))

			s.Step("a stored change not yet cleared stops walks after a restart")
			lib, err := m.library(ctx, "srv")
			require.NoError(s, err)
			forget := false
			require.NoError(s, store.UpdateLibraryAccount(ctx, lib, &forget))
			assert.False(s, store.Synced(ctx, "srv"))
			restarted := NewManager(store, m.registry, source.Env{Secrets: noSecrets{}})
			s.Cleanup(restarted.Close)
			require.NoError(s, restarted.Load(ctx))
			restarted.awaitAll(ctx)
			_, err = restarted.Scan(ctx, "srv", nil)
			require.ErrorIs(s, err, errAccountChanging)

			s.Step("the old account's rows are then cleared")
			lib, err = restarted.library(ctx, "srv")
			require.NoError(s, err)
			require.NoError(s, restarted.forgetAccount(ctx, lib))
			assert.Zero(s, stored(s, store))
			pending, err = store.PendingForgets(ctx)
			require.NoError(s, err)
			assert.Empty(s, pending)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A synced library is read from the index, with or without its server or
// source, unless it is turned off.
func TestASyncedLibraryIsBrowsedFromTheIndex(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// With the server down a synced library still lists, its favorites and a
		// restored queue's titles come from the index, and only cached tracks play.
		{"while its server is down", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(3)
			server.tracks[1].Favorite = true
			m, _ := catalogManager(s.T, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			m.SetOffline(fakeOffline{cached: "t1"})
			server.set(func() { server.pingErr = errors.New("connection refused") })

			s.Step("favorites come from the index before anyone noticed the server is gone")
			res, err := m.Favorites(ctx)
			require.NoError(s, err)
			require.Len(s, res.Tracks, 1)
			assert.Equal(s, "t1", res.Tracks[0].ID)

			s.Step("the library shows as unreachable but synced")
			m.Recheck(ctx)
			infos, err := m.List(ctx)
			require.NoError(s, err)
			require.Len(s, infos, 1)
			assert.False(s, infos[0].Available)
			assert.True(s, infos[0].Synced)
			assert.Equal(s, CodeServerUnreachable, infos[0].ErrorCode)

			s.Step("it still lists its artists")
			b, err := m.Browser(ctx, "srv")
			require.NoError(s, err)
			artists, err := b.Artists(ctx)
			require.NoError(s, err)
			assert.Len(s, artists, 1)

			s.Step("stored tracks resolve without asking the server")
			asked := server.live.Load()
			tracks, err := m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}, {Library: "srv", ID: "t1"}})
			require.NoError(s, err)
			assert.Equal(s, "Track 0", tracks[0].Title, "the index, when no copy is cached")
			assert.Equal(s, "snapshot", tracks[1].Title, "a cached copy's own snapshot first")
			tracks, err = m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}})
			require.NoError(s, err)
			assert.Equal(s, "Track 0", tracks[0].Title)
			assert.Equal(s, asked, server.live.Load())

			s.Step("a track without a row still asks")
			_, err = m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "gone"}})
			require.Error(s, err)
			assert.Greater(s, server.live.Load(), asked)

			s.Step("only a track with a cached copy plays")
			assert.True(s, m.Skip(source.Ref{Library: "srv", ID: "t0"}), "nothing to play it from")
			assert.Equal(s, CodeServerUnreachable, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "t0"}).Code)
			assert.False(s, m.Skip(source.Ref{Library: "srv", ID: "t1"}), "it has a cached copy")
		}},
		// After a restart the index answers while the build is held up, and a build
		// that fails leaves a synced library that is still a server.
		{"while its source isn't built", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(3)
			m, store := catalogManager(s.T, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)

			s.Step("browsing answers from the index while the keyring holds up the build")
			built := make(chan struct{})
			next := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) {
				<-built
				return server, nil
			}}, source.Env{})
			s.Cleanup(func() { close(built); next.Close() })
			require.NoError(s, next.Load(ctx))
			wait, cancel := context.WithTimeout(ctx, testenv.Wait)
			defer cancel()
			b, err := next.Browser(wait, "srv")
			require.NoError(s, err)
			albums, err := b.Albums(wait, "")
			require.NoError(s, err)
			assert.Len(s, albums, 1)
			res, err := next.Favorites(wait)
			require.NoError(s, err)
			assert.Empty(s, res.Tracks)
			assert.True(s, next.Server("srv"), "a play count must not be replaced while the build runs")
			require.NoError(s, wait.Err())

			s.Step("a keyring that stays locked leaves the library listing what is stored")
			locked := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) {
				return nil, keyring.ErrLocked
			}}, source.Env{})
			s.Cleanup(locked.Close)
			require.NoError(s, locked.Load(ctx))
			locked.awaitAll(ctx)
			infos, err := locked.List(ctx)
			require.NoError(s, err)
			assert.Equal(s, CodeKeyringLocked, infos[0].ErrorCode)
			assert.Contains(s, infos[0].Capabilities, source.CapBrowse)
			assert.Contains(s, infos[0].Capabilities, source.CapCover)
			assert.True(s, locked.Server("srv"), "this device's plays don't replace the server's counts")
			tracks, err := locked.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}})
			require.NoError(s, err)
			assert.Equal(s, "Track 0", tracks[0].Title)
		}},
		{"lists come from the index", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(3)
			m, _ := catalogManager(t, server)
			ref := func(id string) source.Ref { return source.Ref{Library: "srv", ID: id} }
			titles := func(tracks []source.Track) (out []string) {
				for _, t := range tracks {
					out = append(out, t.Library+"/"+t.Title)
				}
				return out
			}

			s.Step("before the first sync the server is asked")
			server.live.Store(0)
			got, err := m.Tracks(ctx, []source.Ref{ref("t0"), ref("t1")})
			require.NoError(s, err)
			assert.Equal(s, []string{"srv/live", "srv/live"}, titles(got))
			assert.EqualValues(s, 2, server.live.Load())

			s.Step("a list of synced tracks asks nothing")
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			server.live.Store(0)
			got, err = m.Tracks(ctx, []source.Ref{ref("t2"), ref("t0"), ref("t2")})
			require.NoError(s, err)
			assert.Equal(s, []string{"srv/Track 2", "srv/Track 0", "srv/Track 2"}, titles(got))
			assert.Zero(s, server.live.Load())

			s.Step("only what the index lacks is asked for")
			got, err = m.Tracks(ctx, []source.Ref{ref("t0"), ref("new")})
			require.NoError(s, err)
			assert.Equal(s, []string{"srv/Track 0", "srv/live"}, titles(got))
			assert.EqualValues(s, 1, server.live.Load())

			s.Step("one track alone is read fresh from the server")
			got, err = m.Tracks(ctx, []source.Ref{ref("t0")})
			require.NoError(s, err)
			assert.Equal(s, []string{"srv/live"}, titles(got))

			s.Step("a failing ref has its own error and the others resolve, each asked once")
			server.set(func() { server.pingErr = source.ErrNotFound })
			server.live.Store(0)
			got, errs := m.Resolve(ctx, []source.Ref{ref("t1"), ref("deleted"), {Library: "none", ID: "x"}})
			require.Len(s, errs, 3)
			require.NoError(s, errs[0])
			assert.Equal(s, "Track 1", got[0].Title)
			assert.ErrorIs(s, errs[1], source.ErrNotFound)
			assert.ErrorIs(s, errs[2], source.ErrNotFound)
			assert.EqualValues(s, 1, server.live.Load())
		}},
		// A library off isn't browsed, whatever is stored for it, yet it stays a
		// server with its catalog, which reads again at once when it is back on.
		{"not while turned off", func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			require.NoError(t, m.SetEnabled(ctx, "srv", false))
			_, err = m.Browser(ctx, "srv")
			assert.Error(t, err)
			infos, err := m.List(ctx)
			require.NoError(t, err)
			require.Len(t, infos, 1)
			assert.Equal(t, "fake", infos[0].Kind)
			assert.Contains(t, infos[0].Capabilities, source.CapPing)
			assert.False(t, infos[0].Synced)
			assert.False(t, infos[0].Available)
			assert.Equal(t, 2, stored(t, store))

			server.live.Store(0)
			require.NoError(t, m.SetEnabled(ctx, "srv", true))
			b, err := m.Browser(ctx, "srv")
			require.NoError(t, err)
			assert.IsType(t, storeBrowser{}, b)
			page, err := b.(source.TrackPager).TrackPage(ctx, source.TrackQuery{Limit: 10})
			require.NoError(t, err)
			assert.Equal(t, 2, page.Total)
			assert.Zero(t, server.live.Load(), "no walk on turning it back on")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A server keeps its server counts even without a source; a local library
// with a last scan is not read as a synced server.
func TestWhichLibrariesCountAsServers(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A scanned local library has a last_scan too; it keeps its own source.
		{"a scanned local library", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			defer store.Close()
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "loc", Kind: "local", Name: "L", Enabled: true}))
			require.NoError(t, store.SetScanned(ctx, "loc"))
			local := newCatalogServer(0)
			m := NewManager(store, source.Registry{"local": func(l source.Library, _ source.Env) (source.Source, error) { return local, nil }}, source.Env{})
			defer m.Close()
			require.NoError(t, m.Load(ctx))
			b, err := m.Browser(ctx, "loc")
			require.NoError(t, err)
			assert.Same(t, local, b)
		}},
		// A server library whose source can't be built is still a server, before its
		// first sync too: history must not take local counts for it.
		{"a server whose source can't be built", func(t *testing.T) {
			for _, tt := range []struct {
				name   string
				config map[string]any
				want   bool
			}{
				{"has an address", map[string]any{"url": "http://a"}, true},
				{"has folders", map[string]any{"folders": []string{"/m"}}, false},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					store, err := Open(ctx, dbPath(t))
					require.NoError(t, err)
					t.Cleanup(func() { store.Close() })
					require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "L", Enabled: true, Config: tt.config}))
					m := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) {
						return nil, keyring.ErrLocked
					}}, source.Env{})
					t.Cleanup(m.Close)
					require.NoError(t, m.Load(ctx))
					m.awaitAll(ctx)
					assert.Equal(t, tt.want, m.Server("lib"))
				})
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// What starts a check or a walk, and what ends them.
func TestWhenTheServerIsAsked(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// The gate decides: a change walks, no change doesn't, and a library that
		// hasn't walked for a day walks anyway. A metered connection walks only by
		// hand; a walk that failed doesn't start again at the next check.
		{"a walk starts when due", func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(t, server)
			w := watchChecks(t, m, server, CatalogHooks{})

			w.check()
			require.Equal(t, 1, w.walks(), "a first sync")
			require.True(t, store.Synced(ctx, "srv"))

			w.check()
			require.Equal(t, 1, w.walks(), "nothing changed")

			server.set(func() { server.changed = true })
			w.check()
			require.Equal(t, 1, w.walks(), "walkGap after a complete walk")
			w.gapOver()
			w.check()
			require.Equal(t, 2, w.walks())

			server.set(func() { server.changed = false })
			_, err := store.db.ExecContext(ctx, "UPDATE libraries SET last_scan = unixepoch() - 90000 WHERE id = 'srv'")
			require.NoError(t, err)
			w.gapOver()
			w.check()
			require.Equal(t, 3, w.walks(), "at most a day apart")

			m.metered.Store(true)
			server.set(func() { server.changed = true })
			w.gapOver()
			w.check()
			require.Equal(t, 3, w.walks(), "metered")
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(t, err, "by hand it does")

			m.metered.Store(false)
			server.set(func() { server.pageErr = errors.New("HTTP 500") })
			w.gapOver()
			w.check()
			require.Equal(t, 4, w.walks())
			w.check()
			require.Equal(t, 4, w.walks(), "walkGap after a failure")
		}},
		// A ping starts the check, at most once per checkEvery unless the server just
		// came back.
		{"a ping starts the check", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			server.pingErr = errors.New("connection refused")
			m, store := catalogManager(s.T, server)
			w := watchChecks(s.T, m, server, CatalogHooks{})

			s.Step("a server that is down starts nothing")
			m.Recheck(ctx)
			time.Sleep(20 * time.Millisecond)
			assert.Zero(s, w.walks())

			s.Step("once it answers, the first sync runs")
			server.set(func() { server.pingErr = nil })
			m.Recheck(ctx)
			require.Eventually(s, func() bool { return store.Synced(ctx, "srv") && !w.checking() }, testenv.Wait, time.Millisecond)

			s.Step("pings are more frequent than checks")
			var asked int
			server.set(func() { asked, server.changed = len(server.stamps), true })
			m.Recheck(ctx)
			time.Sleep(20 * time.Millisecond)
			assert.Equal(s, 1, w.walks())
			server.set(func() { assert.Len(s, server.stamps, asked, "the server isn't asked again") })

			s.Step("a server that came back is checked at once")
			server.set(func() { server.pingErr = errors.New("connection refused") })
			m.Recheck(ctx)
			server.set(func() { server.pingErr = nil })
			w.gapOver()
			m.Recheck(ctx)
			require.Eventually(s, func() bool { return w.walks() == 2 }, testenv.Wait, time.Millisecond)

			s.Step("a library added while running syncs without anyone asking")
			lib, err := m.Add(ctx, "fake", "Second", map[string]any{}, nil)
			require.NoError(s, err)
			require.Eventually(s, func() bool { return store.Synced(ctx, lib.ID) }, testenv.Wait, time.Millisecond)
		}},
		// A refusal a source met by itself shows on a synced library, and the tick
		// asks a server that is down but never one that refused the sign-in.
		{"the tick skips a refused server", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			m, _ := catalogManager(s.T, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			info := func() Info {
				infos, err := m.List(ctx)
				require.NoError(s, err)
				return infos[0]
			}

			s.Step("browsing notices a refusal the source ran into")
			server.set(func() { server.pingErr = source.ErrSignInRefused })
			server.reported.Store(true)
			m.mu.Lock()
			m.tried["srv"] = time.Now().Add(-time.Hour)
			m.mu.Unlock()
			_, err = m.Browser(ctx, "srv")
			require.NoError(s, err)
			require.Eventually(s, func() bool { return info().ErrorCode == CodeSignInExpired }, testenv.Wait, 5*time.Millisecond)

			s.Step("the tick leaves a refused library alone")
			server.set(func() { server.pingErr = nil })
			m.checkCatalogs(ctx)
			time.Sleep(20 * time.Millisecond)
			assert.False(s, info().Available)

			s.Step("the tick pings a server that is down, with no window open")
			server.reported.Store(false)
			server.set(func() { server.pingErr = errors.New("no route") })
			_, err = m.Retry(ctx, "srv")
			require.NoError(s, err)
			require.False(s, info().Available)
			server.set(func() { server.pingErr = nil })
			m.checkCatalogs(ctx)
			require.Eventually(s, func() bool { return info().Available }, testenv.Wait, 5*time.Millisecond)
		}},
		// A refusal found by any call stops the check and becomes a refused library,
		// which the tick then leaves alone: every further try would be one more
		// failed sign-in.
		{"a refusal ends the checks", func(t *testing.T) {
			refused := fmt.Errorf("HTTP 401: %w", source.ErrSignInRefused)
			check := func(w *watched) { w.check() }
			for _, tt := range []struct {
				name   string
				refuse func(s *catalogServer)
				run    func(w *watched)
				gate   int // what still asks the gate after the refusal
			}{
				{"favorites", func(s *catalogServer) { s.favErr = refused }, check, 0},
				{"recent plays", func(s *catalogServer) { s.recentErr = refused }, check, 0},
				{"the gate", func(*catalogServer) {}, check, 1},
				{"a walk", func(s *catalogServer) {
					s.pingErr = nil
					s.onPage = func() { s.onPage, s.pageErr, s.pingErr = nil, refused, refused }
				}, func(w *watched) { _, _ = w.m.Sync(context.Background(), "srv", nil) }, 1},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					server := newCatalogServer(2)
					m, _ := catalogManager(t, server)
					_, err := m.Scan(ctx, "srv", nil)
					require.NoError(t, err)
					w := watchChecks(t, m, server, CatalogHooks{})
					server.set(func() { server.pingErr = refused; server.stamps = nil; tt.refuse(server) })

					tt.run(w)
					server.set(func() { assert.Len(t, server.stamps, tt.gate) })
					infos, err := m.List(ctx)
					require.NoError(t, err)
					require.Equal(t, CodeSignInExpired, infos[0].ErrorCode)

					server.set(func() { server.favCalls = 0 })
					m.checkCatalogs(ctx)
					time.Sleep(20 * time.Millisecond)
					server.set(func() { assert.Zero(t, server.favCalls) })
				})
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// This device's hearts, ratings and plays show without a sync, also for
// items the index doesn't hold yet.
func TestMarksMadeHereShowAtOnce(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// This device's changes show at once, also for what the index doesn't hold
		// yet, such as a search result.
		{"on tracks", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			m, store := catalogManager(s.T, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)

			s.Step("a heart, rating and play show without a sync")
			on, stars := true, 4
			m.MarkChanged(ctx, "srv", source.ItemTrack, "t0", &on, &stars)
			m.PlayCounted(ctx, "srv", "t0", time.Unix(500, 0))
			got, err := store.Track(ctx, "srv", "t0")
			require.NoError(s, err)
			assert.True(s, got.Favorite)
			assert.Equal(s, 4, got.Rating)
			assert.Equal(s, 1, got.PlayCount)
			assert.Equal(s, int64(500), got.LastPlayed)
			album, err := store.Album(ctx, "srv", "al")
			require.NoError(s, err)
			assert.Equal(s, 1, album.PlayCount)

			s.Step("a heart on a track outside the index is in Favorites at once")
			m.MarkChanged(ctx, "srv", source.ItemTrack, "new", &on, nil)
			favorites := func() []string { return favoriteIDs(s, m) }
			require.Eventually(s, func() bool {
				return slices.Equal(favorites(), []string{"t0", "new"}) || slices.Equal(favorites(), []string{"new", "t0"})
			},
				testenv.Wait, time.Millisecond)

			s.Step("and it stays after the next sync")
			server.set(func() {
				server.tracks[0].Favorite = true
				server.tracks = append(server.tracks, source.Track{ID: "new", Title: "New", Favorite: true})
			})
			_, err = m.Sync(ctx, "srv", nil)
			require.NoError(s, err)
			assert.ElementsMatch(s, []string{"t0", "new"}, favorites())
		}},
		// An album or artist liked from the catalog is in Favorites with its tracks
		// without waiting for a sync, and stays through the next walk.
		{"on albums and artists from the catalog", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(2)
			server.albumByID = map[string]source.Album{"x": {ID: "x", Name: "Fresh", Tracks: []source.Track{{ID: "x1", Title: "One"}, {ID: "x2", Title: "Two"}}}}
			server.albumMissing = true
			online := &onlineServer{catalogServer: server,
				albums:  map[string]source.Album{"y": {ID: "y", Name: "Elsewhere", Tracks: []source.Track{{ID: "y1"}}}},
				artists: map[string]source.Artist{"new": {ID: "new", Name: "Newcomer"}}}
			m, store := catalogManagerOf(s.T, server, online)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			on := true
			liked := func(id string) func() bool {
				return func() bool {
					albums, artists := favoriteItemIDs(s.T, m)
					return slices.Contains(append(albums, artists...), id)
				}
			}

			s.Step("a liked album is stored with its tracks and listed")
			m.MarkChanged(ctx, "srv", source.ItemAlbum, "x", &on, nil)
			require.Eventually(s, liked("x"), testenv.Wait, time.Millisecond)
			got, err := store.Album(ctx, "srv", "x")
			require.NoError(s, err)
			assert.True(s, got.Favorite)
			assert.Len(s, got.Tracks, 2)
			listed, err := store.Albums(ctx, "srv", "")
			require.NoError(s, err)
			assert.Contains(s, ids(listed), "x")

			s.Step("an album the server's browser doesn't know comes from the catalog")
			m.MarkChanged(ctx, "srv", source.ItemAlbum, "y", &on, nil)
			require.Eventually(s, liked("y"), testenv.Wait, time.Millisecond)

			s.Step("a followed artist shows and survives the next walk")
			m.MarkChanged(ctx, "srv", source.ItemArtist, "new", &on, nil)
			require.Eventually(s, liked("new"), testenv.Wait, time.Millisecond)
			server.set(func() { server.stamp = "s2" })
			_, err = m.Sync(ctx, "srv", nil)
			require.NoError(s, err)
			_, artists := favoriteItemIDs(s.T, m)
			assert.Equal(s, []string{"new"}, artists)
		}},
		// An album or artist added from the catalog is browsable before the next sync,
		// its marks stay what the app set, and an unsaved one stays off the list.
		{"an added item is stored for browsing", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			store := serverStore(s.T)
			on := true
			four := 4
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemAlbum, "al", &on, nil))
			require.NoError(s, store.SetMark(ctx, "srv", source.ItemTrack, "t1", nil, &four))

			s.Step("a saved album and its tracks are listed with the app's marks")
			require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "al", Name: "Liked", Artist: "Artist", ArtistID: "ar",
				Artists: []source.ArtistRef{{ID: "ar", Name: "Artist"}},
				Tracks: []source.Track{{ID: "t1", Title: "One", AlbumID: "al", Album: "Liked", Favorite: true},
					{ID: "t2", Title: "Two", AlbumID: "al", Album: "Liked"}, {ID: "t3", Title: "Three", Favorite: true}}}, true))
			assert.Equal(s, []string{"al"}, albumNames(s.T, store, "srv"))
			album, err := store.Album(ctx, "srv", "al")
			require.NoError(s, err)
			assert.True(s, album.Favorite)
			require.Len(s, album.Tracks, 3, "a track without an album id joins the album")
			for _, tr := range album.Tracks {
				assert.False(s, tr.Favorite, "the service's like of %s isn't written", tr.ID)
				assert.Equal(s, map[string]int{"t1": 4}[tr.ID], tr.Rating, tr.ID)
			}
			artists, err := store.Artists(ctx, "srv")
			require.NoError(s, err)
			assert.Len(s, artists, 1)

			s.Step("an artist is added without marks")
			require.NoError(s, store.AddServerArtist(ctx, "srv", source.Artist{ID: "new", Name: "Followed", Favorite: true}))
			info, err := store.ArtistInfo(ctx, "srv", "new")
			require.NoError(s, err)
			assert.Equal(s, "Followed", info.Name)
			assert.False(s, info.Favorite, "marks are the caller's")

			s.Step("a hostile id is refused")
			assert.Error(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "bad\x00id"}, true))
			assert.Error(s, store.AddServerArtist(ctx, "srv", source.Artist{ID: ""}))

			s.Step("an unsaved album gets a row off the list and takes no album off it")
			for _, id := range []string{"al", "liked"} {
				require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: id, Name: id, Tracks: []source.Track{{ID: id + "1"}}}, false))
			}
			assert.Equal(s, []string{"al"}, albumNames(s.T, store, "srv"))
			got, err := store.Album(ctx, "srv", "liked")
			require.NoError(s, err)
			assert.Len(s, got.Tracks, 1)
		}},
		// Nothing is fetched for an item the index holds or a library without a sync.
		{"nothing is fetched for what the index holds", func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(2)
			online := &onlineServer{catalogServer: server, albums: map[string]source.Album{"x": {ID: "x"}}, artists: map[string]source.Artist{"x": {ID: "x"}}}
			m, _ := catalogManagerOf(t, server, online)
			requests := func() int32 { return online.calls.Load() + server.live.Load() }

			m.indexFavorite(ctx, "srv", source.ItemAlbum, "x")
			m.indexFavorite(ctx, "srv", source.ItemArtist, "x")
			require.Zero(t, requests(), "unsynced")

			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			before := requests()
			m.indexFavorite(ctx, "srv", source.ItemAlbum, "al")
			m.indexFavorite(ctx, "srv", source.ItemArtist, "ar")
			m.indexFavorite(ctx, "srv", source.ItemTrack, "t0")
			assert.Equal(t, before, requests(), "indexed")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A walk stores what the server lists, removes what it dropped and counts
// only once it is complete.
func TestAWalkBringsTheIndexUpToTheServer(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A walk stores the catalog with the slower fields, follows what the server
		// drops, and removes nothing on a list it can't trust to be whole.
		{"stores and removes", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(5)
			assert.Contains(s, source.Capabilities(server), source.CapScan)
			m, store := catalogManager(s.T, server)

			s.Step("a server with a catalog can be scanned")
			assert.NoError(s, m.CanScan("srv"))
			assert.Error(s, m.CanScan("nope"))

			s.Step("the first walk stores every track and marks the library synced")
			var done []int
			stats, err := m.Scan(ctx, "srv", func(d, _ int) { done = append(done, d) })
			require.NoError(s, err)
			assert.Equal(s, 5, stats.Seen)
			assert.Equal(s, []int{2, 4, 5}, done)
			assert.True(s, store.Synced(ctx, "srv"))
			got, err := store.Track(ctx, "srv", "t3")
			require.NoError(s, err)
			assert.Equal(s, "Bach", got.Composer)
			assert.Equal(s, 320, got.Bitrate)

			s.Step("a later walk removes what the server dropped")
			server.set(func() { server.tracks = server.tracks[:4]; server.stamp = "s2" })
			stats, err = m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			assert.Equal(s, 1, stats.Removed)
			assert.Equal(s, 4, stored(s, store))
			stamp, _, err := store.CatalogState(ctx, "srv")
			require.NoError(s, err)
			assert.Equal(s, "s2", stamp)

			s.Step("a repeated track counts once, so a hidden one isn't proven gone")
			all := server.tracks
			server.set(func() {
				server.tracks = []source.Track{all[0], all[1], all[1], all[2]}
				server.stamp = "s3"
			})
			_, err = m.Scan(ctx, "srv", nil)
			require.Error(s, err)
			assert.Equal(s, 4, stored(s, store), "t3 didn't come")

			s.Step("a library past the bound is not known in full, whatever the total says")
			m.maxCatalog = 3
			server.set(func() { server.tracks, server.total, server.stamp = all, 3, "s4" })
			_, err = m.Sync(ctx, "srv", nil)
			require.ErrorIs(s, err, errCatalogTooLarge)
			assert.Equal(s, 4, stored(s, store))
			m.mu.RLock()
			defer m.mu.RUnlock()
			assert.Greater(s, time.Until(m.nextWalk["srv"]), walkEvery-time.Minute, "an hour won't change this")
		}},
		// Browsing and lookups stay live until a walk was complete: an unread partial
		// walk isn't a catalog.
		{"a first sync counts once complete", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			server := newCatalogServer(4)
			server.pageErr, server.failAt = errors.New("timeout"), 2
			m, store := catalogManager(s.T, server)

			s.Step("a failed first sync stays unread and browsing stays live")
			_, err := m.Scan(ctx, "srv", nil)
			require.Error(s, err)
			assert.False(s, store.Synced(ctx, "srv"))
			b, err := m.Browser(ctx, "srv")
			require.NoError(s, err)
			assert.Same(s, server, b)

			s.Step("the partial walk answers for no track while the server is down")
			server.set(func() { server.pingErr = errors.New("connection refused") })
			_, err = m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "t0"}})
			assert.Error(s, err)

			s.Step("the next sync starts over and completes")
			server.set(func() { server.pingErr, server.pageErr = nil, nil })
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(s, err)
			assert.True(s, store.Synced(ctx, "srv"))
			assert.Equal(s, 4, stored(s, store))

			s.Step("browsing then answers from the index without asking the server")
			server.live.Store(0)
			b, err = m.Browser(ctx, "srv")
			require.NoError(s, err)
			album, err := b.Album(ctx, "al")
			require.NoError(s, err)
			assert.Equal(s, "Album", album.Name)
			require.Len(s, album.Tracks, 4)
			page, err := b.(source.TrackPager).TrackPage(ctx, source.TrackQuery{Limit: 2, Sort: source.SortTitle})
			require.NoError(s, err)
			assert.Equal(s, 4, page.Total)
			assert.Equal(s, source.SortTitle, page.Sort)
			assert.Equal(s, "t0", page.Tracks[0].ID)
			assert.Equal(s, "srv", page.Tracks[0].Library)
			found, err := b.Search(ctx, "track 3", 10)
			require.NoError(s, err)
			require.Len(s, found.Tracks, 1)
			assert.Zero(s, server.live.Load(), "the server wasn't asked")
		}},
		// The album list holds what the source lists now; an album that only a track
		// names, or that the source stopped listing, stays off it and still opens.
		{"only listed albums are listed", func(t *testing.T) {
			ctx := context.Background()
			server := newCatalogServer(3)
			server.tracks[1].AlbumID, server.tracks[1].Album = "b", "Other"
			server.tracks[2].AlbumID, server.tracks[2].Album = "old", "Old"
			server.moreAlbums = []source.Album{{ID: "old", Name: "Old"}}
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			listed, err := store.Albums(ctx, "srv", "")
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"al", "old"}, ids(listed))

			server.set(func() { server.moreAlbums = nil })
			_, err = m.Scan(ctx, "srv", nil)
			require.NoError(t, err)
			listed, err = store.Albums(ctx, "srv", "")
			require.NoError(t, err)
			assert.Equal(t, []string{"al"}, ids(listed))
			for _, id := range []string{"b", "old"} {
				got, err := store.Album(ctx, "srv", id)
				require.NoError(t, err)
				assert.Len(t, got.Tracks, 1, id)
			}
		}},
		// A Subsonic total is a guess, so the albums' track counts decide when a walk
		// saw everything, whichever way the guess is off. An exact total stays.
		{"albums decide an estimated total", func(t *testing.T) {
			for _, tt := range []struct {
				name        string
				estimated   bool
				total       int
				albumTracks int
				synced      bool
			}{
				{"a guess that is too high", true, 100, 5, true},
				{"a guess that is too low hides a short walk", true, 3, 6, false},
				{"no album counts leave the guess", true, 6, 0, false},
				{"an exact total", false, 5, 9, true},
			} {
				t.Run(tt.name, func(t *testing.T) {
					server := newCatalogServer(5)
					server.estimated, server.total, server.albumTracks = tt.estimated, tt.total, tt.albumTracks
					m, store := catalogManager(t, server)
					_, err := m.Sync(context.Background(), "srv", nil)
					assert.Equal(t, tt.synced, err == nil)
					assert.Equal(t, tt.synced, store.Synced(context.Background(), "srv"))
				})
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A recheck, as after a change of network, can build a library that Add is
// still building. Add then replaces that source under the recheck's ping, so
// Add's own check has to run for the first sync to start.
func TestAnAddedLibrarySyncsThroughARecheck(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	server := newCatalogServer(1)
	server.ping = make(chan struct{})
	// built counts the builds of the library once it is in the store.
	var built atomic.Int32
	adding, add := make(chan struct{}), make(chan struct{})
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		// Add's own build is the first of those; the one before tries the config.
		if libs, _ := store.Libraries(ctx); len(libs) == 1 && built.Add(1) == 1 {
			close(adding)
			<-add
		}
		server.set(func() { server.lib = l })
		return &struct{ *catalogServer }{server}, nil
	}}, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	synced := make(chan string, 4)
	m.StartCatalogs(ctx, CatalogHooks{Sync: func(id string) { synced <- id }})

	added := make(chan error, 1)
	go func() {
		_, err := m.Add(ctx, "fake", "Server", map[string]any{"url": "http://a"}, nil)
		added <- err
	}()
	<-adding
	go m.Recheck(ctx)
	require.Eventually(t, func() bool { return built.Load() == 2 }, testenv.Wait, time.Millisecond)
	close(add)
	require.NoError(t, <-added)
	// Time for Add's check to find the recheck still running.
	time.Sleep(50 * time.Millisecond)
	close(server.ping)

	select {
	case <-synced:
	case <-time.After(testenv.Wait):
		t.Fatal("the first sync was never started")
	}
}

// What lies beyond a cut list stays: albums on the album list, and follows.
func TestACutListKeepsAlbumsAndFollows(t *testing.T) {
	ctx := t.Context()
	follows := []string{"ar", "bo", "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9"}
	server := &followServer{catalogServer: newCatalogServer(3), followed: follows}
	server.tracks[2].AlbumID, server.tracks[2].Album = "old", "Old"
	server.moreAlbums = []source.Album{{ID: "old", Name: "Old"}}
	m, store := catalogManagerOf(t, server.catalogServer, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	syncOff(t, m, "srv")

	server.set(func() {
		server.stamp, server.cut = "s2", true
		server.tracks, server.moreAlbums, server.followed = server.tracks[:2], nil, []string{"ar"}
	})
	_, err = m.Sync(ctx, "srv", nil)
	require.NoError(t, err)

	albums, err := store.Albums(ctx, "srv", "")
	require.NoError(t, err)
	var ids []string
	for _, a := range albums {
		ids = append(ids, a.ID)
	}
	assert.ElementsMatch(t, []string{"al", "old"}, ids)
	assert.Equal(t, follows, followedIDs(t, m))

	_, err = m.Scan(ctx, "srv", nil)
	assert.NoError(t, err, "nothing is taken off, so there is nothing to confirm")
	assert.Equal(t, follows, followedIDs(t, m))
}

// A cut sync that doesn't get to its end leaves the albums beyond the cap
// listed.
func TestACutSyncEndingEarlyKeepsTheAlbums(t *testing.T) {
	for name, asks := range map[string]bool{"cancelled during the pages": false, "a question about favorites": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			server := newCatalogServer(4)
			for i := range server.tracks {
				server.tracks[i].Favorite = true
			}
			server.tracks[3].AlbumID, server.tracks[3].Album = "old", "Old"
			server.moreAlbums = []source.Album{{ID: "old", Name: "Old"}}
			m, store := catalogManager(t, server)
			_, err := m.Scan(ctx, "srv", nil)
			require.NoError(t, err)

			server.set(func() {
				server.stamp, server.cut = "s2", true
				server.tracks, server.moreAlbums = server.tracks[:3], nil
				if !asks {
					server.onPage = cancel
				}
			})
			_, err = m.Scan(ctx, "srv", nil)
			if asks {
				var pending *ClearPending
				require.ErrorAs(t, err, &pending)
				assert.Zero(t, pending.Tracks, "a cut sync removes no tracks")
				assert.Equal(t, 4, pending.Favorites)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}

			albums, err := store.Albums(t.Context(), "srv", "")
			require.NoError(t, err)
			var ids []string
			for _, a := range albums {
				ids = append(ids, a.ID)
			}
			assert.ElementsMatch(t, []string{"al", "old"}, ids)
		})
	}
}
