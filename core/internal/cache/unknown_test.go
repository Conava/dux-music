package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

var errNotUp = errors.New("not available yet")

// restart reopens the cache over the same files, as the next start would, and
// with the lists the daemon hands it.
func (e *env) restart(t *testing.T, lists func(cfg *Config)) {
	t.Helper()
	cfg := e.c.cfg
	require.NoError(t, e.c.Close())
	lists(&cfg)
	c, err := Open(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	e.m.SetOffline(c)
	c.limit, c.pause = 1000, 0
	e.c = c
}

// The local playlists and the play history start after the cache does, or may
// not open at all.
func TestListsThatAreNotUpDeleteNoCopies(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	playlist := func(context.Context, string) ([]source.Track, error) {
		return []source.Track{{Library: e.lib, ID: "a"}}, nil
	}
	plays := func(context.Context) ([]source.Track, error) {
		return []source.Track{{Library: e.lib, ID: "b"}}, nil
	}
	e.c.cfg.LocalPlaylist, e.c.cfg.MostPlayed = playlist, plays
	require.NoError(s, e.c.keepLocal(context.Background(), Rule{Kind: KindPlaylist, ID: "mix"}, true))
	e.setRules(t, Rule{Kind: KindMostPlayed, Limit: &Limit{Songs: 5}})

	s.Step("both rules hold a copy")
	e.sync(t)
	require.ElementsMatch(s, []string{"a", "b"}, cached(t, e.c))

	s.Step("a start that syncs before them keeps both")
	e.restart(t, func(cfg *Config) {
		cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) { return nil, errNotUp }
		cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return nil, errNotUp }
	})
	e.sync(t)
	assert.ElementsMatch(s, []string{"a", "b"}, cached(t, e.c))

	s.Step("once they are up their answers count again")
	e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) { return nil, nil }
	e.c.cfg.MostPlayed = plays
	e.sync(t)
	assert.Equal(s, []string{"b"}, cached(t, e.c))
}

// The list for all libraries can be older than a library's return, and the read
// that would take it in can fail.
func TestPlayCountsThatLackALibraryDeleteNoneOfItsCopies(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	other, _ := e.addPlain(t)
	plays := []source.Track{{Library: e.lib, ID: "a"}, {Library: other, ID: "x"}}
	e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return plays, nil }
	require.NoError(t, e.c.editRules(func([]Rule) ([]Rule, error) {
		return []Rule{{Kind: KindMostPlayed, Limit: &Limit{Songs: 5}}}, nil
	}))
	e.c.Sync(ctx, other, all)
	e.drain(t)
	require.ElementsMatch(t, []string{"a", "x"}, cached(t, e.c))

	clear(e.c.top)
	e.c.readTop(ctx, []string{e.lib}, true)
	e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return nil, errNotUp }
	e.c.refresh(ctx, other, true)

	assert.ElementsMatch(t, []string{"a", "x"}, cached(t, e.c))
}

func TestACacheJSONOfAnotherShapeDeletesNoCopies(t *testing.T) {
	tests := map[string]string{
		"rules that are no list":     `{"rules": {"album": "A1"}}`,
		"playlists that are no list": `{"rules": [], "localPlaylists": "mix"}`,
		"a rule of a newer version":  `{"rules": [{"kind": "genre", "id": "A1", "library": "LIB"}]}`,
	}
	covers := map[string]string{
		"rules that are no list":     "album:A1",
		"playlists that are no list": localPrefix + "mix",
		"a rule of a newer version":  "genre:A1",
	}
	for name, file := range tests {
		t.Run(name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.insert(t, "a", 40, 0)
			_, err := e.c.db.Exec("INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'a', ?, 1)", e.lib, covers[name])
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(limitPath(e.cfgDir), []byte(strings.ReplaceAll(file, "LIB", e.lib)), 0o600))
			e.restart(t, func(*Config) {})
			// insert's file doesn't exist, which the restart takes as gone.
			e.insert(t, "a", 40, 0)

			e.c.Sync(context.Background(), e.lib, all)

			assert.Equal(t, []string{"a"}, cached(t, e.c))
		})
	}
}

// The limit is in cache.json too: unread, no copy is evicted for the default.
func TestAnUnreadableCacheJSONEvictsNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	require.NoError(s, os.WriteFile(limitPath(e.cfgDir), []byte("{"), 0o600))
	e.insert(t, "a", 2*DefaultLimit, 0)
	e.restartAsStarted(t)
	// insert's file doesn't exist, which the restart takes as gone.
	e.insert(t, "a", 2*DefaultLimit, 0)

	s.Step("the default limit is not held against the copies")
	require.NoError(s, e.c.evict(context.Background(), source.Ref{}, false))
	assert.Equal(s, []string{"a"}, cached(t, e.c))

	s.Step("a limit set now is")
	require.NoError(s, e.c.SetLimit(context.Background(), DefaultLimit))
	assert.Empty(s, cached(t, e.c))
}

// A copy that can't be looked at just now is not a deleted one.
func TestTheStartKeepsACopyItCannotLookAt(t *testing.T) {
	e := setup(t, "", nil, nil)
	file := filepath.Join(e.c.cfg.Dir, "sub", "loop")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.Symlink("loop", file))
	_, err := e.c.db.Exec(`INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, 'a', ?, 40, 1, 1, '{}')`, e.lib, file)
	require.NoError(t, err)

	e.restart(t, func(*Config) {})
	_, _ = e.c.Cached(context.Background(), source.Ref{Library: e.lib, ID: "a"})

	assert.Equal(t, []string{"a"}, cached(t, e.c))
	_, err = os.Lstat(file)
	assert.NoError(t, err)
}

// A server's own play counts arrive some time after the first answer, which
// ranks this device's plays alone.
func TestPlayCountsStillOnTheirWayDeleteNoCopies(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	top, counted := []string{"a", "b"}, true
	e.c.cfg.CountsComplete = func(context.Context, string) bool { return counted }
	e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) {
		var out []source.Track
		for _, id := range top {
			out = append(out, source.Track{Library: e.lib, ID: id})
		}
		return out, nil
	}
	e.setRules(t, Rule{Kind: KindMostPlayed, Limit: &Limit{Songs: 2}})
	e.sync(t)
	require.ElementsMatch(s, []string{"a", "b"}, cached(t, e.c))

	s.Step("an answer without the server's counts adds and keeps")
	top, counted = []string{"c"}, false
	e.c.HistoryChanged(context.Background(), e.lib)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "b", "c"}, cached(t, e.c))

	s.Step("with the counts in, the rule holds its limit again")
	top, counted = []string{"c", "a"}, true
	e.c.HistoryChanged(context.Background(), e.lib)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "c"}, cached(t, e.c))
}
