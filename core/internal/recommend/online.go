package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/source"
)

// Online asks services about what the shelves start from. Each is optional,
// and what they answer is kept for listsKept.
type Online struct {
	// Similar are the tracks a library's service finds like one of its own;
	// ok is false for a library whose service has no such answer.
	Similar func(ctx context.Context, seed source.Track) (tracks []source.Track, ok bool, err error)
	// Artists are the artists like another; mbid is "" when it isn't known.
	Artists func(ctx context.Context, name, mbid string) ([]Similar, error)
	// Find is the artist of that name in an online catalog, nil when none has one.
	Find func(ctx context.Context, name string) (*source.Artist, error)
	// Album describes a release no library holds; ok is false when it can't be asked for.
	Album func(ctx context.Context, library, id string) (album source.Album, ok bool, err error)
}

const (
	listsKept    = 30 * 24 * time.Hour
	askTimeout   = 20 * time.Second
	fetchTimeout = 5 * time.Minute
	// What is asked for at most on a day, per kind.
	askTracks  = 10
	askArtists = 5
	askFind    = 10
	askAlbums  = 10
	// maxListed bounds a stored list.
	maxListed = 50
)

// The sources of stored lists.
const (
	listTracks  = "tracks"
	listArtists = "artists"
	listFound   = "artist"
	listAlbum   = "album"
)

