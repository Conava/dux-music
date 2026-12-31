package cache

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// server is a remote library whose every track is 40 bytes of its id.
type server struct {
	lib source.Library
	url string
	*catalog
}

// catalog is what the fake server lists; fail makes every listing fail.
type catalog struct {
	mu        sync.Mutex
	albums    map[string][]string
	artists   map[string][]string
	playlists map[string][]string
	favs      []string
	fail      bool
	// answered runs after the favorites were read, before the answer is sent.
	answered func()
	// audio maps a track id to a file served instead of the 40 bytes.
	audio map[string]string
	// hits counts the downloads of each track; a track in hold is sent
	// only once its channel closes.
	hits map[string]int
	hold map[string]chan struct{}
	// broken answers this many downloads of a track with an error.
	broken map[string]int
	// gone lists tracks the server no longer knows.
	gone map[string]bool
	// refuse fails every stream lookup; lookups counts them.
	refuse  error
	lookups int
	// wait is what the gate says; later fails the lookups of single tracks.
	wait  time.Duration
	later map[string]error
	// listed counts the reads of playlists and albums and listedAt has when they
	// were made; atList runs before one.
	listed   map[string]int
	listedAt []time.Time
	atList   func()
	// down has the server answer 502 to everything, bad to these downloads.
	down bool
	bad  map[string]bool
	// spared is the one download it still answers while it is down.
	spared string
	// favAlbums are the favorite albums, refused an album that can't be read.
	favAlbums []string
	refused   string
	// cut says the saved lists are read only in part.
	cut bool
}

func (c *catalog) list(id string) {
	c.mu.Lock()
	at := c.atList
	if c.listed == nil {
		c.listed = map[string]int{}
	}
	c.listed[id]++
	c.listedAt = append(c.listedAt, time.Now())
	c.mu.Unlock()
	if at != nil {
		at()
	}
}

func (c *catalog) set(fn func(*catalog)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(c)
}

func (s *server) tracks(ids []string) []source.Track {
	out := []source.Track{}
	for _, id := range ids {
		out = append(out, source.Track{Library: s.lib.ID, ID: id, Title: id})
	}
	return out
}

func (s *server) err() error {
	if s.fail {
		return errors.New("server down")
	}
	return nil
}

func (s *server) Library() source.Library { return s.lib }
func (s *server) Close() error            { return nil }
func (s *server) Track(_ context.Context, id string) (source.Track, error) {
	s.mu.Lock()
	gone := s.gone[id]
	s.mu.Unlock()
	if gone {
		return source.Track{}, source.ErrNotFound
	}
	return source.Track{Library: s.lib.ID, ID: id, Title: id}, nil
}
func (s *server) StreamURL(_ context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookups++
	return s.url + "/" + id, cmp.Or(s.refuse, s.later[id])
}
func (s *server) StreamsWait() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wait
}
func (s *server) Ping(context.Context) (source.ServerInfo, error)         { return source.ServerInfo{}, nil }
func (s *server) SetFavorite(context.Context, string, string, bool) error { return nil }
func (s *server) Favorites(context.Context) (source.SearchResult, error) {
	s.list("favorites")
	s.mu.Lock()
	res := source.SearchResult{Tracks: s.tracks(s.favs), Cut: s.cut}
	for _, id := range s.favAlbums {
		res.Albums = append(res.Albums, source.Album{ID: id})
	}
	answered, err := s.answered, s.err()
	s.mu.Unlock()
	if answered != nil {
		answered()
	}
	return res, err
}
func (s *server) Artists(context.Context) ([]source.Artist, error) { return nil, nil }
func (s *server) ListsCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cut
}
func (s *server) Albums(_ context.Context, artist string) ([]source.Album, error) {
	s.list("albums")
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []source.Album
	for id := range s.albums {
		if artist == "" {
			out = append(out, source.Album{ID: id})
		}
	}
	for _, id := range s.artists[artist] {
		out = append(out, source.Album{ID: id})
	}
	return out, s.err()
}
func (s *server) Album(_ context.Context, id string) (source.Album, error) {
	s.list(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone[id] {
		return source.Album{}, source.ErrNotFound
	}
	if id == s.refused {
		return source.Album{}, errors.New("no")
	}
	return source.Album{ID: id, Tracks: s.tracks(s.albums[id])}, s.err()
}
func (s *server) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}
func (s *server) Playlists(context.Context) ([]source.Playlist, error) { return nil, nil }
func (s *server) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.list(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	return source.Playlist{ID: id, Name: "List " + id, Tracks: s.tracks(s.playlists[id])}, s.err()
}

