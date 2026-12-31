package cache

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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
		// back has the list whole again before the day is over.
		back bool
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
		"favorites, emptied, whole again in between": {
			rule: Rule{Kind: KindFavorites},
			full: func(c *catalog) { c.favs = []string{"e"} },
			less: func(c *catalog) { c.favs = nil },
			have: []string{"e"}, left: []string{},
			back: true,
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
			if tt.back {
				s.Step("whole again, then short again, which is new")
				e.age(t, 25*time.Hour)
				e.cat.set(tt.full)
				e.sync(t)
				e.cat.set(tt.less)
				e.sync(t)
				assert.ElementsMatch(s, tt.have, cached(t, e.c))
				// The app asks again by itself.
				e.age(t, 25*time.Hour)
				e.recheckIn(s.T, 13*time.Hour)
				assert.ElementsMatch(s, tt.left, cached(t, e.c))
				return
			}

			s.Step("the same a day later, after a restart")
			e.age(t, 25*time.Hour)
			e.restart(t, nil)
			e.sync(t)
			assert.ElementsMatch(s, tt.left, cached(t, e.c))
		})
	}
}

// A service that reads its lists only in part says nothing about the rest.
func TestACutListKeepsWhatARuleHolds(t *testing.T) {
	for name, rule := range map[string]Rule{"everything": {Kind: KindEverything}, "favorites": {Kind: KindFavorites}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.cat.set(func(c *catalog) { c.favs = []string{"e", "f", "g"} })
			e.c.limit = 1 << 20
			e.setRules(t, rule)
			e.sync(t)
			held := cached(t, e.c)
			require.NotEmpty(t, held)

			e.cat.set(func(c *catalog) {
				c.cut, c.albums, c.favs = true, map[string][]string{"A9": {"z"}}, []string{"g"}
				if rule.Kind == KindFavorites {
					c.albums = nil
				}
			})
			e.sync(t)
			assert.Subset(t, cached(t, e.c), held)
		})
	}
}

// A held song beyond a cut list and not yet downloaded stays covered and is left
// alone: all that is known of it here is its id.
func TestAHeldSongBeyondACutListIsNotFetchedBare(t *testing.T) {
	for name, rule := range map[string]Rule{"everything": {Kind: KindEverything}, "favorites": {Kind: KindFavorites}} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			e := setup(t, "", nil, nil)
			e.cat.set(func(c *catalog) { c.favs = []string{"e", "f", "g"} })
			e.c.limit = 1 << 20
			rule.Library = e.lib
			e.setRules(t, rule)
			queued := func() (ids []string) {
				e.c.mu.Lock()
				defer e.c.mu.Unlock()
				for _, j := range e.c.queue {
					ids = append(ids, j.track.ID)
					delete(e.c.queued, j.track.Ref())
				}
				e.c.queue = nil
				return ids
			}
			e.c.Sync(ctx, e.lib, all)
			held := queued()
			require.NotEmpty(t, held)

			e.cat.set(func(c *catalog) {
				c.cut, c.albums, c.favs = true, map[string][]string{"A9": {"z"}}, []string{"z"}
				if rule.Kind == KindFavorites {
					c.albums = nil
				}
			})
			e.c.Sync(ctx, e.lib, all)
			assert.Equal(t, []string{"z"}, queued())
			covers, err := covered(ctx, e.c.db, e.lib, rule.key())
			require.NoError(t, err)
			for _, id := range held {
				assert.Contains(t, covers, id)
			}
		})
	}
}