func readLists(rows []history.SimilarList) lists {
	l := lists{tracks: map[source.Ref][]source.Track{}, artists: map[string][]Similar{}, found: map[string]*source.Artist{}, albums: map[source.Ref]source.Album{}}
	for _, r := range rows {
		ref := source.Ref{Library: r.Library, ID: r.Seed}
		switch r.Source {
		case listTracks:
			var ts []source.Track
			if json.Unmarshal(r.Items, &ts) == nil {
				l.tracks[ref] = ts
			}
		case listArtists:
			var as []Similar
			if json.Unmarshal(r.Items, &as) == nil {
				l.artists[r.Seed] = as
			}
		case listFound:
			var a *source.Artist
			if json.Unmarshal(r.Items, &a) == nil {
				l.found[r.Seed] = a
			}
		case listAlbum:
			var a source.Album
			if json.Unmarshal(r.Items, &a) == nil && a.ID != "" {
				l.albums[ref] = a
			}
		}
	}
	return l
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// fetch asks the services once a day, after someone looked at Home, for what
// the next days' shelves start from. What stands on a shelf today stays, and
// what the answers bring fills the places left.
func (s *Service) fetch(ctx context.Context) {
	now := s.cfg.Now()
	s.mu.Lock()
	due := s.asked && s.fetchedOn != today(now)
	if due {
		s.fetchedOn = today(now)
	}
	s.mu.Unlock()
	h, err := s.store()
	if !due || err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(source.WithPriority(ctx, source.PriorityPrefetch), fetchTimeout)
	defer cancel()
	added, err := s.ask(ctx, h, now)
	if err != nil && ctx.Err() == nil {
		log.Infof("recommendations: %v", err)
	}
	if added > 0 {
		s.Changed(true)
	}
}

func (s *Service) ask(ctx context.Context, h *history.Store, now time.Time) (added int, err error) {
	stored, err := h.SimilarLists(ctx, now.Add(-listsKept))
	if err != nil {
		return 0, err
	}
	l := readLists(stored)
	releases, err := h.NewReleases(ctx, now.Add(-releaseDays))
	if err != nil {
		return 0, err
	}
	m := s.model.Load()
	s.building.Lock()
	k, err := newMaker(ctx, m, s.cfg.Rand, s.cfg.Catalog, l, releases)
	var seeds []source.Track
	if err == nil {
		seeds = k.seeds(ctx, nil)
	}
	s.building.Unlock()
	if err != nil {
		return 0, err
	}
	barred := s.barred(today(now), now.Location())
	seeds = slices.DeleteFunc(seeds, func(t source.Track) bool { return slices.ContainsFunc(m.trackKeys(t), barred) })
	var errs []error
	keep := func(list, library, seed string, v any) {
		data, err := json.Marshal(v)
		if err == nil {
			err = h.KeepSimilarList(ctx, history.SimilarList{Source: list, Library: library, Seed: seed, At: now.Unix(), Items: data})
		}
		if err == nil {
			added++
		}
		errs = append(errs, err)
	}
	// each runs one question at a time; a service that fails isn't asked again today.
	each := func(n int, next func(ctx context.Context) (asked bool, err error)) {
		for range n {
			if ctx.Err() != nil {
				return
			}
			actx, cancel := context.WithTimeout(ctx, askTimeout)
			asked, err := next(actx)
			cancel()
			errs = append(errs, err)
			if err != nil || !asked {
				return
			}
		}
	}

	if ask := s.cfg.Online.Album; ask != nil {
		i := 0
		each(askAlbums, func(ctx context.Context) (bool, error) {
			for ; i < len(releases); i++ {
				r := releases[i]
				ref := source.Ref{Library: r.Library, ID: r.AlbumID}
				if _, ok := k.albums[ref]; ok || !k.on[r.Library] || l.albums[ref].ID != "" {
					continue
				}
				a, ok, err := ask(ctx, r.Library, r.AlbumID)
				if err != nil {
					return false, err
				}
				if ok {
					i++
					a.Library, a.ID, a.Tracks = r.Library, r.AlbumID, nil
					keep(listAlbum, r.Library, r.AlbumID, a)
					return true, nil
				}
			}
			return false, nil
		})
	}
	if ask := s.cfg.Online.Similar; ask != nil {
		i := 0
		each(askTracks, func(ctx context.Context) (bool, error) {
			for ; i < len(seeds); i++ {
				seed := seeds[i]
				if _, ok := l.tracks[seed.Ref()]; ok {
					continue
				}
				ts, ok, err := ask(ctx, seed)
				if err != nil {
					return false, err
				}
				if ok {
					i++
					keep(listTracks, seed.Library, seed.ID, ts[:min(len(ts), maxListed)])
					return true, nil
				}
			}
			return false, nil
		})
	}
	if ask := s.cfg.Online.Artists; ask != nil {
		i := 0
		each(askArtists, func(ctx context.Context) (bool, error) {
			for ; i < len(seeds); i++ {
				keys := m.trackKeys(seeds[i])
				if len(keys) == 0 || m.artists[keys[0]] == nil || m.artists[keys[0]].name == "" {
					continue
				}
				if _, ok := l.artists[keys[0]]; ok {
					continue
				}
				as, err := ask(ctx, m.artists[keys[0]].name, "")
				if err != nil {
					return false, err
				}
				i++
				l.artists[keys[0]] = as[:min(len(as), maxListed)]
				// Nothing may also mean that asking is switched off, which is
				// not an answer to keep.
				if len(as) > 0 {
					keep(listArtists, "", keys[0], l.artists[keys[0]])
				}
				return true, nil
			}
			return false, nil
		})
	}
	if ask := s.cfg.Online.Find; ask != nil {
		names := map[string]string{}
		for _, as := range l.artists {
			for _, a := range as {
				names[ArtistKey("", "", a.Name)] = a.Name
			}
		}
		near := k.near()
		wanted := slices.Collect(maps.Keys(near))
		slices.SortFunc(wanted, func(a, b string) int {
			if near[a].fit != near[b].fit {
				if near[a].fit > near[b].fit {
					return -1
				}
				return 1
			}
			if a < b {
				return -1
			}
			return 1
		})
		i := 0
		each(askFind, func(ctx context.Context) (bool, error) {
			for ; i < len(wanted); i++ {
				key := wanted[i]
				if _, ok := l.found[key]; ok || len(k.byArtist[key]) > 0 || !m.unheard([]string{key}) || barred(key) {
					continue
				}
				a, err := ask(ctx, names[key])
				if err != nil {
					return false, err
				}
				i++
				keep(listFound, "", key, a)
				return true, nil
			}
			return false, nil
		})
	}
	return added, errors.Join(errs...)
}