type noSecrets struct{}

func (noSecrets) Get(string, string) (string, error) { return "", nil }
func (noSecrets) Set(string, string, string) error   { return nil }
func (noSecrets) Delete(string) error                { return nil }

type env struct {
	c     *Cache
	m     *library.Manager
	store *library.Store
	lib   string
	cat   *catalog
	// cfgDir holds cache.json.
	cfgDir string
}

func newCatalog() *catalog {
	return &catalog{
		albums:    map[string][]string{"A1": {"a", "b"}, "A2": {"c"}},
		artists:   map[string][]string{"R": {"A2"}},
		playlists: map[string][]string{"P": {"b", "d"}},
		favs:      []string{"e"},
		hits:      map[string]int{},
		hold:      map[string]chan struct{}{},
		broken:    map[string]int{},
	}
}

// setup opens a cache over one fake server library; dir holds the cache,
// libCfg is the library's config and prep runs before the cache opens, for
// migrations.
func setup(t *testing.T, dir string, libCfg map[string]any, prep func(e *env)) *env {
	t.Helper()
	ctx := context.Background()
	cat := newCatalog()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cat.mu.Lock()
		file := cat.audio[r.URL.Path[1:]]
		cat.hits[r.URL.Path[1:]]++
		hold := cat.hold[r.URL.Path[1:]]
		broken := cat.broken[r.URL.Path[1:]] > 0
		away := cat.down && r.URL.Path[1:] != cat.spared || cat.bad[r.URL.Path[1:]]
		if broken {
			cat.broken[r.URL.Path[1:]]--
		}
		cat.mu.Unlock()
		if away {
			http.Error(w, "away", http.StatusBadGateway)
			return
		}
		if broken {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		if file != "" {
			http.ServeFile(w, r, file)
			return
		}
		// Stand-ins for audio: under Go's sniffed text type they would be an error.
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte(strings.Repeat(r.URL.Path[1:], 40)[:40]))
	}))
	t.Cleanup(srv.Close)
	libraryDB := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", libraryDB, func(path string) (*library.Store, error) { return library.Open(ctx, path) })
	store, err := library.Open(ctx, libraryDB)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	reg := source.Registry{"fake": func(lib source.Library, _ source.Env) (source.Source, error) {
		return &server{lib: lib, url: srv.URL, catalog: cat}, nil
	}, "plain": func(lib source.Library, _ source.Env) (source.Source, error) {
		return &plain{&server{lib: lib, url: srv.URL, catalog: cat}}, nil
	}, "syncing": func(lib source.Library, _ source.Env) (source.Source, error) {
		return syncing{&server{lib: lib, url: srv.URL, catalog: cat}}, nil
	}, "online": func(lib source.Library, _ source.Env) (source.Source, error) {
		s := &server{lib: lib, url: srv.URL, catalog: cat}
		return &online{remote: s, s: s}, nil
	}}
	m := library.NewManager(store, reg, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	if libCfg == nil {
		libCfg = map[string]any{}
	}
	lib, err := m.Add(ctx, "fake", "Srv", map[string]any{}, nil)
	require.NoError(t, err)
	for k, v := range libCfg {
		require.NoError(t, m.SetConfig(ctx, lib.ID, k, v))
	}
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "tracks")
		require.NoError(t, os.Mkdir(dir, 0o700))
		testenv.Template(t, "cache", filepath.Join(dir, "index.db"), func(path string) (*library.DB, error) {
			return library.OpenDB(ctx, path, migrations)
		})
	}
	e := &env{m: m, store: store, lib: lib.ID, cat: cat, cfgDir: t.TempDir()}
	if prep != nil {
		prep(e)
	}
	c, err := Open(ctx, Config{Dir: dir, ConfigDir: e.cfgDir, Libraries: m})
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	m.SetOffline(c)
	c.limit, c.pause = 1000, 0
	e.c = c
	return e
}

