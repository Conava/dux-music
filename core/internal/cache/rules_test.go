package cache

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// addServer adds another fake server library over the env's catalog.
func (e *env) addServer(t *testing.T, name string) string {
	t.Helper()
	lib, err := e.m.Add(context.Background(), "fake", name, map[string]any{}, nil)
	require.NoError(t, err)
	return lib.ID
}

// copies lists the cached tracks as library/id.
func copies(t *testing.T, c *Cache) []string {
	t.Helper()
	refs, err := column(context.Background(), c.db, "SELECT library_id || '/' || id FROM entries")
	require.NoError(t, err)
	if refs == nil {
		refs = []string{}
	}
	return refs
}

// settle waits for the syncs a rule change started and downloads what they
// queued.
func (e *env) settle(t *testing.T) {
	t.Helper()
	e.c.work.Wait()
	e.drain(t)
}

// A rule for all servers covers every enabled server library, also one added
// after it, and ranks played tracks across them. Removing a library drops the
// rules scoped to it, not those for all servers.
func TestAllServersRuleCoversEveryLibrary(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	b := e.addServer(t, "B")
	off := e.addServer(t, "Off")
	require.NoError(t, e.m.SetEnabled(ctx, off, false))
	e.c.LibrariesChanged(ctx)

	s.Step("favorites of every enabled library are kept")
	require.NoError(s, e.c.AddRule(ctx, "", Rule{Kind: KindFavorites}))
	e.settle(s.T)
	assert.ElementsMatch(s, []string{e.lib + "/e", b + "/e"}, copies(s.T, e.c))

	s.Step("a library added later is covered too and counted")
	later := e.addServer(s.T, "Later")
	e.c.LibrariesChanged(ctx)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{e.lib + "/e", b + "/e", later + "/e"}, copies(s.T, e.c))
	refs, err := e.c.List(ctx, b)
	require.NoError(s, err)
	require.Len(s, refs, 1)
	assert.Equal(s, []RuleRef{{Key: "all:favorites", Kind: KindFavorites, Global: true}}, refs[0].Rules)
	st, err := e.c.Status(ctx)
	require.NoError(s, err)
	require.Len(s, st.Rules, 1)
	assert.Equal(s, 3, st.Rules[0].Cached)

	s.Step("a play in one library pushes out a copy of another")
	require.NoError(s, e.c.RemoveRule(ctx, "", Rule{Kind: KindFavorites}))
	require.NoError(s, e.c.AddRule(ctx, "", played(Limit{Songs: 2})))
	e.settle(s.T)
	for _, ref := range []source.Ref{{Library: e.lib, ID: "x"}, {Library: e.lib, ID: "z"}, {Library: b, ID: "y"}} {
		e.c.Played(ctx, source.Track{Library: ref.Library, ID: ref.ID})
		e.drain(s.T)
		_, err := e.c.db.Exec("UPDATE entries SET played = played - 10 WHERE played > 0")
		require.NoError(s, err)
	}
	assert.ElementsMatch(s, []string{e.lib + "/z", b + "/y"}, copies(s.T, e.c))

	s.Step("a library missing from the server list keeps its copies")
	rules, _, ok := e.c.rules(ctx, e.lib)
	require.True(s, ok)
	e.c.recompute(ctx, e.lib, rules, nil)
	assert.ElementsMatch(s, []string{e.lib + "/z", b + "/y"}, copies(s.T, e.c))

	s.Step("a server takes part with the kinds it can list; hearts are the app's when it takes none")
	for kind, want := range map[string]bool{KindFavorites: true, KindPlaylist: false, KindAlbum: false, KindEverything: false} {
		assert.Equal(s, want, supports(struct{ source.Source }{}, kind), kind)
	}

	s.Step("a removed library takes its own rules with it, not those for all")
	e.setRules(s.T, album("A1"), Rule{Kind: KindAlbum, ID: "A2", Library: b}, Rule{Kind: KindEverything, Library: b})
	require.NoError(s, e.c.AddRule(ctx, "", Rule{Kind: KindFavorites}))
	e.settle(s.T)
	require.NoError(s, e.c.editAll(func(r []Rule, _ []any) ([]Rule, []any, error) {
		return r, []any{map[string]any{"kind": "later", "library": b}, map[string]any{"kind": "later"}}, nil
	}))
	require.NoError(s, e.m.Remove(ctx, b))
	e.c.LibrariesChanged(ctx)
	want := []Rule{{Kind: KindAlbum, ID: "A1", Library: e.lib}, {Kind: KindFavorites}}
	assert.ElementsMatch(s, want, e.c.ruleList)
	saved, _ := parseRules(readJSON(s.T, limitPath(e.cfgDir))["rules"], "")
	assert.ElementsMatch(s, want, saved)
	assert.Equal(s, []any{map[string]any{"kind": "later"}}, e.c.unknownRules)
}

