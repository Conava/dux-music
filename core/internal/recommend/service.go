package recommend

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/source"
)

// Topic says that Home's shelves or the artists chosen about changed.
const Topic = "recs"

// Config is what the service works with. History and Catalog are required.
type Config struct {
	// History is nil while it isn't open.
	History func() *history.Store
	Catalog Catalog
	Online  Online
	Publish func(topic string, data any)
	// Watched says a window is open; nil is always.
	Watched func() bool
	// Rand makes the days' draws; nil is a random one.
	Rand *rand.Rand
}

const (
	// lookAgain bounds how long a new day or part of the day goes unnoticed: a
	// timer doesn't run while the computer sleeps.
	lookAgain    = 30 * time.Minute
	buildTimeout = time.Minute
	// keptDays is how long the shelves of a day are kept to rest artists and seeds.
	keptDays = 21
)

var errNoHistory = errors.New("the listening history is not available")

// Service prepares Home's own shelves in the background and answers for the
// artists the user wants less of or none of.
type Service struct {
	cfg   Config
	model atomic.Pointer[Model]
	// building lets one build run at a time; it guards rand.
	building sync.Mutex
	// choosing orders the choices, which don't wait for a build.
	choosing sync.Mutex
	wake     chan struct{}

	mu      sync.Mutex
	choices map[string]history.ArtistChoice
	songs   map[source.Ref]history.BlockedSong
	// told are the songs their accounts may dislike; epoch changes when one
	// is forgotten.
	told  map[source.Ref]bool
	epoch int
	// unsaved are the old keys of choices whose new one couldn't be stored,
	// guarded by choosing.
	unsaved map[string][]string
	// loaded says choices were read.
	loaded bool
	home   *Home
	// homeSlot is the day and part of it that home was made for.
	homeSlot string
	asked    bool
	// dirty says something changed since the last build, urgent that an open
	// window should see it at once, and wanted that somebody asked for Home.
	dirty, urgent, wanted bool
	// working says a build of Home is under way.
	working bool
	// promised says somebody was told to wait, and hears of the next build even
	// when it changes nothing.
	promised bool
	// short are the shelves that couldn't be filled today, with what they held.
	short map[shelfDay]int
	// libraries are those that were on last.
	libraries []string
	// restore are the shelves an undo brings back with the next build.
	restore   []history.Recommended
	fetchedOn int
	// before are the shelves as they stood before the last choice.
	before map[string][]history.Recommended
	memory memory
}

// memory holds what this run made, since nothing is stored while the history
// or suggestions aren't recorded and a day's shelves stay the same even then.
type memory struct {
	// generation is the history's that all of it was made of.
	generation int
	shelves    map[shelfDay]history.Recommended
	lists      map[[3]string]history.SimilarList
}

type shelfDay struct {
	day   int
	shelf string
}

func newMemory() memory {
	return memory{shelves: map[shelfDay]history.Recommended{}, lists: map[[3]string]history.SimilarList{}}
}

// forget drops what was made of a history that was deleted since, which can be
// noticed before Cleared is called.
func (s *Service) forget(h *history.Store) {
	generation := h.Generation()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memory.generation == generation {
		return
	}
	s.memory = newMemory()
	s.memory.generation = generation
	s.before, s.restore = map[string][]history.Recommended{}, nil
}

// remember adds what was made of that generation of the history.
func (s *Service) remember(generation int, add func(*memory)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memory.generation == generation {
		add(&s.memory)
	}
}

