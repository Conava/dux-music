package cache

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/loudness"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/transfer"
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
	res := source.SearchResult{Tracks: s.tracks(s.favs)}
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

func keep(e *env, on bool, id string) error {
	return e.c.Keep(context.Background(), []source.Ref{{Library: e.lib, ID: id}}, on)
}

// Keeping a track works with the cache full; a track the server doesn't
// know refuses the whole request and keeps nothing.
func TestKeepNeedsNoRoomOrEveryTrack(t *testing.T) {
	tests := []struct {
		name  string
		full  bool
		gone  bool
		saved []string
	}{
		{"cache full", true, false, []string{"a", "b"}},
		{"one track gone", false, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.c.full = tt.full
			e.cat.gone = map[string]bool{"b": tt.gone}
			refs := []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}}
			err := e.c.Keep(context.Background(), refs, true)
			if tt.gone {
				require.ErrorIs(t, err, source.ErrNotFound)
			} else {
				require.NoError(t, err)
			}
			e.drain(t)
			assert.ElementsMatch(t, tt.saved, cached(t, e.c))
			st, err := e.c.KeepState(context.Background(), refs)
			require.NoError(t, err)
			assert.Equal(t, len(tt.saved), st.Kept)
		})
	}
}

// A copy no download finished is fetched by the next sync; letting a track go
// makes room again, and clearing ends it.
func TestKeptTrackSurvivesASyncAndClear(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	_, err := e.c.db.ExecContext(ctx, "INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'b', ?, 1)", e.lib, keptKey)
	require.NoError(s, err)

	s.Step("removing a kept track makes room: what didn't fit is fetched")
	e.c.full = true
	require.NoError(s, keep(e, false, "a"))
	require.Eventually(s, func() bool { e.drain(s.T); return len(cached(s.T, e.c)) == 1 }, testenv.Wait, 20*time.Millisecond)
	assert.Equal(s, []string{"b"}, cached(s.T, e.c))

	s.Step("a kept track without a copy is fetched by the next sync")
	_, err = e.c.db.ExecContext(ctx, "INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'a', ?, 1)", e.lib, keptKey)
	require.NoError(s, err)
	e.sync(s.T)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "b"}, cached(s.T, e.c))
	st, err := e.c.KeepState(ctx, []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "c"}})
	require.NoError(s, err)
	assert.Equal(s, KeepState{Kept: 1}, st)

	s.Step("clearing ends it")
	require.NoError(s, e.c.Clear(ctx, e.lib))
	e.sync(s.T)
	e.drain(s.T)
	assert.Empty(s, cached(s.T, e.c))
}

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
	}{
		{name: "least recently played goes first", limit: 120, rules: []Rule{album("A2"), played(Limit{Songs: 10})},
			plays: []string{"x", "y", "z"}, want: []string{"c", "y", "z"}},
		{name: "pinned copies never go for played ones", limit: 80, rules: []Rule{album("A1"), played(Limit{Songs: 10})},
			plays: []string{"x"}, want: []string{"a", "b"}},
		{name: "a pinned copy that doesn't fit stops syncing", limit: 80, rules: []Rule{album("A1"), album("A2")},
			want: []string{"a", "b"}, full: true},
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

func TestMigrateConfig(t *testing.T) {
	tests := []struct {
		name string
		old  map[string]any
		want []Rule
		keep bool
	}{
		{name: "played", old: map[string]any{"mode": "played"}, want: []Rule{played(Limit{Bytes: 5 << 30})}},
		{name: "favorites with playlists", old: map[string]any{"mode": "favorites", "playlists": []any{"P", "Q"}},
			want: []Rule{{Kind: KindFavorites}, playlist("P"), playlist("Q")}},
		{name: "everything", old: map[string]any{"mode": "all", "playlists": []any{}}, want: []Rule{{Kind: KindEverything}}},
		{name: "chosen playlists only", old: map[string]any{"mode": "playlists", "playlists": []any{"P"}}, want: []Rule{playlist("P")}},
		{name: "off", old: map[string]any{"mode": "off"}, want: []Rule{}},
		{name: "already rules", old: map[string]any{"rules": []any{}, "mode": "all"}, keep: true},
		{name: "nothing set", old: nil, keep: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := migrateConfig(tt.old, 5<<30)
			require.Equal(t, !tt.keep, ok)
			if tt.keep {
				return
			}
			assert.NotContains(t, got, "mode")
			assert.NotContains(t, got, "playlists")
			assert.Equal(t, tt.want, got["rules"])
		})
	}
}

