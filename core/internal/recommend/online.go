package recommend

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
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
	// MaySearch says whether the artists of a library may be searched for in an
	// online catalog; nil is always.
	MaySearch func(library string) bool
	// Similar are the tracks a library's service or an online catalog finds
	// like one; ok is also false when none could answer.
	Similar func(ctx context.Context, seed source.Track, spend Spend) (tracks []source.Track, ok bool, err error)
	// Artists are the artists like another; mbid is "" when it isn't known.
	Artists func(ctx context.Context, name, mbid string, spend Spend) (artists []Similar, ok bool, err error)
	// Find is the artist of that name in an online catalog with the best known
	// songs, nil when none has one.
	Find func(ctx context.Context, name string, spend Spend) (artist *Found, ok bool, err error)
	// Genres are those of the artists of these names, without the names nobody knows.
	Genres func(ctx context.Context, names []string, spend Spend) (genres map[string][]string, ok bool, err error)
	// Playlists are some of a library's that aren't known yet, with their tracks.
	// With an error come those read before it.
	Playlists func(ctx context.Context, library string, known func(id string) bool, spend Spend) (lists []source.Playlist, ok bool, err error)
}

// Found is an artist of an online catalog.
type Found struct {
	Artist source.Artist  `json:"artist"`
	Songs  []source.Track `json:"songs"`
}

const (
	listsKept = 30 * 24 * time.Hour
	// playlistsKept is shorter, since they are edited.
	playlistsKept = 7 * 24 * time.Hour
	askTimeout    = 20 * time.Second
	fetchTimeout  = 5 * time.Minute
	// What is asked for at most on a day, per kind.
	askTracks   = 10
	askArtists  = 4
	askFind     = 10
	askStarters = 3
	askGenres   = 4
	// namesAtOnce go into one question about genres.
	namesAtOnce = 15
	// maxRequests is what all of them may send on a day. A song of a local file
	// takes two, to find it online and to ask for songs like it.
	maxRequests = 40
	// The requests each kind of question has for itself on a first turn; what
	// one leaves over goes to the others on a second. They add up to maxRequests.
	shareStarters, shareTracks, shareGenres, sharePlaylists = 3, 12, 3, 4
	shareArtists, shareFind                                 = 8, 10
	// maxListed bounds a stored list, maxPlaylist the tracks of a stored playlist.
	maxListed   = 50
	maxPlaylist = 200
	maxSongs    = 10
	// A kind of question a busy service refused is asked again after
	// askAgainAfter, at most askAgain times a day.
	askAgainAfter = 10 * time.Minute
	askAgain      = 4
	// fewHeard is a history too short to start from.
	fewHeard = 30
)

// The sources of stored lists.
const (
	listTracks    = "tracks"
	listArtists   = "artists"
	listFound     = "artistSongs"
	listGenres    = "genres"
	listPlaylists = "playlist"
)

