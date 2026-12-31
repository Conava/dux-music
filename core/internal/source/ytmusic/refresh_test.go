package ytmusic

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestARefreshAsksAgainButNotAtEveryClick(t *testing.T) {
	routes := map[string]string{
		"browse FEmusic_home": "home.json", "browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": "moods.json",
		"browse FEmusic_mixed_for_you": "mixed-for-you.json", discoverMixBrowse: "discover-mix.json",
		"browse FEmusic_new_releases_albums": "new-releases.json",
	}
	shelf := func(id string) func(context.Context, *Source) error {
		return func(ctx context.Context, s *Source) error { _, err := s.HomeShelf(ctx, id); return err }
	}
	for name, c := range map[string]struct {
		read    func(context.Context, *Source) error
		request string
	}{
		"mixes":        {shelf(source.ShelfMixes), "browse FEmusic_mixed_for_you"},
		"discover mix": {shelf(source.ShelfDiscover), discoverMixBrowse},
		"new releases": {shelf(source.ShelfNewReleases), "browse FEmusic_new_releases_albums"},
		"trending":     {shelf(source.ShelfTrending), "browse FEmusic_explore"},
		"explore":      {func(ctx context.Context, s *Source) error { _, err := s.Explore(ctx); return err }, "browse FEmusic_explore"},
		"home feed":    {func(ctx context.Context, s *Source) error { _, err := s.Recommendations(ctx); return err }, "browse FEmusic_home"},
	} {
		t.Run(name, func(t *testing.T) {
			routes := maps.Clone(routes)
			s, f := newShelfSource(t, routes, nil)
			now := time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC)
			s.discovery.now = func() time.Time { return now }
			read := func(ctx context.Context) int {
				require.NoError(t, c.read(ctx, s))
				return f.count(c.request)
			}
			assert.Equal(t, 1, read(t.Context()))
			assert.Equal(t, 1, read(t.Context()), "kept")
			now = now.Add(time.Second)
			anew := source.WithRefresh(t.Context())
			assert.Equal(t, 2, read(anew), "a refresh goes past what is kept")
			now = now.Add(refreshGap - time.Second)
			assert.Equal(t, 2, read(anew), "clicked again at once")
			now = now.Add(time.Second)
			assert.Equal(t, 3, read(anew))

			now = now.Add(refreshGap)
			route := routes[c.request]
			delete(f.routes, c.request)
			assert.Error(t, c.read(anew, s), "offline")
			f.routes[c.request] = route
			assert.Equal(t, 4, read(t.Context()), "what was read before stays")
		})
	}
}

// waitSeen says when its Done channel is first asked for, which a caller does
// on starting to wait.
type waitSeen struct {
	context.Context
	once    *sync.Once
	waiting chan struct{}
}

func (c waitSeen) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// A refresh that arrives while a read runs gets an answer as new as itself, and
// two refreshes of pages built from one read share it.
func TestARefreshDuringARead(t *testing.T) {
	routes := map[string]string{
		"browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": "moods.json",
		"browse FEmusic_mixed_for_you": "mixed-for-you.json", discoverMixBrowse: "discover-mix.json",
	}
	shelf := func(ctx context.Context, s *Source) error {
		_, err := s.HomeShelf(ctx, source.ShelfMixes)
		return err
	}
	explore := func(ctx context.Context, s *Source) error { _, err := s.Explore(ctx); return err }
	mixes := func(ctx context.Context, s *Source) error { _, _, err := s.mixes(ctx); return err }
	for name, c := range map[string]struct {
		read    func(context.Context, *Source) error
		request string
		refresh bool // the read that runs is a refresh too
		want    int
	}{
		"a shelf being built":     {shelf, "browse FEmusic_mixed_for_you", false, 2},
		"explore being read":      {explore, "browse FEmusic_explore", false, 2},
		"explore being refreshed": {explore, "browse FEmusic_explore", true, 1},
		"mixes being refreshed":   {mixes, "browse FEmusic_mixed_for_you", true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			held, release := make(chan struct{}), make(chan struct{})
			var first sync.Once
			s, f := newShelfSource(t, routes, func(key string) {
				if key == c.request {
					first.Do(func() { close(held); <-release })
				}
			})
			running := t.Context()
			if c.refresh {
				running = source.WithRefresh(running)
			}
			done := make(chan error, 2)
			go func() { done <- c.read(running, s) }()
			<-held
			later := waitSeen{source.WithRefresh(t.Context()), new(sync.Once), make(chan struct{})}
			go func() { done <- c.read(later, s) }()
			<-later.waiting
			close(release)
			require.NoError(t, <-done)
			require.NoError(t, <-done)
			assert.Equal(t, c.want, f.count(c.request))
		})
	}
}