// setRules replaces the rules; a rule without a library gets the env's.
func (e *env) setRules(t *testing.T, rules ...Rule) {
	t.Helper()
	rules = slices.Clone(rules)
	for i := range rules {
		if rules[i].Library == "" {
			rules[i].Library = e.lib
		}
	}
	require.NoError(t, e.c.editRules(func([]Rule) ([]Rule, error) { return rules, nil }))
}

// drain downloads everything queued, as run would.
func (e *env) drain(t *testing.T) {
	t.Helper()
	for {
		e.c.mu.Lock()
		if len(e.c.queue) == 0 {
			e.c.mu.Unlock()
			return
		}
		j := e.c.queue[0]
		e.c.queue = e.c.queue[1:]
		delete(e.c.queued, j.track.Ref())
		e.c.mu.Unlock()
		require.NoError(t, e.c.fetch(context.Background(), j))
	}
}

func (e *env) sync(t *testing.T) {
	t.Helper()
	e.c.Sync(context.Background(), e.lib, all)
	e.drain(t)
}

func cached(t *testing.T, c *Cache) []string {
	ids, err := column(context.Background(), c.db, "SELECT id FROM entries")
	require.NoError(t, err)
	if ids == nil {
		ids = []string{}
	}
	return ids
}

func (e *env) play(t *testing.T, id string) {
	t.Helper()
	e.c.Played(context.Background(), source.Track{Library: e.lib, ID: id})
	e.drain(t)
}

func album(id string) Rule    { return Rule{Kind: KindAlbum, ID: id} }
func playlist(id string) Rule { return Rule{Kind: KindPlaylist, ID: id} }
func played(l Limit) Rule     { return Rule{Kind: KindPlayed, Limit: &l} }

// Removing a rule, or a track leaving a rule's scope, deletes only the
// copies no other rule holds.
func TestRuleCoverage(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		rules  []Rule
		before func(e *env)
		change func(t *testing.T, e *env)
		want   []string
	}{
		{name: "another rule still holds a track", rules: []Rule{album("A1"), playlist("P")},
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, playlist("P"))) },
			want:   []string{"a", "b"}},
		{name: "a removed rule's own tracks go", rules: []Rule{album("A1")},
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1"))) },
			want:   []string{}},
		{name: "a track leaving a playlist goes", rules: []Rule{playlist("P")},
			change: func(t *testing.T, e *env) { e.cat.playlists["P"] = []string{"b"}; e.sync(t) },
			want:   []string{"b"}},
		{name: "an unfavorited track goes", rules: []Rule{{Kind: KindFavorites}, album("A1")},
			change: func(t *testing.T, e *env) { e.cat.favs = []string{"a"}; e.c.Favorited(ctx, e.lib) },
			want:   []string{"a", "b"}},
		{name: "a failing server shrinks nothing", rules: []Rule{playlist("P"), {Kind: KindEverything}},
			change: func(t *testing.T, e *env) { e.cat.fail = true; e.sync(t) },
			want:   []string{"a", "b", "c", "d"}},
		{name: "played keeps what it holds", rules: []Rule{album("A1"), played(Limit{Songs: 10})},
			before: func(e *env) { e.c.Played(ctx, source.Track{Library: e.lib, ID: "a"}) },
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1"))) },
			want:   []string{"a"}},
		{name: "removing played deletes what only it held", rules: []Rule{album("A2"), played(Limit{Songs: 10})},
			before: func(e *env) {
				e.c.Played(ctx, source.Track{Library: e.lib, ID: "c"})
				e.c.Played(ctx, source.Track{Library: e.lib, ID: "x"})
			},
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, Rule{Kind: KindPlayed})) },
			want:   []string{"c"}},
		{name: "an artist rule keeps its albums", rules: []Rule{{Kind: KindArtist, ID: "R"}, album("A1")},
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1"))) },
			want:   []string{"c"}},
		{name: "a track kept by hand outlives its rule", rules: []Rule{album("A1")},
			before: func(e *env) { require.NoError(t, keep(e, true, "a")) },
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1"))) },
			want:   []string{"a"}},
		{name: "letting a track go deletes it",
			before: func(e *env) { require.NoError(t, keep(e, true, "a")) },
			change: func(t *testing.T, e *env) { require.NoError(t, keep(e, false, "a")) },
			want:   []string{}},
		{name: "letting go leaves what a rule holds", rules: []Rule{album("A1")},
			before: func(e *env) { require.NoError(t, keep(e, true, "a")) },
			change: func(t *testing.T, e *env) { require.NoError(t, keep(e, false, "a")) },
			want:   []string{"a", "b"}},
		{name: "a kept local playlist holds its server tracks", rules: []Rule{album("A1")},
			before: func(e *env) {
				e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) {
					return []source.Track{{Library: e.lib, ID: "a"}, {Library: "elsewhere", ID: "z"}}, nil
				}
				require.NoError(t, e.c.writeKey("localPlaylists", []string{"L"}))
			},
			change: func(t *testing.T, e *env) { require.NoError(t, e.c.RemoveRule(ctx, e.lib, album("A1"))) },
			want:   []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.setRules(t, tt.rules...)
			if tt.before != nil {
				tt.before(e)
			}
			e.sync(t)
			tt.change(t, e)
			e.drain(t)
			assert.ElementsMatch(t, tt.want, cached(t, e.c))
		})
	}
}