func readLists(rows []history.SimilarList) lists {
	l := lists{tracks: map[source.Ref][]source.Track{}, artists: map[string][]Similar{}, found: map[string]*Found{}, genres: map[string][]string{}}
	for _, r := range rows {
		switch r.Source {
		case listTracks:
			var ts []source.Track
			if json.Unmarshal(r.Items, &ts) == nil {
				l.tracks[source.Ref{Library: r.Library, ID: r.Seed}] = ts
			}
		case listArtists:
			var as []Similar
			if json.Unmarshal(r.Items, &as) == nil {
				l.artists[r.Seed] = as
			}
		case listFound:
			var f *Found
			if json.Unmarshal(r.Items, &f) == nil {
				l.found[r.Seed] = f
			}
		case listGenres:
			var genres map[string][]string
			if json.Unmarshal(r.Items, &genres) == nil {
				maps.Copy(l.genres, genres)
			}
		case listPlaylists:
			var p source.Playlist
			if json.Unmarshal(r.Items, &p) == nil {
				l.playlists = append(l.playlists, p)
			}
		}
	}
	slices.SortFunc(l.playlists, func(a, b source.Playlist) int {
		return compareRefs(source.Ref{Library: a.Library, ID: a.ID}, source.Ref{Library: b.Library, ID: b.ID})
	})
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
	// Two at once would count the day's requests apart.
	s.fetching.Lock()
	defer s.fetching.Unlock()
	h, err := s.store()
	if err != nil {
		return
	}
	now := h.Now()
	s.mu.Lock()
	day := today(now)
	due := s.asked && s.fetchedOn != day
	// only are the kinds asked again; nil is all of them. waiting are those a
	// busy service is still to be left alone with.
	var only, waiting []string
	if due {
		s.fetchedOn = day
		if !s.retryDue(now) {
			waiting = s.busy
		}
	} else if s.asked && s.retryDue(now) {
		due, only = true, s.busy
	}
	if due {
		s.busy = waiting
		if s.retryDay != day {
			s.retryDay, s.retries = day, 0
		}
	}
	s.mu.Unlock()
	if !due {
		return
	}
	ctx, cancel := context.WithTimeout(source.WithPriority(ctx, source.PriorityPrefetch), fetchTimeout)
	defer cancel()
	added, sent, busy, err := s.ask(ctx, h, now, only, waiting)
	switch {
	case errors.Is(err, history.ErrCleared), ctx.Err() != nil:
	case err != nil:
		log.Warnf("recommendations: can't keep what services answered: %v", err)
	}
	s.mu.Lock()
	// Refused before anything was sent, nothing was tried: that uses up no retry.
	later := len(busy) > 0 && (sent == 0 || s.retries < askAgain)
	if later {
		if sent > 0 {
			s.retries++
		}
		s.busy, s.retryAt = append(busy, waiting...), h.Now().Add(askAgainAfter)
	}
	if sent == 0 && only == nil {
		// Nothing could be asked, which may change during the day.
		s.fetchedOn = 0
	}
	s.mu.Unlock()
	if later {
		// Run sleeps longer than that.
		s.poke()
	}
	s.mu.Lock()
	redraw := s.awaited && added > 0
	s.redrawDiscover = s.redrawDiscover || redraw
	s.awaited = false
	s.mu.Unlock()
	if added > 0 {
		s.mu.Lock()
		clear(s.short)
		s.mu.Unlock()
		s.Changed(true)
	}
}

// retryDue says a busy service's question is up again. Callers hold mu.
func (s *Service) retryDue(now time.Time) bool { return len(s.busy) > 0 && !now.Before(s.retryAt) }

