package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var _ source.ReleaseWatcher = (*Source)(nil)

// FollowedArtists are the account's subscriptions.
func (s *Source) FollowedArtists(ctx context.Context) ([]source.Artist, error) {
	artists, cut, err := s.readArtists(ctx, browseSubscriptions, true)
	// A follow missing from a cut list would read as taken back.
	if err == nil && cut {
		err = fmt.Errorf("more than %d followed artists, too many to read", maxListItems)
	}
	return artists, err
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

// noteReleases stores what an artist's page listed and says whether it did.
func (s *Source) noteReleases(ctx context.Context, artistID string, albums []source.Album) bool {
	if s.releases == nil {
		return false
	}
	if err := s.releases.SeenReleases(ctx, s.lib.ID, artistID, albums); err != nil {
		log.Warnf("library %s: keep releases: %v", s.lib.Name, err)
		return false
	}
	return true
}

func (s *Source) storedFollowed(ctx context.Context) []string {
	if s.releases == nil {
		return nil
	}
	ids, err := s.releases.Followed(ctx, s.lib.ID)
	if err != nil {
		log.Warnf("library %s: stored followed list: %v", s.lib.Name, err)
	}
	return ids
}

// readFollowed reads the followed list and stores it.
func (s *Source) readFollowed(ctx context.Context) ([]string, error) {
	artists, err := s.FollowedArtists(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	if s.releases != nil {
		if err := s.releases.SetFollowed(ctx, s.lib.ID, ids); err != nil {
			log.Warnf("library %s: keep followed list: %v", s.lib.Name, err)
		} else if kept := s.storedFollowed(ctx); kept != nil {
			ids = kept // with what was followed or unfollowed only in the app
		}
	}
	return ids, nil
}

// unreadRetry is how long an artist whose page failed behind the shelf is
// left alone.
const unreadRetry = 2 * time.Hour

// refreshReleases reads the pages of artists again, and the followed list when
// the shelf was built from the stored one, one request at a time and one run at
// a time. The shelf is built anew when that brought something.
func (s *Source) refreshReleases(artists, stored []string) {
	if len(artists) == 0 && stored == nil || !s.refreshing.CompareAndSwap(false, true) {
		return
	}
	run := func() {
		defer s.refreshing.Store(false)
		ctx, cancel := context.WithTimeout(s.work.Context(), homeShelfBudget)
		defer cancel()
		changed := false
		defer func() {
			if changed {
				s.home.expire(source.ShelfNewFromArtists, newFromTTL)
			}
		}()
		if stored != nil {
			ids, err := s.readFollowed(ctx)
			if err != nil {
				return
			}
			changed = !slices.Equal(ids, stored)
		}
		for _, id := range artists {
			if at, failed := s.unread[id]; failed && s.now().Sub(at) < unreadRetry {
				continue
			}
			albums, err := s.ListedReleases(ctx, id)
			if errors.Is(err, source.ErrRateLimited) || source.ConnectionRefused(err) || ctx.Err() != nil {
				return
			}
			if err != nil {
				if s.unread == nil {
					s.unread = map[string]time.Time{}
				}
				s.unread[id] = s.now()
				continue
			}
			delete(s.unread, id)
			changed = s.noteReleases(ctx, id, albums) || changed
		}
	}
	if !s.work.Go(run) {
		s.refreshing.Store(false)
	}
}