// The size limit evicts only dynamic copies, least recently played first;
// a pinned copy that doesn't fit is dropped and stops syncing.
func TestEviction(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		limit int64
		rules []Rule
		plays []string
		// lower is a limit set after the plays.
		lower    int64
		want     []string
		full     bool
		overPins bool
		// unasked is a track that is never downloaded.
		unasked string
	}{
		{name: "least recently played goes first", limit: 120, rules: []Rule{album("A2"), played(Limit{Songs: 10})},
			plays: []string{"x", "y", "z"}, want: []string{"c", "y", "z"}},
		{name: "pinned copies never go for played ones", limit: 80, rules: []Rule{album("A1"), played(Limit{Songs: 10})},
			plays: []string{"x"}, want: []string{"a", "b"}},
		{name: "a pinned copy that doesn't fit stops syncing", limit: 80, rules: []Rule{album("A1"), album("A2")},
			want: []string{"a", "b"}, full: true},
		{name: "once one doesn't fit, those queued behind it aren't fetched", limit: 40, rules: []Rule{album("A1"), album("A2")},
			want: []string{"a"}, full: true, unasked: "c"},
		{name: "a played track already pinned stays", limit: 80, rules: []Rule{album("A1"), played(Limit{Songs: 10})},
			plays: []string{"a"}, want: []string{"a", "b"}},
		{name: "a played track a rule pins stays over the limit", limit: 80, rules: []Rule{album("A1"), album("A2"), played(Limit{Songs: 10})},
			plays: []string{"c"}, want: []string{"a", "b", "c"}, full: true},
		{name: "a lowered limit keeps the pinned ones", limit: 1000, rules: []Rule{album("A1"), played(Limit{Songs: 10})},
			plays: []string{"x"}, lower: 40, want: []string{"a", "b"}, overPins: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.c.limit = tt.limit
			e.setRules(t, tt.rules...)
			e.sync(t)
			for _, id := range tt.plays {
				e.play(t, id)
				_, err := e.c.db.Exec("UPDATE entries SET played = played - 10 WHERE played > 0")
				require.NoError(t, err)
			}
			if tt.lower > 0 {
				e.c.limit = tt.lower
				require.NoError(t, e.c.evict(ctx, source.Ref{}, false))
			}
			assert.ElementsMatch(t, tt.want, cached(t, e.c))
			assert.Zero(t, e.hits(tt.unasked))
			st, err := e.c.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.full, st.Full)
			if tt.overPins {
				assert.True(t, st.PinnedOverLimit)
			}
		})
	}
}

