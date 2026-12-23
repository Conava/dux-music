package cache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// slowFirst holds up its first caller until release; the others pass.
func slowFirst() (hook func(), held <-chan struct{}, release func()) {
	var called atomic.Bool
	entered, free := make(chan struct{}), make(chan struct{})
	return func() {
		if called.CompareAndSwap(false, true) {
			close(entered)
			<-free
		}
	}, entered, func() { close(free) }
}

// listed is a local playlist or a play count whose answer is taken when asked
// and sent after hook.
type listed struct {
	ids  atomic.Pointer[[]string]
	hook func()
}

func (l *listed) read(lib string) []source.Track {
	var out []source.Track
	for _, id := range *l.ids.Load() {
		out = append(out, source.Track{Library: lib, ID: id})
	}
	if l.hook != nil {
		l.hook()
	}
	return out
}

func TestAnOlderListingChangesNothing(t *testing.T) {
	tests := map[string]func(e *env, l *listed, hook func()) (change func()){
		"favorites": func(e *env, _ *listed, hook func()) func() {
			e.cat.set(func(c *catalog) { c.favs, c.answered = []string{"a"}, hook })
			e.setRules(t, Rule{Kind: KindFavorites})
			return func() { e.cat.set(func(c *catalog) { c.favs = []string{"a", "b"} }) }
		},
		"a favorites list that then fails": func(e *env, _ *listed, hook func()) func() {
			e.cat.set(func(c *catalog) { c.favs, c.fail, c.answered = []string{"a"}, true, hook })
			e.setRules(t, Rule{Kind: KindFavorites})
			return func() { e.cat.set(func(c *catalog) { c.favs, c.fail = []string{"a", "b"}, false }) }
		},
		"a local playlist": func(e *env, l *listed, hook func()) func() {
			l.hook = hook
			e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) { return l.read(e.lib), nil }
			require.NoError(t, e.c.writeKey("localPlaylists", []string{"mix"}))
			return func() { l.ids.Store(&[]string{"a", "b"}) }
		},
		"the play counts": func(e *env, l *listed, hook func()) func() {
			l.hook = hook
			e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return l.read(e.lib), nil }
			e.setRules(t, Rule{Kind: KindMostPlayed, Limit: &Limit{Songs: 5}})
			return func() { l.ids.Store(&[]string{"a", "b"}) }
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			l := &listed{}
			l.ids.Store(&[]string{"a"})
			hook, held, release := slowFirst()
			change := arrange(e, l, hook)
			done := make(chan struct{})

			s.Step("a slow listing")
			go func() { defer close(done); e.c.Sync(context.Background(), e.lib, all) }()
			<-held

			s.Step("a newer one overtakes it")
			change()
			e.sync(t)
			require.ElementsMatch(s, []string{"a", "b"}, cached(t, e.c))

			s.Step("the slow answer arrives")
			release()
			<-done
			e.drain(t)
			assert.ElementsMatch(s, []string{"a", "b"}, cached(t, e.c))
			for _, st := range e.c.lists {
				assert.Empty(s, st.code, "the newer list didn't fail")
			}
		})
	}
}

// age makes every doubted list one first seen that long ago.
func (e *env) age(t *testing.T, by time.Duration) {
	t.Helper()
	_, err := e.c.db.Exec("UPDATE doubts SET since = since - ?", int64(by/time.Second))
	require.NoError(t, err)
}

// A server can answer all is well while its music is unmounted.
func TestAServerThatListsFarLessKeepsTheCopiesForADay(t *testing.T) {
	many := []string{"m01", "m02", "m03", "m04", "m05", "m06", "m07", "m08", "m09", "m10", "m11", "m12"}
	tests := map[string]struct {
		rule Rule
		full func(c *catalog)
		less func(c *catalog)
		have []string
		left []string
	}{
		"everything, emptied": {
			rule: Rule{Kind: KindEverything},
			full: func(*catalog) {},
			less: func(c *catalog) { c.albums = map[string][]string{} },
			have: []string{"a", "b", "c"}, left: []string{},
		},
		"everything, mostly gone": {
			rule: Rule{Kind: KindEverything},
			full: func(c *catalog) { c.albums["A1"] = many },
			less: func(c *catalog) { delete(c.albums, "A1") },
			have: append([]string{"c"}, many...), left: []string{"c"},
		},
		"favorites, emptied": {
			rule: Rule{Kind: KindFavorites},
			full: func(c *catalog) { c.favs = []string{"e", "f", "g"} },
			less: func(c *catalog) { c.favs = nil },
			have: []string{"e", "f", "g"}, left: []string{},
		},
		"favorites, mostly replaced": {
			rule: Rule{Kind: KindFavorites},
			full: func(c *catalog) { c.favs = many },
			less: func(c *catalog) { c.favs = []string{"g", "h"} },
			have: append([]string{"g", "h"}, many...), left: []string{"g", "h"},
		},
		"favorites, a few gone": {
			rule: Rule{Kind: KindFavorites},
			full: func(c *catalog) { c.favs = []string{"e", "f", "g"} },
			less: func(c *catalog) { c.favs = []string{"g"} },
			have: []string{"g"}, left: []string{"g"},
		},
		"an album, emptied": {
			rule: album("A1"),
			full: func(*catalog) {},
			less: func(c *catalog) { c.albums["A1"] = nil },
			have: []string{"a", "b"}, left: []string{},
		},
		"a server playlist, emptied": {
			rule: playlist("P"),
			full: func(*catalog) {},
			less: func(c *catalog) { c.playlists["P"] = nil },
			have: []string{"b", "d"}, left: []string{},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			e := setup(t, "", nil, nil)
			e.cat.set(tt.full)
			e.c.limit = 1 << 20
			e.setRules(t, tt.rule)
			e.sync(t)

			s.Step("a short answer, twice over")
			e.cat.set(tt.less)
			e.sync(t)
			e.sync(t)
			assert.ElementsMatch(s, tt.have, cached(t, e.c))

			s.Step("the same a day later, after a restart")
			e.age(t, 25*time.Hour)
			e.restart(t, func(*Config) {})
			e.sync(t)
			assert.ElementsMatch(s, tt.left, cached(t, e.c))
		})
	}
}