// Moving an older cache to rules deletes none of its copies, also those no
// rule covers.
func TestMigrationKeepsCopies(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "tracks")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "x"), 0o700))
	var files []string
	old := func(e *env) {
		lib := e.lib
		db, err := library.OpenDB(ctx, filepath.Join(dir, "index.db"), migrations[:1])
		require.NoError(t, err)
		defer db.Close()
		for _, id := range []string{"b", "z"} {
			f := filepath.Join(dir, "x", id)
			require.NoError(t, os.WriteFile(f, []byte("old"), 0o600))
			files = append(files, f)
			_, err := db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, ?, ?, 3, 1, 50, '{}')`,
				lib, id, f)
			require.NoError(t, err)
		}
	}
	e := setup(t, dir, map[string]any{configKey: map[string]any{"mode": "favorites", "playlists": []any{"P"}, "extra": true}}, old)
	lib, err := e.m.Library(ctx, e.lib)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"extra": true}, lib.Config[configKey], "unknown keys survive")
	assert.Len(t, e.c.ruleList, 2)

	var playedAt int64
	require.NoError(t, e.c.db.QueryRow("SELECT played FROM entries WHERE id = 'z'").Scan(&playedAt))
	assert.Equal(t, int64(50), playedAt, "an old copy counts as played when last used")

	e.sync(t)
	assert.ElementsMatch(t, []string{"b", "d", "e", "z"}, cached(t, e.c))
	for _, f := range files {
		assert.FileExists(t, f)
	}
}

func TestSweepDropsLeftovers(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	require.NoError(t, e.c.fetch(ctx, job{track: source.Track{Library: e.lib, ID: "a"}}))
	st, ok := e.c.Cached(ctx, source.Ref{Library: e.lib, ID: "a"})
	require.True(t, ok)
	f := st.URL
	part := filepath.Join(filepath.Dir(f), "x.part")
	require.NoError(t, os.WriteFile(part, []byte("half"), 0o600))
	probe := filepath.Join(e.c.cfg.Dir, "probe.part")
	require.NoError(t, os.WriteFile(probe, []byte("half"), 0o600))
	e.c.sweep(ctx)
	assert.NoFileExists(t, part)
	assert.NoFileExists(t, probe)
	assert.FileExists(t, f)
	require.NoError(t, os.Remove(f))
	_, ok = e.c.Cached(ctx, source.Ref{Library: e.lib, ID: "a"})
	assert.False(t, ok, "a copy deleted behind our back is forgotten")
}

// Server tracks without ReplayGain values that aren't cached: the first
// play has no gain, so a loud and a quiet track play as they are; a probe
// of the stream's start gives each its gain for the rest of the track and
// later plays.
func TestProbeEvensOutUncachedServerTracks(t *testing.T) {
	meter := loudness.Find(false)
	if !meter.Available() {
		t.Skip("ffmpeg not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	e := setup(t, "", nil, nil)
	e.c.cfg.Meter = meter
	dir := t.TempDir()
	audio := map[string]string{}
	for id, vol := range map[string]string{"loud": "18dB", "quiet": "6dB"} {
		audio[id] = filepath.Join(dir, id+".flac")
		gen := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "sine=f=440:r=8000:d=20",
			"-af", "volume="+vol, audio[id])
		require.NoError(t, gen.Run())
	}
	e.cat.mu.Lock()
	e.cat.audio = audio
	e.cat.mu.Unlock()

	gains := map[string]float64{}
	for id := range audio {
		ref := source.Ref{Library: e.lib, ID: id}
		st, err := e.m.Stream(ctx, ref)
		require.NoError(t, err)
		assert.Nil(t, st.GainDB, "nothing is known before the probe")
		done := make(chan float64, 1)
		e.m.Probe(ctx, ref, func(g float64) { done <- g })
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("the probe did not finish")
		}
		st, err = e.m.Stream(ctx, ref)
		require.NoError(t, err)
		require.NotNil(t, st.GainDB, "a later play has the probed gain")
		gains[id] = *st.GainDB
	}
	assert.InDelta(t, 12, gains["quiet"]-gains["loud"], 1, "the quiet track is raised by what it lacks")
}

// Releasing coverage needs the library's rules: one that went away mid-sync
// keeps what its rules hold. No copy is deleted either way.
func TestDropStaleNeedsTheRules(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		change func(t *testing.T, e *env)
		held   []string
	}{
		{"library disabled", func(t *testing.T, e *env) { require.NoError(t, e.m.SetEnabled(ctx, e.lib, false)) }, []string{"a", "b"}},
		{"rule gone", func(t *testing.T, e *env) { e.setRules(t) }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.setRules(t, album("A1"))
			e.sync(t)
			tt.change(t, e)
			require.NoError(t, e.c.dropStale(ctx, e.lib))
			held, err := column(ctx, e.c.db, "SELECT id FROM covers")
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.held, held)
			assert.ElementsMatch(t, []string{"a", "b"}, cached(t, e.c))
		})
	}
}

// An unreadable cache.json leaves the rules unknown, not empty: a sync
// deletes no copy until the rules are written again.
func TestUnreadableRulesKeepCopies(t *testing.T) {
	tests := []struct {
		name   string
		reopen bool
	}{
		{"unreadable at the start", true},
		{"unreadable later", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) {
				return []source.Track{{Library: e.lib, ID: "c"}}, nil
			}
			e.setRules(t, album("A1"))
			require.NoError(t, e.c.writeKey("localPlaylists", []string{"L"}))
			e.sync(t)
			require.ElementsMatch(t, []string{"a", "b", "c"}, cached(t, e.c))

			require.NoError(t, os.WriteFile(limitPath(e.cfgDir), []byte(`{"rules": [`), 0o600))
			if tt.reopen {
				e.c.loadRules()
				// Moves the file aside: the rules stay unknown, not empty.
				require.NoError(t, e.c.writeKey("limitBytes", 1000))
			}
			e.sync(t)
			assert.ElementsMatch(t, []string{"a", "b", "c"}, cached(t, e.c))

			require.NoError(t, e.c.RemoveRule(context.Background(), e.lib, album("A1")))
			e.drain(t)
			assert.ElementsMatch(t, []string{"c"}, cached(t, e.c), "a removed rule's copies go")
		})
	}
}

// A server that stops sending mid-file frees the worker long before the
// whole download's timeout.
func TestStalledDownloadGivesUp(t *testing.T) {
	e := setup(t, "", nil, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	e.c.stall = 50 * time.Millisecond
	src := &server{lib: source.Library{ID: e.lib}, url: srv.URL, catalog: e.cat}
	start := time.Now()
	_, err := e.c.download(context.Background(), src, "a", filepath.Join(t.TempDir(), "a"), 0)
	require.ErrorIs(t, err, transfer.ErrStalled)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// An unreadable cache.json is moved aside, not overwritten.
func TestUnreadableSettingsAreKept(t *testing.T) {
	e := setup(t, "", nil, nil)
	path := limitPath(e.c.cfg.ConfigDir)
	require.NoError(t, os.WriteFile(path, []byte(`{"localPlaylists": ["L"`), 0o600))
	require.NoError(t, e.c.SetLimit(context.Background(), minLimit))
	bad, err := os.ReadFile(path + ".bad")
	require.NoError(t, err)
	assert.Equal(t, `{"localPlaylists": ["L"`, string(bad))
	assert.Equal(t, int64(minLimit), loadLimit(e.c.cfg.ConfigDir))
}

// Has answers "unknown" when it can't tell, so a lookup failure never reads as
// "no copy" and loses data.
func TestHasSaysWhenItDoesNotKnow(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	ref := source.Ref{Library: e.lib, ID: "a"}
	has, known := e.c.Has(ctx, ref)
	assert.False(t, has)
	assert.True(t, known, "no row is a known absence")

	require.NoError(t, e.c.fetch(ctx, job{track: source.Track{Library: e.lib, ID: "a"}}))
	has, known = e.c.Has(ctx, ref)
	assert.True(t, has)
	assert.True(t, known)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	has, known = e.c.Has(cancelled, ref)
	assert.False(t, has)
	assert.False(t, known, "a failed lookup is unknown")

	st, _ := e.c.Cached(ctx, ref)
	require.NoError(t, os.Remove(st.URL))
	has, known = e.c.Has(ctx, ref)
	assert.False(t, has)
	assert.True(t, known, "a row whose file is gone is a known absence")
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

// A rule over many age-restricted tracks asks the service at a steady pace.
func TestDownloadsFromAServiceWithAGateAreSpacedOut(t *testing.T) {
	e := setup(t, "", nil, nil)
	e.c.pause, e.c.poll = 60*time.Millisecond, 5*time.Millisecond
	e.setRules(t, album("A1"), album("A2"))
	e.cat.set(func(c *catalog) { c.refuse = source.ErrAgeRestricted })
	start := time.Now()
	e.c.Start()
	e.c.Sync(context.Background(), e.lib, all)
	require.Eventually(t, func() bool { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.lookups == 3 }, testenv.Wait, time.Millisecond)
	assert.GreaterOrEqual(t, time.Since(start), 2*e.c.pause)
	short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	assert.Error(t, e.m.Pacer(e.lib).Wait(short, 0), "other downloads from it wait too")
}

func TestRulesLeaveAgeBlockedTracksAlone(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, album("A1"))
	e.cat.set(func(c *catalog) { c.later = map[string]error{"a": source.ErrAgeRestricted} })
	e.c.Start()
	lookups := func() int { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.lookups }
	idle := func() {
		t.Helper()
		require.Eventually(t, func() bool {
			e.c.mu.Lock()
			defer e.c.mu.Unlock()
			return len(e.c.queued) == 0
		}, testenv.Wait, time.Millisecond)
	}
	e.c.Sync(ctx, e.lib, all)
	idle()
	asked := lookups()
	e.cat.set(func(c *catalog) { c.later = nil })
	e.c.Sync(ctx, e.lib, all)
	clear(e.c.givenUp)
	require.NoError(t, e.c.loadGivenUp(ctx)) // as a start does
	e.c.Sync(ctx, e.lib, all)
	idle()
	require.Equal(t, asked, lookups())

	ref := source.Ref{Library: e.lib, ID: "a"}
	require.NoError(t, e.c.Keep(ctx, []source.Ref{ref}, true))
	idle()
	assert.Equal(t, asked+1, lookups(), "by hand")
}

// The account may have confirmed its age since.
func TestRulesTryAnAgeBlockedTrackAgainAfterAMonth(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, album("A1"))
	e.cat.set(func(c *catalog) { c.later = map[string]error{"a": source.ErrAgeRestricted} })
	e.c.Start()
	lookups := func() int { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.lookups }
	idle := func() {
		t.Helper()
		require.Eventually(t, func() bool {
			e.c.mu.Lock()
			defer e.c.mu.Unlock()
			return len(e.c.queued) == 0
		}, testenv.Wait, time.Millisecond)
	}
	e.c.Sync(ctx, e.lib, all)
	idle()
	asked := lookups()
	e.cat.set(func(c *catalog) { c.later = nil })
	_, err := e.c.db.ExecContext(ctx, "UPDATE given_up SET since = since - ?", int64((source.AgeRetryAfter+time.Hour)/time.Second))
	require.NoError(t, err)
	clear(e.c.givenUp)
	require.NoError(t, e.c.loadGivenUp(ctx)) // as a start does
	e.c.Sync(ctx, e.lib, all)
	require.Eventually(t, func() bool { return lookups() == asked+1 }, testenv.Wait, time.Millisecond)
}

// The default rule downloads what played, but not a song whose audio comes from
// another library's copy.
func TestPlayedFromACopyIsNotDownloaded(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	disk, err := e.m.Add(ctx, "plain", "Disk", map[string]any{}, nil)
	require.NoError(t, err)
	song := source.Track{ID: "a", Title: "Tideline", Artist: "Velvet Harbour", Duration: 214}
	require.NoError(t, e.store.AddServerTrack(ctx, disk.ID, song))
	e.setRules(t, Rule{Kind: KindPlayed, Limit: &Limit{Songs: 10}})

	song.Library = e.lib
	e.c.Played(ctx, song)
	e.drain(t)
	e.play(t, "b")

	assert.Equal(t, []string{"b"}, cached(t, e.c))
}