// insert adds a copy without a file, size and last play given.
func (e *env) insert(t *testing.T, id string, size, played int64) {
	t.Helper()
	_, err := e.c.db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track, played)
		VALUES (?, ?, ?, ?, 1, 1, '{}', ?)`, e.lib, id, filepath.Join(t.TempDir(), id), size, played)
	require.NoError(t, err)
}

// Dynamic rules hold up to their own limit, a song count or a size, and let
// go of what falls out.
func TestDynamicLimits(t *testing.T) {
	const mb = 1 << 20
	tests := []struct {
		name          string
		kind          string
		before, after Limit
		top           [2][]string
		want          []string
	}{
		{name: "played by songs", kind: KindPlayed, before: Limit{Songs: 3}, after: Limit{Songs: 2}, want: []string{"q", "r"}},
		{name: "played by size", kind: KindPlayed, before: Limit{Bytes: 30 * mb}, after: Limit{Bytes: 20 * mb}, want: []string{"q", "r"}},
		{name: "most played by songs", kind: KindMostPlayed, before: Limit{Songs: 3}, after: Limit{Songs: 2},
			top: [2][]string{{"p", "q", "r"}, {"r", "p", "q"}}, want: []string{"r", "p"}},
		{name: "most played by size", kind: KindMostPlayed, before: Limit{Bytes: 30 * mb}, after: Limit{Bytes: 20 * mb},
			top: [2][]string{{"p", "q", "r"}, {"r", "p", "q"}}, want: []string{"r", "p"}},
		{name: "most played moves with the counts", kind: KindMostPlayed, before: Limit{Songs: 2}, after: Limit{Songs: 2},
			top: [2][]string{{"p", "q"}, {"q", "r"}}, want: []string{"q", "r"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t, "", nil, nil)
			e.c.limit = 1 << 30
			for i, id := range []string{"p", "q", "r"} {
				e.insert(t, id, 8*mb, int64(100+i))
			}
			top := tt.top[0]
			e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) {
				var out []source.Track
				for _, id := range top {
					out = append(out, source.Track{Library: e.lib, ID: id}, source.Track{Library: "other", ID: id})
				}
				return out, nil
			}
			e.setRules(t, Rule{Kind: tt.kind, Limit: &tt.before})
			e.c.refresh(ctx, e.lib, true)
			require.ElementsMatch(t, []string{"p", "q", "r"}, cached(t, e.c))

			top = tt.top[1]
			e.setRules(t, Rule{Kind: tt.kind, Limit: &tt.after})
			e.c.refresh(ctx, e.lib, true)
			e.drain(t)
			assert.ElementsMatch(t, tt.want, cached(t, e.c))
		})
	}
}

// heldError is a request the service wants sent later.
type heldError struct{ error }

func (heldError) HeldFor() time.Duration { return time.Millisecond }
func (e heldError) Unwrap() error        { return e.error }

// A service that refuses holds the downloads up and loses none: a short hold
// ends none, a refused connection is asked for one track, and a track that only
// waits for its turn holds nothing else up.
func TestARefusalHoldsDownloadsUpAndLosesNone(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setUp func(c *catalog)
		// held checks what goes on while the refusal stands.
		held func(t *testing.T, e *env)
	}{
		{"a short hold", func(c *catalog) { c.refuse = heldError{source.ErrRateLimited} }, func(t *testing.T, e *env) {
			require.Eventually(t, func() bool {
				var n int
				e.cat.set(func(c *catalog) { n = c.lookups })
				return n >= 1
			}, testenv.Wait, time.Millisecond)
		}},
		{"a refused connection", func(c *catalog) { c.refuse, c.wait = source.ErrBotCheck, time.Hour }, func(t *testing.T, e *env) {
			require.Eventually(t, func() bool { return e.waits(t) == source.ErrBotCheck.Code }, testenv.Wait, time.Millisecond)
			time.Sleep(50 * time.Millisecond)
			e.cat.set(func(c *catalog) { assert.Equal(t, 1, c.lookups, "one track is asked for, not every one") })
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.c.poll = 5 * time.Millisecond
			e.setRules(t, album("A1"), album("A2"))
			e.cat.set(tt.setUp)
			e.c.Start()
			e.c.Sync(context.Background(), e.lib, all)
			tt.held(t, e)
			e.cat.set(func(c *catalog) { c.refuse, c.wait, c.later = nil, 0, nil })
			require.Eventually(t, func() bool { return len(cached(t, e.c)) == 3 }, testenv.Wait, 10*time.Millisecond)
			assert.Empty(t, e.waits(t))
		})
	}
}

func (e *env) lookups() (n int) {
	e.cat.set(func(c *catalog) { n = c.lookups })
	return n
}
