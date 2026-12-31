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

var errNotUp = errors.New("not available yet")

// The local playlists and the play history start after the cache does, or may
// not open at all, and a server's own play counts arrive some time after its
// first answer. None of it lets a copy go.
func TestListsThatAreNotUpDeleteNoCopies(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	other, _ := e.addPlain(t)
	top, counted := []string{"a", "b"}, true
	plays := func(context.Context) ([]source.Track, error) {
		out := []source.Track{{Library: other, ID: "x"}}
		for _, id := range top {
			out = append(out, e.song(id))
		}
		return out, nil
	}
	mix := func(context.Context, string) ([]source.Track, error) { return []source.Track{e.song("m")}, nil }
	lists := func(local, most func(*Config)) func(*Config) {
		return func(cfg *Config) { local(cfg); most(cfg) }
	}
	up := lists(func(cfg *Config) { cfg.LocalPlaylist = mix }, func(cfg *Config) {
		cfg.MostPlayed = plays
		cfg.CountsComplete = func(context.Context, string) bool { return counted }
	})
	up(&e.c.cfg)
	require.NoError(s, e.c.keepLocal(ctx, playlist("mix"), true))
	require.NoError(s, e.c.editRules(func([]Rule) ([]Rule, error) {
		return []Rule{{Kind: KindMostPlayed, Limit: &Limit{Songs: 5}}}, nil
	}))

	s.Step("both rules hold their copies")
	e.sync(t)
	e.c.Sync(ctx, other, all)
	e.drain(t)
	require.ElementsMatch(s, []string{"a", "b", "m", "x"}, cached(t, e.c))

	s.Step("a start that syncs before the lists are up")
	e.restart(t, lists(func(cfg *Config) {
		cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) { return nil, errNotUp }
	}, func(cfg *Config) {
		cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return nil, errNotUp }
	}))
	e.sync(t)
	assert.ElementsMatch(s, []string{"a", "b", "m", "x"}, cached(t, e.c))

	s.Step("a list for all libraries read before one was back, and the next read fails")
	e.restart(t, up)
	clear(e.c.top)
	e.c.readTop(ctx, []string{e.lib}, true)
	e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) { return nil, errNotUp }
	e.c.refresh(ctx, other, true)
	assert.ElementsMatch(s, []string{"a", "b", "m", "x"}, cached(t, e.c))

	s.Step("an answer without the server's counts adds and keeps")
	up(&e.c.cfg)
	top, counted = []string{"c"}, false
	e.c.HistoryChanged(ctx, e.lib)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "b", "c", "m", "x"}, cached(t, e.c))

	s.Step("with the counts in, the rules drop what their lists no longer have")
	top, counted = []string{"c", "a"}, true
	e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) { return nil, nil }
	e.sync(t)
	e.c.HistoryChanged(ctx, e.lib)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "c", "x"}, cached(t, e.c))

	s.Step("a list for all libraries that lacks one is read again unasked")
	clear(e.c.top)
	e.c.readTop(ctx, []string{e.lib}, true)
	e.c.readTop(ctx, []string{other}, false)
	top = []string{"c", "a", "n"}
	e.c.refresh(ctx, other, false)
	e.drain(s.T)
	assert.ElementsMatch(s, []string{"a", "c", "n", "x"}, cached(t, e.c))
}