// Moving a rule to all servers and back keeps the copies both scopes hold:
// none is deleted and fetched again.
func TestScopeChangeKeepsOverlappingCopies(t *testing.T) {
	ctx := context.Background()
	everywhere := ""
	tests := []struct {
		name    string
		rule    Rule
		play    string
		id      string
		offline bool
	}{
		{name: "favorites", rule: Rule{Kind: KindFavorites}, id: "e"},
		{name: "favorites with the server down", rule: Rule{Kind: KindFavorites}, id: "e", offline: true},
		{name: "played", rule: played(Limit{Songs: 5}), play: "x", id: "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.setRules(t, tt.rule)
			e.sync(t)
			if tt.play != "" {
				e.play(t, tt.play)
			}
			require.Equal(t, []string{tt.id}, cached(t, e.c))
			e.cat.fail = tt.offline

			require.NoError(t, e.c.UpdateRule(ctx, e.lib, tt.rule.Kind, "", nil, &everywhere))
			e.settle(t)
			assert.Equal(t, []Rule{{Kind: tt.rule.Kind, Limit: tt.rule.Limit}}, e.c.ruleList)
			assert.Equal(t, []string{tt.id}, cached(t, e.c))

			require.NoError(t, e.c.UpdateRule(ctx, "", tt.rule.Kind, "", nil, &e.lib))
			e.settle(t)
			assert.Equal(t, []string{tt.id}, cached(t, e.c))
			assert.Equal(t, 1, e.cat.hits[tt.id], "the copy was never fetched again")
			keys, err := column(ctx, e.c.db, "SELECT rule FROM covers WHERE id = ?", tt.id)
			require.NoError(t, err)
			assert.Equal(t, []string{tt.rule.Kind}, keys)
		})
	}
}

// Before the play counts are read, as at the start with the servers offline,
// a refresh neither empties mostPlayed nor misses a new top track.
func TestMostPlayedBeforeTheFirstSync(t *testing.T) {
	tests := []struct {
		name   string
		broken bool
		queued []string
	}{
		{name: "play counts read on demand", queued: []string{"r"}},
		{name: "play counts unreadable", broken: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) {
				if tt.broken {
					return nil, errors.New("history down")
				}
				return []source.Track{{Library: e.lib, ID: "p"}, {Library: e.lib, ID: "q"}, {Library: e.lib, ID: "r"}}, nil
			}
			require.NoError(t, e.c.editRules(func([]Rule) ([]Rule, error) {
				return []Rule{{Kind: KindMostPlayed, Limit: &Limit{Songs: 5}}}, nil
			}))
			for _, id := range []string{"p", "q"} {
				e.insert(t, id, 40, 0)
				_, err := e.c.db.Exec("INSERT INTO covers (library_id, id, rule, static) VALUES (?, ?, 'all:mostPlayed', 0)", e.lib, id)
				require.NoError(t, err)
			}
			require.NoError(t, keep(e, true, "k"))
			assert.ElementsMatch(t, []string{"p", "q"}, cached(t, e.c))
			var queued []string
			e.c.mu.Lock()
			for _, j := range e.c.queue {
				if j.track.ID != "k" {
					queued = append(queued, j.track.ID)
				}
			}
			e.c.mu.Unlock()
			assert.Equal(t, tt.queued, queued)
		})
	}
}
