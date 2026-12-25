package ytmusic

import (
	"context"
	"errors"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

var _ source.ReleaseWatcher = (*Source)(nil)

// FollowedArtists are the account's subscriptions.
func (s *Source) FollowedArtists(ctx context.Context) ([]source.Artist, error) {
	artists, err := s.readArtists(ctx, browseSubscriptions, true)
	return artists, s.fail(err)
}

// ListedReleases are the albums and singles on an artist's page, the first
// ones of each. A kept page is used; a read one isn't kept, so going through
// many artists leaves the pages of the user's own visits alone.
func (s *Source) ListedReleases(ctx context.Context, artistID string) ([]source.Album, error) {
	page, err := s.peekArtist(ctx, artistID)
	if err != nil {
		return nil, err
	}
	albums := []source.Album{}
	seen := map[string]bool{}
	for _, sec := range page.Sections {
		for _, a := range sec.Albums {
			if !seen[a.ID] && isBy(a, artistID) {
				seen[a.ID] = true
				albums = append(albums, a)
			}
		}
	}
	return albums, nil
}

func (s *Source) releaseChecks(ctx context.Context) map[string]source.ReleaseCheck {
	if s.releases == nil {
		return nil
	}
	checks, err := s.releases.ReleaseChecks(ctx, s.lib.ID)
	if err != nil {
		log.Warnf("library %s: stored releases: %v", s.lib.Name, err)
	}
	return checks
}

func (s *Source) noteReleases(ctx context.Context, artistID string, albums []source.Album) {
	if s.releases == nil {
		return
	}
	if err := s.releases.SeenReleases(ctx, s.lib.ID, artistID, albums); err != nil {
		log.Warnf("library %s: keep releases: %v", s.lib.Name, err)
	}
}

// refreshReleases reads the pages of artists again, one at a time and one run
// at a time, and then has the shelf built anew.
func (s *Source) refreshReleases(artists []string) {
	if len(artists) == 0 || !s.refreshing.CompareAndSwap(false, true) {
		return
	}
	run := func() {
		defer s.refreshing.Store(false)
		ctx, cancel := context.WithTimeout(s.work.Context(), homeShelfBudget)
		defer cancel()
		for _, id := range artists {
			albums, err := s.ListedReleases(ctx, id)
			if errors.Is(err, source.ErrRateLimited) || source.ConnectionRefused(err) || ctx.Err() != nil {
				return
			}
			if err == nil {
				s.noteReleases(ctx, id, albums)
			}
		}
		s.home.expire(source.ShelfNewFromArtists, newFromTTL)
	}
	if !s.work.Go(run) {
		s.refreshing.Store(false)
	}
}
