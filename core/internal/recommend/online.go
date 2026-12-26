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

// Spend has to be called before requests are made, with their number. An error
// says that they must not be made.
type Spend func(requests int) error

// ErrSpent says the day's requests are used up.
var ErrSpent = errors.New("no more requests today")

// Online asks services about what the shelves start from. Each is optional,
// and what they answer is kept for listsKept. A question that may not be asked
// now has no answer: ok is false.
type Online struct {
	// Similar are the tracks a library's service finds like one of its own;
	// ok is also false for a library whose service has no such answer.
	Similar func(ctx context.Context, seed source.Track, spend Spend) (tracks []source.Track, ok bool, err error)
	// Artists are the artists like another; mbid is "" when it isn't known.
	Artists func(ctx context.Context, name, mbid string, spend Spend) (artists []Similar, ok bool, err error)
	// Find is the artist of that name in an online catalog, nil when none has one.
	Find func(ctx context.Context, name string, spend Spend) (artist *source.Artist, ok bool, err error)
}

const (
	listsKept    = 30 * 24 * time.Hour
	askTimeout   = 20 * time.Second
	fetchTimeout = 5 * time.Minute
	// What is asked for at most on a day, per kind.
	askTracks  = 10
	askArtists = 5
	askFind    = 10
	// maxRequests is what all of them may send on a day.
	maxRequests = 25
	// maxListed bounds a stored list.
	maxListed = 50
)

// The sources of stored lists.
const (
	listTracks  = "tracks"
	listArtists = "artists"
	listFound   = "artist"
)

func readLists(rows []history.SimilarList) lists {
	l := lists{tracks: map[source.Ref][]source.Track{}, artists: map[string][]Similar{}, found: map[string]*source.Artist{}}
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
		}
	}
	return l
}

// lists are the stored rows and those only remembered.
func (s *Service) lists(stored []history.SimilarList) []history.SimilarList {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.AppendSeq(stored, maps.Values(s.memory.lists))
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// fetch asks the services once a day, after someone looked at Home, for what
// the next days' shelves start from. What stands on a shelf today stays, and
// what the answers bring fills the places left.
func (s *Service) fetch(ctx context.Context) {
	h, err := s.store()
	if err != nil {
		return
	}
	now := h.Now()
	s.mu.Lock()
	due := s.asked && s.fetchedOn != today(now)
	if due {
		s.fetchedOn = today(now)
	}
	s.mu.Unlock()
	if !due {
		return
	}
	ctx, cancel := context.WithTimeout(source.WithPriority(ctx, source.PriorityPrefetch), fetchTimeout)
	defer cancel()
	added, sent, err := s.ask(ctx, h, now)
	switch {
	case errors.Is(err, history.ErrCleared), ctx.Err() != nil:
	case err != nil:
		log.Warnf("recommendations: can't keep what services answered: %v", err)
	}
	if sent == 0 {
		// Nothing could be asked, which may change during the day.
		s.mu.Lock()
		s.fetchedOn = 0
		s.mu.Unlock()
	}
	if added > 0 {
		s.mu.Lock()
		clear(s.short)
		s.mu.Unlock()
		s.Changed(true)
	}
}

func (s *Service) ask(ctx context.Context, h *history.Store, now time.Time) (added, sent int, err error) {
	m := s.model.Load()
	if m == nil {
		return 0, 0, nil
	}
	day := dayCode(today(now))
	spent, failed, err := h.Requests(ctx, day)
	if err != nil {
		return 0, 0, err
	}
	// Counted before they are sent, so that a restart can't forget them.
	spend := func(n int) error {
		// What would be sent comes from the model's history.
		if h.Generation() != m.generation {
			return history.ErrCleared
		}
		if spent+n > maxRequests {
			return ErrSpent
		}
		if err := h.NoteRequests(ctx, day, spent+n, failed); err != nil {
			return err
		}
		spent += n
		sent += n
		return nil
	}
	stored, err := h.SimilarLists(ctx, now.Add(-listsKept))
	if err != nil {
		return 0, sent, err
	}
	l := readLists(s.lists(stored))
	barred := s.barred(today(now), now.Location())
	s.building.Lock()
	k, err := newMaker(ctx, m, s.cfg.Rand, s.cfg.Catalog, l, nil)
	var seeds []source.Track
	if err == nil {
		k.barred = barred
		seeds = k.seeds(ctx, nil)
	}
	s.building.Unlock()
	if err != nil {
		return 0, sent, err
	}
	seeds = slices.DeleteFunc(seeds, func(t source.Track) bool { return slices.ContainsFunc(m.trackKeys(t), barred) })
	var lost error
	keep := func(list, library, seed string, v any) {
		data, err := json.Marshal(v)
		if err == nil {
			row := history.SimilarList{Source: list, Library: library, Seed: seed, At: now.Unix(), Items: data}
			if err = h.KeepSimilarList(ctx, m.generation, row); err == nil {
				added++
				s.remember(m.generation, func(k *memory) { k.lists[[3]string{list, library, seed}] = row })
			}
		}
		if err != nil {
			lost = err
		}
	}
	// each asks one question at a time. A service that fails isn't asked again
	// that day, and what it said isn't logged: it can name what was asked about.
	each := func(kind string, n int, next func(ctx context.Context) (asked bool, err error)) {
		if slices.Contains(failed, kind) {
			return
		}
		for range n {
			if ctx.Err() != nil || lost != nil {
				return
			}
			actx, cancel := context.WithTimeout(ctx, askTimeout)
			asked, err := next(actx)
			cancel()
			switch {
			case errors.Is(err, ErrSpent):
				return
			case errors.Is(err, history.ErrCleared):
				lost = err
				return
			case err != nil:
				if ctx.Err() == nil {
					failed = append(failed, kind)
					log.Infof("recommendations: a service for similar %s failed and is left alone today", kind)
					lost = h.NoteRequests(ctx, day, spent, failed)
				}
				return
			case !asked:
				return
			}
		}
	}

	if ask := s.cfg.Online.Similar; ask != nil {
		i := 0
		each(listTracks, askTracks, func(ctx context.Context) (bool, error) {
			for ; i < len(seeds); i++ {
				seed := seeds[i]
				if _, ok := l.tracks[seed.Ref()]; ok {
					continue
				}
				ts, ok, err := ask(ctx, seed, spend)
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
		each(listArtists, askArtists, func(ctx context.Context) (bool, error) {
			for ; i < len(seeds); i++ {
				keys := m.trackKeys(seeds[i])
				if len(keys) == 0 || m.artists[keys[0]] == nil || m.artists[keys[0]].name == "" {
					continue
				}
				if _, ok := l.artists[keys[0]]; ok {
					continue
				}
				as, ok, err := ask(ctx, m.artists[keys[0]].name, "", spend)
				if err != nil || !ok {
					return false, err
				}
				i++
				l.artists[keys[0]] = as[:min(len(as), maxListed)]
				keep(listArtists, "", keys[0], l.artists[keys[0]])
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
		each(listFound, askFind, func(ctx context.Context) (bool, error) {
			for ; i < len(wanted); i++ {
				key := wanted[i]
				if _, ok := l.found[key]; ok || len(k.byArtist[key]) > 0 || !m.unheard([]string{key}) || barred(key) {
					continue
				}
				a, ok, err := ask(ctx, names[key], spend)
				if err != nil || !ok {
					return false, err
				}
				i++
				keep(listFound, "", key, a)
				return true, nil
			}
			return false, nil
		})
	}
	return added, sent, lost
}