func (s *Service) ask(ctx context.Context, h *history.Store, now time.Time, only, waiting []string) (added, sent int, busy []string, err error) {
	m := s.model.Load()
	if m == nil {
		return 0, 0, nil, nil
	}
	day := dayCode(today(now))
	spent, failed, err := h.Requests(ctx, day)
	if err != nil {
		return 0, 0, nil, err
	}
	// share is what is left to the question at hand on its first turn.
	share := maxRequests
	// Counted before they are sent, so that a restart can't forget them.
	spend := func(n int) error {
		// What would be sent comes from the model's history.
		if h.Generation() != m.generation {
			return history.ErrCleared
		}
		if n > share || spent+n > maxRequests {
			return ErrSpent
		}
		if err := h.NoteRequests(ctx, day, spent+n, failed); err != nil {
			return err
		}
		spent += n
		sent += n
		share -= n
		return nil
	}
	stored, err := h.SimilarLists(ctx, now.Add(-listsKept))
	if err != nil {
		return 0, sent, nil, err
	}
	l := readLists(s.lists(stored))
	barred := s.barred(today(now), now.Location())
	s.building.Lock()
	k, err := newMaker(ctx, m, s.cfg.Rand, s.cfg.Catalog, l, nil)
	var seeds []source.Track
	if err == nil {
		k.barred = barred
		// Those the shelf may be named after next, and all else that was liked.
		seeds = uniqueBy(alternate(k.likeSeeds(ctx), k.seeds(ctx)), source.Track.Ref)
	}
	s.building.Unlock()
	if err != nil {
		return 0, sent, nil, err
	}
	seeds = slices.DeleteFunc(seeds, func(t source.Track) bool { return slices.ContainsFunc(m.trackKeys(t), barred) })
	// The artists to start from: of what was liked, and followed ones while
	// little was heard.
	var artists []string
	for _, t := range seeds {
		if keys := m.trackKeys(t); len(keys) > 0 {
			artists = append(artists, keys[0])
		}
	}
	var followed []string
	if m.distinct < fewHeard {
		for _, key := range sortedKeys(m.artists) {
			if m.artists[key].followed && !barred(key) {
				followed = append(followed, key)
			}
		}
		s.building.Lock()
		s.cfg.Rand.Shuffle(len(followed), func(i, j int) { followed[i], followed[j] = followed[j], followed[i] })
		s.building.Unlock()
		artists = alternate(artists, followed)
	}
	artists = slices.DeleteFunc(uniqueBy(artists, itself), func(key string) bool {
		return m.artists[key] == nil || m.artists[key].name == ""
	})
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
	// each asks one question at a time, up to n of them. A busy or unreachable
	// service is asked again later, one that fails otherwise not again that day;
	// what it said isn't logged: it can name what was asked about.
	var again []func()
	each := func(kind string, mine, n int, next func(ctx context.Context) (asked bool, err error)) {
		turn := func(limit int) {
			share = limit
			for n > 0 {
				if ctx.Err() != nil || lost != nil || slices.Contains(failed, kind) || slices.Contains(busy, kind) {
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
				case errors.Is(err, source.ErrBusy), errors.Is(source.Unreachable(err), source.ErrNoConnection):
					busy = append(busy, kind)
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
				n--
			}
		}
		if only != nil && !slices.Contains(only, kind) || slices.Contains(waiting, kind) {
			return
		}
		turn(mine)
		again = append(again, func() { turn(maxRequests) })
	}

	find := func(mine, n int, wanted []string, name func(key string) string) {
		ask := s.cfg.Online.Find
		if ask == nil {
			return
		}
		each(listFound, mine, n, func(ctx context.Context) (bool, error) {
			for len(wanted) > 0 {
				key := wanted[0]
				if _, ok := l.found[key]; ok || name(key) == "" {
					wanted = wanted[1:]
					continue
				}
				f, ok, err := ask(ctx, name(key), spend)
				// One the share had no room for stays for the second turn.
				if !errors.Is(err, ErrSpent) {
					wanted = wanted[1:]
				}
				if err != nil || !ok {
					return false, err
				}
				if f != nil {
					f.Songs = f.Songs[:min(len(f.Songs), maxSongs)]
				}
				l.found[key] = f
				keep(listFound, "", key, f)
				return true, nil
			}
			return false, nil
		})
	}
	nameOf := func(key string) string {
		if a := m.artists[key]; a != nil {
			return a.name
		}
		return ""
	}
	searchable := slices.Clone(followed)
	if may := s.cfg.Online.MaySearch; may != nil {
		searchable = slices.DeleteFunc(searchable, func(key string) bool {
			return !slices.ContainsFunc(k.scene(ctx).ids[key], func(r source.Ref) bool { return may(r.Library) })
		})
	}
	find(shareStarters, askStarters, searchable, nameOf)
	var starters []source.Track
	for _, key := range followed {
		if f := l.found[key]; f != nil && len(f.Songs) > 0 {
			starters = append(starters, f.Songs[0])
		}
	}
	if ask := s.cfg.Online.Similar; ask != nil {
		from := uniqueBy(alternate(seeds, starters), source.Track.Ref)
		each(listTracks, shareTracks, askTracks, func(ctx context.Context) (bool, error) {
			for len(from) > 0 {
				seed := from[0]
				if _, ok := l.tracks[seed.Ref()]; ok {
					from = from[1:]
					continue
				}
				ts, ok, err := ask(ctx, seed, spend)
				if !errors.Is(err, ErrSpent) {
					from = from[1:]
				}
				if err != nil {
					return false, err
				}
				if ok {
					l.tracks[seed.Ref()] = ts[:min(len(ts), maxListed)]
					keep(listTracks, seed.Library, seed.ID, l.tracks[seed.Ref()])
					return true, nil
				}
			}
			return false, nil
		})
	}
	if ask := s.cfg.Online.Genres; ask != nil {
		wanted := k.withoutGenre(ctx, seeds)
		each(listGenres, shareGenres, askGenres, func(ctx context.Context) (bool, error) {
			if len(wanted) == 0 {
				return false, nil
			}
			some := wanted[:min(len(wanted), namesAtOnce)]
			names := make([]string, len(some))
			for i, a := range some {
				names[i] = a.name
			}
			answer, ok, err := ask(ctx, names, spend)
			if !errors.Is(err, ErrSpent) {
				wanted = wanted[len(some):]
			}
			if err != nil || !ok {
				return false, err
			}
			genres := map[string][]string{}
			for _, a := range some {
				// One nobody knows is noted too, so that it isn't asked about again.
				genres[a.key] = genresIn(answer[a.name])
			}
			keep(listGenres, "", some[0].key, genres)
			return true, nil
		})
	}
	if ask := s.cfg.Online.Playlists; ask != nil {
		fresh := map[source.Ref]bool{}
		for _, r := range stored {
			if r.Source == listPlaylists && now.Sub(time.Unix(r.At, 0)) < playlistsKept {
				fresh[source.Ref{Library: r.Library, ID: r.Seed}] = true
			}
		}
		libs := sortedKeys(k.on)
		each(listPlaylists, sharePlaylists, len(libs), func(ctx context.Context) (bool, error) {
			for len(libs) > 0 {
				lib := libs[0]
				lists, ok, err := ask(ctx, lib, func(id string) bool { return fresh[source.Ref{Library: lib, ID: id}] }, spend)
				for _, p := range lists {
					p.TrackCount = max(p.TrackCount, len(p.Tracks))
					p.Tracks = p.Tracks[:min(len(p.Tracks), maxPlaylist)]
					keep(listPlaylists, lib, p.ID, p)
					fresh[source.Ref{Library: lib, ID: p.ID}] = true
				}
				// The rest of a library's are read on the second turn.
				if !errors.Is(err, ErrSpent) {
					libs = libs[1:]
				}
				if ok || err != nil {
					return ok, err
				}
			}
			return false, nil
		})
	}
	if ask := s.cfg.Online.Artists; ask != nil {
		each(listArtists, shareArtists, askArtists, func(ctx context.Context) (bool, error) {
			for len(artists) > 0 {
				key := artists[0]
				if _, ok := l.artists[key]; ok {
					artists = artists[1:]
					continue
				}
				as, ok, err := ask(ctx, m.artists[key].name, "", spend)
				if !errors.Is(err, ErrSpent) {
					artists = artists[1:]
				}
				if err != nil || !ok {
					return false, err
				}
				l.artists[key] = as[:min(len(as), maxListed)]
				keep(listArtists, "", key, l.artists[key])
				return true, nil
			}
			return false, nil
		})
	}
	names := map[string]string{}
	for _, as := range l.artists {
		for _, a := range as {
			names[ArtistKey("", "", a.Name)] = a.Name
		}
	}
	near := k.near()
	wanted := slices.SortedFunc(maps.Keys(near), func(a, b string) int {
		return cmp.Or(cmp.Compare(near[b].fit, near[a].fit), cmp.Compare(a, b))
	})
	wanted = slices.DeleteFunc(wanted, func(key string) bool {
		return len(k.byArtist[key]) > 0 || !m.unheard([]string{key}) || barred(key)
	})
	find(shareFind, askFind, wanted, func(key string) string { return names[key] })
	for _, turn := range again {
		turn()
	}
	return added, sent, busy, lost
}

func uniqueBy[T any, K comparable](from []T, key func(T) K) []T {
	seen := map[K]bool{}
	return slices.DeleteFunc(from, func(v T) bool {
		again := seen[key(v)]
		seen[key(v)] = true
		return again
	})
}

func itself(s string) string { return s }

// genresIn are the known genres among what people tag artists with, which holds
// their country and "seen live" as well.
func genresIn(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		for _, g := range source.GenreKeys(t) {
			if len(stylesOf(g)) > 0 {
				out = append(out, g)
			}
		}
	}
	return out
}