// recommended are the shelves since day, newest first, stored or remembered.
func (s *Service) recommended(ctx context.Context, h *history.Store, since int) ([]history.Recommended, error) {
	s.forget(h)
	rows, err := h.Recommended(ctx, since)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows = slices.DeleteFunc(rows, func(r history.Recommended) bool {
		_, ok := s.memory.shelves[shelfDay{r.Day, r.Shelf}]
		return ok
	})
	for at, r := range s.memory.shelves {
		if at.day >= since {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, func(a, b history.Recommended) int {
		return cmp.Or(cmp.Compare(b.Day, a.Day), strings.Compare(a.Shelf, b.Shelf))
	})
	return rows, nil
}

func (s *Service) keepShelves(ctx context.Context, h *history.Store, generation int, rows []history.Recommended, since int) error {
	if err := h.KeepRecommended(ctx, generation, rows, since); err != nil {
		return err
	}
	s.remember(generation, func(k *memory) {
		maps.DeleteFunc(k.shelves, func(at shelfDay, _ history.Recommended) bool { return at.day < since })
		for _, r := range rows {
			k.shelves[shelfDay{r.Day, r.Shelf}] = r
		}
	})
	return nil
}

// Cleared forgets what was made of a history that was deleted. The artists the
// user chose about stay.
func (s *Service) Cleared() {
	s.building.Lock()
	s.mu.Lock()
	s.memory, s.home, s.before, s.restore = newMemory(), nil, map[string][]history.Recommended{}, nil
	clear(s.short)
	s.model.Store(nil)
	s.mu.Unlock()
	s.building.Unlock()
	s.Changed(true)
}

func New(cfg Config) *Service {
	if cfg.Watched == nil {
		cfg.Watched = func() bool { return true }
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	if cfg.Publish == nil {
		cfg.Publish = func(string, any) {}
	}
	return &Service{cfg: cfg, wake: make(chan struct{}, 1), choices: map[string]history.ArtistChoice{}, songs: map[source.Ref]history.BlockedSong{}, told: map[source.Ref]bool{}, before: map[string][]history.Recommended{}, memory: newMemory(), short: map[shelfDay]int{}}
}

func (s *Service) store() (*history.Store, error) {
	if h := s.cfg.History(); h != nil {
		return h, nil
	}
	return nil, errNoHistory
}

// Changed says the history changed. Home follows when it is next asked for, or
// at once in an open window when now is set.
func (s *Service) Changed(now bool) {
	s.mu.Lock()
	s.dirty = true
	s.urgent = s.urgent || now
	s.mu.Unlock()
	if now {
		s.poke()
	}
}

// LibrariesChanged takes a library that is gone or signed out off Home at once.
func (s *Service) LibrariesChanged(ctx context.Context) {
	libs, err := s.cfg.Catalog.Libraries(ctx)
	if err != nil {
		log.Warnf("recommendations: %v", err)
		return
	}
	s.mu.Lock()
	moved := s.asked && !slices.Equal(libs, s.libraries)
	s.libraries = libs
	clear(s.short)
	s.mu.Unlock()
	s.Changed(moved)
	if moved {
		s.cfg.Publish(Topic, map[string]any{"type": "home"})
	}
}

// PlaylistsChanged takes a deleted playlist off Home at once.
func (s *Service) PlaylistsChanged(ctx context.Context) {
	s.mu.Lock()
	home := s.home
	s.mu.Unlock()
	if home == nil {
		return
	}
	for _, shelf := range home.Shelves {
		for _, it := range shelf.Items {
			if it.Playlist != nil && s.cfg.Catalog.PlaylistGone(ctx, it.Playlist.Library, it.Playlist.ID) {
				s.Changed(true)
				s.cfg.Publish(Topic, map[string]any{"type": "home"})
				return
			}
		}
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// now is the present on the history's clock.
func (s *Service) now() time.Time {
	if h := s.cfg.History(); h != nil {
		return h.Now()
	}
	return time.Now()
}

func slotName(now time.Time) string { return fmt.Sprintf("%d.%d", today(now), slotOf(now)) }

// Run prepares what is asked for until ctx ends. Without anyone asking it does
// nothing.
func (s *Service) Run(ctx context.Context) {
	// Asking services takes long, and a choice made meanwhile shows at once.
	var asking sync.WaitGroup
	defer asking.Wait()
	for {
		watched := s.cfg.Watched()
		now := s.now()
		s.mu.Lock()
		wait := time.Duration(-1)
		switch {
		case s.wanted, s.asked && watched && (s.urgent || s.homeSlot != slotName(now)):
			wait = 0
		case s.asked:
			wait = lookAgain
		}
		s.mu.Unlock()
		if wait == 0 {
			err := s.Prepare(ctx)
			switch {
			case err == nil:
				asking.Go(func() { s.fetch(ctx) })
				continue
			case ctx.Err() != nil:
				return
			case errors.Is(err, history.ErrCleared):
				continue
			}
			log.Warnf("recommendations: %v", err)
			wait = time.Minute
		}
		var due <-chan time.Time
		if wait > 0 {
			due = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-due:
		}
	}
}

// Prepare reads the history and puts today's shelves together.
func (s *Service) Prepare(ctx context.Context) (err error) {
	s.building.Lock()
	defer s.building.Unlock()
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	h, err := s.store()
	if err != nil {
		return err
	}
	s.mu.Lock()
	dirty, urgent, wanted, asked := s.dirty, s.urgent, s.wanted, s.asked
	s.dirty, s.urgent, s.wanted, s.working = false, false, false, asked
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.working = false
		if err == nil {
			return
		}
		s.dirty, s.urgent, s.wanted = s.dirty || dirty, s.urgent || urgent, s.wanted || wanted
	}()
	if err := s.load(ctx, h); err != nil {
		return err
	}
	now := h.Now()
	s.forget(h)
	generation := h.Generation()
	m, err := s.read(ctx, h, now)
	if err != nil {
		return err
	}
	m.generation = generation
	s.model.Store(m)
	if !asked {
		return nil
	}
	return s.build(ctx, h, generation, m, now)
}

func (s *Service) read(ctx context.Context, h *history.Store, now time.Time) (*Model, error) {
	var r Records
	var err error
	if r.Tracks, err = h.HeardTracks(ctx); err != nil {
		return nil, err
	}
	if r.Origins, err = h.HeardOrigins(ctx); err != nil {
		return nil, err
	}
	if err = h.EachHeard(ctx, func(l history.Heard) { r.Listens = append(r.Listens, l) }); err != nil {
		return nil, err
	}
	if r.Server, err = h.ServerPlays(ctx); err != nil {
		return nil, err
	}
	if r.Reactions, err = h.Reactions(ctx); err != nil {
		return nil, err
	}
	if r.Suggestions, err = h.SuggestionDays(ctx); err != nil {
		return nil, err
	}
	libs, err := s.cfg.Catalog.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	for _, lib := range libs {
		f, err := s.cfg.Catalog.Favorites(ctx, lib)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			log.Warnf("recommendations: favorites of %s: %v", lib, err)
		}
		r.Favorites.Tracks = append(r.Favorites.Tracks, f.Tracks...)
		r.Favorites.Albums = append(r.Favorites.Albums, f.Albums...)
		r.Favorites.Artists = append(r.Favorites.Artists, f.Artists...)
		songs, err := s.cfg.Catalog.Songs(ctx, lib)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			log.Warnf("recommendations: songs of %s: %v", lib, err)
		}
		r.Songs = append(r.Songs, songs...)
	}
	m := NewModel(r, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, c := range s.choices {
		if c.LessAt > 0 && now.Sub(time.Unix(c.LessAt, 0)) < lessFor {
			m.visible[key] = min(m.visibility([]string{key}), lessVisible)
		}
	}
	return m, nil
}

// keptShelf is how a shelf is stored.
type keptShelf struct {
	Seed  *Seed      `json:"seed,omitempty"`
	Items []keptItem `json:"items"`
}

func (k keptShelf) items() []Item {
	out := make([]Item, 0, len(k.Items))
	for _, it := range k.Items {
		if (Item(it)).key() != (itemKey{}) {
			out = append(out, Item(it))
		}
	}
	return out
}

// kept are the stored shelves by id and day number.
type kept map[string]map[int]keptShelf

func (k kept) at(shelf string, on int) keptShelf { return k[shelf][on] }

func readKept(rows []history.Recommended) kept {
	out := kept{}
	for _, r := range rows {
		var shelf keptShelf
		if json.Unmarshal(r.Items, &shelf) != nil {
			continue
		}
		if out[r.Shelf] == nil {
			out[r.Shelf] = map[int]keptShelf{}
		}
		out[r.Shelf][dayOf(r.Day)] = shelf
	}
	return out
}

// partOf is the id a shelf is stored under that changes with the time of day.
func partOf(shelf string, now time.Time) string {
	if shelf != ShelfTimeOfDay {
		return shelf
	}
	return fmt.Sprintf("%s.%d", shelf, slotOf(now))
}

// monday is the day number of the week's first day.
func monday(on int) int { return on - (on+3)%7 }

// standing are the artists that stood on a shelf daysInARow days in a row, the
// days it was put together on, without being taken up, and are off it for daysOff.
func (m *Model) standing(k kept, on int) func(shelf, artist string) bool {
	type spot struct{ shelf, artist string }
	days := map[string]map[int]bool{}
	stood := map[spot]map[int]bool{}
	for id, byDay := range k {
		shelf, _, _ := strings.Cut(id, ".")
		if days[shelf] == nil {
			days[shelf] = map[int]bool{}
		}
		for d, s := range byDay {
			if d >= on {
				continue
			}
			days[shelf][d] = true
			for _, it := range s.items() {
				for _, a := range m.artistsOf(it) {
					if stood[spot{shelf, a}] == nil {
						stood[spot{shelf, a}] = map[int]bool{}
					}
					stood[spot{shelf, a}][d] = true
				}
			}
		}
	}
	return func(shelf, artist string) bool {
		stoodOn := stood[spot{shelf, artist}]
		if len(stoodOn) < daysInARow {
			return false
		}
		run, first, last := 0, 0, 0
		for _, d := range slices.Backward(slices.Sorted(maps.Keys(days[shelf]))) {
			if !stoodOn[d] {
				if run > 0 {
					break
				}
				continue
			}
			if run == 0 {
				last = d
			}
			run, first = run+1, d
		}
		return run >= daysInARow && on-last <= daysOff && m.takenOn[artist] < first
	}
}

// build fills today's shelves: what they hold already stays, unless it was
// turned down or is gone.
func (s *Service) build(ctx context.Context, h *history.Store, generation int, m *Model, now time.Time) error {
	on := today(now)
	if err := s.putBack(ctx, h, generation, on); err != nil {
		return err
	}
	rows, err := s.recommended(ctx, h, dayCode(on-keptDays))
	if err != nil {
		return err
	}
	k := readKept(rows)
	stored, err := h.SimilarLists(ctx, now.Add(-listsKept))
	if err != nil {
		return err
	}
	releases, err := s.releases(ctx, h, now)
	if err != nil {
		return err
	}
	mk, err := newMaker(ctx, m, s.cfg.Rand, s.cfg.Catalog, readLists(s.lists(stored)), releases)
	if err != nil {
		return err
	}
	barred := s.barred(on, now.Location())
	mk.barred = barred
	b := newBoard(m, s.cfg.Rand, barred, m.standing(k, on))
	b.blocked = s.blockedItem
	stay := map[string]keptShelf{}
	// Shelves that follow what was just heard or released are made anew.
	for _, p := range shelfPlans {
		if p.ordered {
			continue
		}
		at := on
		if p.fixed {
			at = monday(on)
		}
		old := k.at(partOf(p.id, now), at)
		stay[p.id] = keptShelf{Seed: old.Seed, Items: mk.stay(ctx, b, old.items())}
	}
	resting := map[itemKey]bool{}
	for d, shelf := range k[ShelfBecause] {
		if shelf.Seed != nil && d < on && on-d < seedAgain {
			resting[itemKey{shelf.Seed.Kind, shelf.Seed.Library, shelf.Seed.ID}] = true
		}
	}
	made := map[string]Shelf{}
	for _, id := range fillOrder {
		p := planOf(id)
		shelf := Shelf{ID: id, Seed: stay[id].Seed}
		items := stay[id].items()
		switch id {
		case ShelfBecause:
			shelf.Items = items
			if s.fillable(p, items, now) {
				shelf.Seed, shelf.Items = mk.fillBecause(ctx, b, p, stay[id], resting)
			}
		case ShelfWeekly:
			shelf.Items = items
			if s.fillable(p, items, now) {
				known, fresh := mk.weekly(ctx)
				first := p
				first.size, first.tryOuts = max(len(items), weeklyKnown), 0
				shelf.Items = b.fill(p, b.fill(first, items, known), fresh)
			}
		default:
			shelf.Items = items
			if p.ordered || s.fillable(p, items, now) {
				shelf.Items = b.fill(p, items, mk.candidates(ctx, id))
			}
		}
		if len(shelf.Items) >= p.least {
			made[id] = shelf
		}
		s.noteShort(p, len(shelf.Items), now)
	}
	home := Home{Day: now.Format(time.DateOnly), Shelves: []Shelf{}}
	var keep []history.Recommended
	for _, p := range shelfPlans {
		shelf, ok := made[p.id]
		at := on
		if p.fixed {
			at = monday(on)
		}
		id := partOf(p.id, now)
		if !ok && k.at(id, at).Items == nil {
			continue
		}
		data, err := json.Marshal(keepShelf(shelf))
		if err != nil {
			return err
		}
		keep = append(keep, history.Recommended{Day: dayCode(at), Shelf: id, Items: data})
		if ok {
			home.Shelves = append(home.Shelves, shelf)
		}
	}
	if err := s.keepShelves(ctx, h, generation, keep, dayCode(on-keptDays)); err != nil {
		return err
	}
	s.mu.Lock()
	same := s.home != nil && sameHome(*s.home, home)
	s.home, s.homeSlot = &home, slotName(now)
	// Whoever asked during the build gets what it made.
	s.wanted, s.working = false, false
	tell := !same || s.promised
	s.promised = false
	s.mu.Unlock()
	if tell {
		s.cfg.Publish(Topic, map[string]any{"type": "home"})
	}
	return nil
}

func shortKey(p shelfPlan, now time.Time) shelfDay { return shelfDay{today(now), partOf(p.id, now)} }

// fillable says a shelf has places left that weren't tried in vain today. One
// that lost an item since is tried again.
func (s *Service) fillable(p shelfPlan, items []Item, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, tried := s.short[shortKey(p, now)]
	return len(items) < p.size && (!tried || len(items) < held)
}

func (s *Service) noteShort(p shelfPlan, items int, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.short, func(at shelfDay, _ int) bool { return at.day != today(now) })
	if items < p.size && !p.ordered {
		if items < p.least {
			items = 0
		}
		s.short[shortKey(p, now)] = items
	}
}

// putBack stores the shelves an undo brings back.
func (s *Service) putBack(ctx context.Context, h *history.Store, generation, on int) error {
	s.mu.Lock()
	rows := s.restore
	s.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	if rows[0].Day == dayCode(on) {
		if err := s.keepShelves(ctx, h, generation, rows, dayCode(on-keptDays)); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.restore = nil
	s.mu.Unlock()
	return nil
}

func keepShelf(s Shelf) keptShelf {
	k := keptShelf{Seed: s.Seed, Items: make([]keptItem, len(s.Items))}
	for i, it := range s.Items {
		k.Items[i] = keptItem(it)
	}
	return k
}

func sameHome(a, b Home) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(x) == string(y)
}

// releases are those of the followed artists that came out while the app
// watched, newest first.
func (s *Service) releases(ctx context.Context, h *history.Store, now time.Time) ([]release, error) {
	libs, err := s.cfg.Catalog.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []release
	for _, lib := range libs {
		checks, err := h.ReleaseChecks(ctx, lib)
		if err != nil {
			return nil, err
		}
		for artist, c := range checks {
			for _, a := range c.Albums {
				if at, ok := c.New[a.ID]; ok && now.Sub(time.Unix(at, 0)) < releaseDays {
					a.Library = lib
					out = append(out, release{artist, a, at})
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b release) int {
		return cmp.Or(cmp.Compare(b.seen, a.seen), compareRefs(source.Ref{Library: a.album.Library, ID: a.album.ID}, source.Ref{Library: b.album.Library, ID: b.album.ID}))
	})
	return out, nil
}

// candidates are those of the shelves that need nothing of their own.
func (k *maker) candidates(ctx context.Context, shelf string) []candidate {
	switch shelf {
	case ShelfDiscover:
		return k.discover()
	case ShelfNewReleases:
		return k.newReleases()
	case ShelfForgotten:
		return k.forgotten(ctx)
	case ShelfKeepListening:
		return k.keepListening(ctx)
	case ShelfTimeOfDay:
		return k.timeOfDay(ctx)
	}
	return nil
}

// stay are the items of a shelf that remain for the day, counted on b.
func (k *maker) stay(ctx context.Context, b *board, items []Item) []keptItem {
	var tracks []source.Track
	for _, it := range items {
		if it.Track != nil {
			tracks = append(tracks, *it.Track)
		}
	}
	present := map[source.Ref]source.Track{}
	for _, t := range k.catalog.Present(ctx, tracks) {
		present[t.Ref()] = t
	}
	var out []keptItem
	for _, it := range items {
		key := it.key()
		if !k.on[key.library] || k.m.rejected[key] || b.blocked(it) || slices.ContainsFunc(it.SeedArtists, b.barred) {
			continue
		}
		if it.Track != nil {
			t, ok := present[it.Track.Ref()]
			if !ok || !k.usable(t) {
				continue
			}
			it.Track = &t
		}
		artists := k.m.artistsOf(it)
		if slices.ContainsFunc(artists, b.barred) {
			continue
		}
		b.put(it, artists, map[string]int{})
		out = append(out, keptItem(it))
	}
	return out
}

// fillBecause keeps the day's seed, or finds one with enough tracks like it.
func (k *maker) fillBecause(ctx context.Context, b *board, p shelfPlan, old keptShelf, resting map[itemKey]bool) (*Seed, []Item) {
	if old.Seed != nil {
		ref := source.Ref{Library: old.Seed.Library, ID: old.Seed.ID}
		st := k.m.tracks[ref]
		if st != nil && k.on[ref.Library] && !slices.ContainsFunc(st.keys, b.barred) {
			b.seeds[itemKey{source.ItemTrack, ref.Library, ref.ID}] = true
			items := old.items()
			if len(items) < p.size {
				items = b.fill(p, items, k.because(ctx, st.track))
			}
			return old.Seed, items
		}
	}
	tries := 0
	for _, seed := range k.seeds(ctx, resting) {
		if slices.ContainsFunc(k.m.trackKeys(seed), b.barred) {
			continue
		}
		if tries++; tries > seedTries {
			break
		}
		found := k.because(ctx, seed)
		if b.room(p, found) < p.least {
			continue
		}
		b.seeds[itemKey{source.ItemTrack, seed.Library, seed.ID}] = true
		// Another seed's items don't belong here.
		for _, it := range old.items() {
			b.drop(it)
		}
		return &Seed{Kind: source.ItemTrack, Library: seed.Library, ID: seed.ID, Name: seed.Title, Artist: seed.Artist}, b.fill(p, nil, found)
	}
	return nil, nil
}

// room is how many artists among the candidates may still take a place.
func (b *board) room(p shelfPlan, candidates []candidate) int {
	artists := map[string]bool{}
	for _, c := range candidates {
		if len(c.artists) > 0 && b.allowed(p, c, nil, 1) {
			artists[c.artists[0]] = true
		}
	}
	return len(artists)
}

func (b *board) drop(it Item) {
	delete(b.items, it.key())
	for _, a := range b.m.artistsOf(it) {
		b.artists[a]--
	}
}