func TestADoubtedListThatComesBackStartsOver(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	e.cat.set(func(c *catalog) { c.favs = []string{"e"} })
	e.setRules(t, Rule{Kind: KindFavorites})
	e.sync(t)

	s.Step("empty, then whole again")
	e.cat.set(func(c *catalog) { c.favs = nil })
	e.sync(t)
	e.age(t, 25*time.Hour)
	e.cat.set(func(c *catalog) { c.favs = []string{"e"} })
	e.sync(t)

	s.Step("empty again is new")
	e.cat.set(func(c *catalog) { c.favs = nil })
	e.sync(t)
	assert.Equal(s, []string{"e"}, cached(t, e.c))

	s.Step("a day on the app asks by itself")
	e.age(t, 25*time.Hour)
	e.c.recheck(context.Background(), time.Now().Add(13*time.Hour))
	assert.Empty(s, cached(t, e.c))
}

func TestTheAppsOwnHeartsAreNeverDoubted(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	off := false
	_, err := e.m.SetOptions(ctx, e.lib, library.Options{SyncFavorites: &off})
	require.NoError(t, err)
	hearts, err := e.m.FavoritesFor(e.lib)
	require.NoError(t, err)
	b := e.m.Store().BeginCatalog(e.lib, 1, 0)
	require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: "c", Title: "c"}, false))
	require.NoError(t, b.Commit())
	require.NoError(t, hearts.SetFavorite(ctx, source.ItemTrack, "c", true))
	e.setRules(t, Rule{Kind: KindFavorites})
	e.sync(t)
	require.Equal(t, []string{"c"}, cached(t, e.c))

	require.NoError(t, hearts.SetFavorite(ctx, source.ItemTrack, "c", false))
	e.sync(t)

	assert.Empty(t, cached(t, e.c))
}

func TestARemovedRuleLeavesNoCopies(t *testing.T) {
	everything := Rule{Kind: KindEverything}
	ctx := context.Background()

	t.Run("when the client is gone", func(t *testing.T) {
		e := setup(t, "", nil, nil)
		e.setRules(t, album("A1"))
		e.sync(t)
		gone, cancel := context.WithCancel(ctx)
		cancel()

		_ = e.c.RemoveRule(gone, e.lib, album("A1"))

		assert.Empty(t, cached(t, e.c))
	})

	t.Run("when another library releases stale coverage meanwhile", func(t *testing.T) {
		s := testenv.NewSteps(t)
		e := setup(t, "", nil, nil)
		other, _ := e.addPlain(t)
		require.NoError(s, e.c.editRules(func([]Rule) ([]Rule, error) { return []Rule{everything}, nil }))
		e.sync(t)
		e.c.Sync(ctx, other, all)
		e.drain(t)
		require.Len(s, cached(t, e.c), 6)
		var once atomic.Bool
		released := make(chan error, 2)
		e.c.cfg.Prefetched = func(ref source.Ref) {
			if once.CompareAndSwap(false, true) {
				for _, lib := range []string{e.lib, other} {
					released <- e.c.dropStale(ctx, lib)
				}
			}
		}
		e.c.mu.Lock()
		e.c.pre.held = map[source.Ref]bool{{Library: e.lib, ID: "a"}: true, {Library: other, ID: "a"}: true}
		e.c.mu.Unlock()

		require.NoError(s, e.c.RemoveRule(ctx, "", everything))

		require.True(s, once.Load())
		require.NoError(s, errors.Join(<-released, <-released))
		assert.Empty(s, cached(t, e.c))
	})
}
