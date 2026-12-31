package cache

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// restartAsStarted reopens the cache over the same files, with the limit the
// start reads.
func (e *env) restartAsStarted(t *testing.T, change ...func(cfg *Config)) {
	t.Helper()
	cfg := e.c.cfg
	for _, f := range change {
		f(&cfg)
	}
	require.NoError(t, e.c.Close())
	c, err := Open(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	e.m.SetOffline(c)
	c.pause = 0
	e.c = c
}

// restart is restartAsStarted with the lists the daemon hands the cache and the
// test's small limit.
func (e *env) restart(t *testing.T, lists func(cfg *Config)) {
	t.Helper()
	if lists == nil {
		lists = func(*Config) {}
	}
	e.restartAsStarted(t, lists)
	e.c.limit = 1000
}

// keepMix has a local playlist kept on this device that holds d.
func (e *env) keepMix(t *testing.T) func(cfg *Config) {
	t.Helper()
	lists := func(cfg *Config) {
		cfg.LocalPlaylist = func(_ context.Context, id string) ([]source.Track, error) {
			if id != "mix" {
				return nil, nil
			}
			return []source.Track{e.song("d")}, nil
		}
	}
	lists(&e.c.cfg)
	require.NoError(t, e.c.writeKey("localPlaylists", []string{"mix"}))
	return lists
}

func (e *env) song(id string) source.Track {
	return source.Track{Library: e.lib, ID: id}
}

// A cache.json that can't be read, or not as this version writes it, leaves
// the rules unknown, not empty: a sync deletes no copy.
func TestAnUnreadableCacheJSONDeletesNoCopies(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name string
		file string
		// running changes the file under a cache that is up.
		running bool
		// removable says that removing the rule later still deletes its copies.
		removable bool
	}{
		{name: "cut off, at the start", file: `{"rules": [`, removable: true},
		{name: "cut off, while running", file: `{"rules": [`, running: true, removable: true},
		{name: "rules that are no list", file: `{"rules": {"album": "A1"}}`},
		{name: "playlists that are no list", file: `{"rules": [], "localPlaylists": "mix"}`},
		{name: "a rule of a newer version", file: `{"rules": [{"kind": "genre", "id": "A1", "library": "LIB"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			lists := e.keepMix(s.T)
			e.setRules(s.T, album("A1"))
			e.sync(s.T)
			require.ElementsMatch(s, []string{"a", "b", "d"}, cached(s.T, e.c))
			_, err := e.c.db.Exec("INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'a', 'genre:A1', 1)", e.lib)
			require.NoError(s, err)

			s.Step("the next sync")
			file := strings.ReplaceAll(tt.file, "LIB", e.lib)
			require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte(file), 0o600))
			if !tt.running {
				e.restart(s.T, lists)
				if tt.removable {
					// Moves the file aside: the rules stay unknown, not empty.
					require.NoError(s, e.c.writeKey("limitBytes", minLimit))
				}
			}
			e.sync(s.T)
			assert.ElementsMatch(s, []string{"a", "b", "d"}, cached(s.T, e.c))
			if strings.Contains(file, "genre") {
				assert.Equal(s, []string{"a"}, e.covers(s.T, "genre:A1"), "a newer version's rule keeps its coverage")
			}
			if !tt.removable {
				return
			}

			s.Step("an edit moves the file aside instead of writing over it")
			require.NoError(s, e.c.SetLimit(ctx, minLimit))
			bad, err := os.ReadFile(limitPath(e.cfgDir) + ".bad")
			require.NoError(s, err)
			assert.Equal(s, file, string(bad))
			assert.Equal(s, int64(minLimit), loadLimit(e.cfgDir))

			s.Step("a removed rule's copies still go")
			require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
			assert.NotContains(s, cached(s.T, e.c), "b")
		})
	}
}

// An edit after cache.json got corrupted writes a file without the rules and
// the limit it held. Neither was taken back by anyone.
func TestRulesLostWithACorruptCacheJSONDeleteNoCopies(t *testing.T) {
	ctx := context.Background()
	tests := map[string]func(e *env) error{
		"then a rule is added":    func(e *env) error { return e.c.AddRule(ctx, e.lib, album("A2")) },
		"then a playlist is kept": func(e *env) error { return e.c.AddRule(ctx, "", playlist("other")) },
		"then a rule is removed":  func(e *env) error { return e.c.RemoveRule(ctx, e.lib, album("A2")) },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			lists := e.keepMix(s.T)
			e.setRules(s.T, album("A1"))
			e.sync(s.T)
			require.ElementsMatch(s, []string{"a", "b", "d"}, cached(s.T, e.c))

			s.Step("a start that can't read the file, and an edit")
			require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte(`{"rules": [`), 0o600))
			e.restart(s.T, lists)
			require.NoError(s, edit(e))
			e.sync(s.T)
			assert.Subset(s, cached(s.T, e.c), []string{"a", "b", "d"})

			s.Step("the next start reads a file without the old rules")
			e.restart(s.T, lists)
			e.sync(s.T)
			assert.Subset(s, cached(s.T, e.c), []string{"a", "b", "d"})

			s.Step("a limit that is set applies to them")
			require.NoError(s, e.c.SetLimit(ctx, minLimit))
			e.c.limit = 80
			require.NoError(s, e.c.evict(ctx, source.Ref{}, false))
			assert.LessOrEqual(s, len(cached(s.T, e.c)), 2)
			var pinned int
			require.NoError(s, e.c.db.QueryRow(`SELECT count(*) FROM covers WHERE rule IN ('album:A1', 'localPlaylist:mix')`).Scan(&pinned))
			assert.Zero(s, pinned, "nothing holds them any more")
		})
	}
}

// The limit is in cache.json too, and the lost one may have been larger than
// the default: the one that stands in holds every copy.
func TestTheLimitLostWithCacheJSONHoldsEveryCopy(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte("{"), 0o600))
	// Sparse, so the next start finds the file the row names.
	big := filepath.Join(e.c.cfg.Dir, "x", "big")
	require.NoError(s, os.MkdirAll(filepath.Dir(big), 0o700))
	require.NoError(s, os.WriteFile(big, nil, 0o600))
	_, err := e.c.db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, 'big', ?, ?, 1, 1, '{}')`,
		e.lib, big, int64(30e9+1))
	require.NoError(s, err)
	limit := func() int64 {
		st, err := e.c.Status(ctx)
		require.NoError(s, err)
		return st.Limit
	}

	s.Step("a start that can't read the file evicts nothing")
	e.restartAsStarted(s.T)
	assert.EqualValues(s, 31e9, limit(), "the status shows the one that applies")
	require.NoError(s, e.c.evict(ctx, source.Ref{}, false))
	assert.Equal(s, []string{"big"}, cached(s.T, e.c))

	s.Step("it is saved with the next edit")
	require.NoError(s, e.c.AddRule(ctx, e.lib, album("A2")))
	e.settle(s.T)
	e.restartAsStarted(s.T)
	assert.EqualValues(s, 31e9, limit())

	s.Step("a limit set now is held against it")
	require.NoError(s, e.c.SetLimit(ctx, DefaultLimit))
	assert.NotContains(s, cached(s.T, e.c), "big")
}

// What an interrupted run left goes at the start; a copy stays unless its file
// is known to be gone, and a lookup that fails never reads as "no copy".
func TestCopiesAndLeftoversOnDisk(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	ref := e.ref("a")
	has := func(ctx context.Context) [2]bool {
		has, known := e.c.Has(ctx, ref)
		return [2]bool{has, known}
	}
	const no, yes, unknown = 0, 1, 2
	answers := [][2]bool{no: {false, true}, yes: {true, true}, unknown: {false, false}}

	s.Step("no row is a known absence, a failed lookup is unknown")
	assert.Equal(s, answers[no], has(ctx))
	require.NoError(s, e.c.fetch(ctx, job{track: e.song("a")}))
	assert.Equal(s, answers[yes], has(ctx))
	snap, ok := e.c.Snapshot(ctx, ref)
	require.True(s, ok)
	assert.Equal(s, e.song("a"), snap, "a copy remembers its track, for when the server is away")
	_, ok = e.c.Snapshot(ctx, e.ref("none"))
	assert.False(s, ok)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	assert.Equal(s, answers[unknown], has(cancelled))

	s.Step("a start sweeps partial files and keeps a copy it can't look at")
	st, ok := e.c.Cached(ctx, ref)
	require.True(s, ok)
	leftovers := []string{
		filepath.Join(filepath.Dir(st.URL), "x.part"),
		filepath.Join(e.c.cfg.Dir, "probe.part"),
		filepath.Join(e.c.cfg.Dir, prefetchDir, "abc-1.part.mp3"),
	}
	for _, f := range leftovers {
		require.NoError(s, os.MkdirAll(filepath.Dir(f), 0o700))
		require.NoError(s, os.WriteFile(f, []byte("half"), 0o600))
	}
	loop := filepath.Join(e.c.cfg.Dir, "sub", "loop")
	require.NoError(s, os.MkdirAll(filepath.Dir(loop), 0o700))
	require.NoError(s, os.Symlink("loop", loop))
	_, err := e.c.db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, 'b', ?, 40, 1, 1, '{}')`, e.lib, loop)
	require.NoError(s, err)
	e.restart(s.T, nil)
	_, _ = e.c.Cached(ctx, e.ref("b"))
	for _, f := range leftovers {
		assert.NoFileExists(s, f)
	}
	assert.FileExists(s, st.URL)
	assert.ElementsMatch(s, []string{"a", "b"}, cached(s.T, e.c))
	_, err = os.Lstat(loop)
	assert.NoError(s, err)

	s.Step("a copy deleted behind our back is a known absence and is forgotten")
	require.NoError(s, os.Remove(st.URL))
	assert.Equal(s, answers[no], has(ctx))
	_, ok = e.c.Cached(ctx, ref)
	assert.False(s, ok)
	assert.Equal(s, []string{"b"}, cached(s.T, e.c))
}