type namedArtist struct{ key, name string }

// withoutGenre are the artists whose genre would tell most: those of the
// songs asked about first, then listed ones the listener knows, which services
// name for being liked rather than for being alike, then the others.
func (k *maker) withoutGenre(ctx context.Context, seeds []source.Track) []namedArtist {
	s := k.scene(ctx)
	var own, known, others []namedArtist
	ask := func(to *[]namedArtist, t source.Track) {
		by := t.Artists
		if len(by) == 0 {
			by = source.SingleArtist(t.Artist, t.ArtistID)
		}
		for _, a := range by {
			key := k.m.key(t.Library, a.ID, a.Name)
			if _, asked := k.lists.genres[key]; asked || a.Name == "" || k.barred(key) || s.ofArtist(key).exact() {
				continue
			}
			*to = append(*to, namedArtist{key, a.Name})
		}
	}
	for _, seed := range seeds {
		list := k.lists.tracks[seed.Ref()]
		if len(list) == 0 {
			continue
		}
		ask(&own, seed)
		for _, t := range list {
			to := &others
			if slices.ContainsFunc(k.m.trackKeys(t), func(a string) bool { return k.m.artists[a] != nil && k.m.artists[a].listens > 0 }) {
				to = &known
			}
			ask(to, t)
		}
	}
	return uniqueBy(slices.Concat(own, known, others), func(a namedArtist) string { return a.key })
}
