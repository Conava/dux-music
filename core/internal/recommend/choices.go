package recommend

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Artist names an artist to choose about: by name, or by library and id.
type Artist struct {
	Library  string `json:"library"`
	ArtistID string `json:"artistId"`
	Artist   string `json:"artist"`
}

// HiddenArtist is one the user blocked; Since is in unix seconds.
type HiddenArtist struct {
	Artist
	Since int64 `json:"since"`
}

func (s *Service) load(ctx context.Context, h *history.Store) error {
	s.mu.Lock()
	loaded := s.loaded
	s.mu.Unlock()
	if loaded {
		return nil
	}
	// No choice may be made between the read and the rows rekey writes back.
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	loaded = s.loaded
	s.mu.Unlock()
	if loaded {
		return nil
	}
	all, err := h.ArtistChoices(ctx)
	if err != nil {
		return err
	}
	all, s.unsaved = rekey(ctx, h, all)
	songs, err := h.BlockedSongs(ctx)
	if err != nil {
		return err
	}
	disliked, err := h.AccountDislikes(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = true
	for _, b := range disliked {
		s.told[source.Ref{Library: b.Library, ID: b.ID}] = true
	}
	for _, c := range all {
		s.choices[c.Key] = c
	}
	for _, b := range songs {
		s.songs[source.Ref{Library: b.Library, ID: b.ID}] = b
	}
	return nil
}

// rekey stores the choices whose name now folds to another key under that
// one, and makes one of those that meet there. A failed write leaves the rows
// for the next start; the choices hold in this run either way, and the old keys
// left over are returned under their new ones.
func rekey(ctx context.Context, h *history.Store, all []history.ArtistChoice) ([]history.ArtistChoice, map[string][]string) {
	byKey := map[string]history.ArtistChoice{}
	var old []string
	renamed := map[string][]string{}
	changed := map[string]bool{}
	for _, c := range all {
		if key := ArtistKey("", "", c.Artist); key != "" && key != c.Key {
			old = append(old, c.Key)
			renamed[key] = append(renamed[key], c.Key)
			c.Key, changed[key] = key, true
		}
		if was, ok := byKey[c.Key]; ok {
			c.LessAt, c.HiddenAt = max(c.LessAt, was.LessAt), max(c.HiddenAt, was.HiddenAt)
			c.LessBefore, c.HiddenBefore = max(c.LessBefore, was.LessBefore), max(c.HiddenBefore, was.HiddenBefore)
		}
		byKey[c.Key] = c
	}
	write := func() error {
		// The new row first: a stop in between must not lose a choice.
		for key := range changed {
			if err := h.ChooseArtist(ctx, byKey[key]); err != nil {
				return err
			}
		}
		for _, key := range old {
			if _, kept := byKey[key]; kept {
				continue
			}
			// A choice with no times is deleted.
			if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: key}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := write(); err != nil {
		log.Warnf("recommendations: storing the choices under their new names: %v", err)
	} else {
		renamed = nil
	}
	return slices.Collect(maps.Values(byKey)), renamed
}

// barred are the blocked artists, and for the rest of the day those the user
// wants less of: the choice has to show at once.
func (s *Service) barred(on int, loc *time.Location) func(artist string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for key, c := range s.choices {
		if c.HiddenAt > 0 || c.LessAt > 0 && today(time.Unix(c.LessAt, 0).In(loc)) == on {
			out[key] = true
		}
	}
	return func(artist string) bool { return out[artist] }
}

// name finds the key and name of an artist known by id alone: items are told
// apart by name, so an id nobody can name would hide nothing.
func (s *Service) name(ctx context.Context, h *history.Store, a Artist) (key, name string, err error) {
	if name = source.Clean(a.Artist); name != "" {
		return ArtistKey("", "", name), name, nil
	}
	if a.ArtistID == "" {
		return "", "", errors.New("an artist, or library and artistId, is required")
	}
	if m := s.model.Load(); m != nil {
		if key := m.names[source.Ref{Library: a.Library, ID: a.ArtistID}]; key != "" {
			if st := m.artists[key]; st != nil && st.name != "" {
				return key, st.name, nil
			}
		}
	}
	if name = s.cfg.Catalog.ArtistName(ctx, a.Library, a.ArtistID); name != "" {
		return ArtistKey("", "", name), name, nil
	}
	s.mu.Lock()
	home := s.home
	s.mu.Unlock()
	// Right after a start Home shows the stored shelves.
	if home == nil {
		if home, err = s.stored(ctx, h, h.Now()); err != nil {
			return "", "", err
		}
	}
	for _, shelf := range home.Shelves {
		for _, it := range shelf.Items {
			for _, by := range creditsOf(it) {
				if by.ID == a.ArtistID && by.Name != "" && it.key().library == a.Library {
					return ArtistKey("", "", by.Name), by.Name, nil
				}
			}
		}
	}
	return "", "", errors.New("the source doesn't know this artist")
}

// creditsOf are the artists an item names.
func creditsOf(it Item) []source.ArtistRef {
	switch {
	case it.Track != nil:
		return append(slices.Clone(it.Track.Artists), source.ArtistRef{ID: it.Track.ArtistID, Name: it.Track.Artist})
	case it.Album != nil:
		return append(slices.Clone(it.Album.Artists), source.ArtistRef{ID: it.Album.ArtistID, Name: it.Album.Artist})
	}
	return nil
}

// choose stores a choice about an artist. It holds from here on; the shelves
// are filled up again in the background.
func (s *Service) choose(ctx context.Context, a Artist, change func(c *history.ArtistChoice, now int64)) error {
	h, err := s.store()
	if err != nil {
		return err
	}
	if err := s.load(ctx, h); err != nil {
		return err
	}
	key, name, err := s.name(ctx, h, a)
	if err != nil {
		return err
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	was, ok := s.choices[key]
	s.mu.Unlock()
	c := was
	if !ok {
		c = history.ArtistChoice{Key: key, Library: a.Library, ArtistID: a.ArtistID, Artist: name}
	}
	now := h.Now()
	change(&c, now.Unix())
	if c == was {
		return nil
	}
	s.mu.Lock()
	redraws := s.redraws
	s.mu.Unlock()
	var rows []history.Recommended
	against := c.HiddenAt > was.HiddenAt || c.LessAt > was.LessAt
	if against {
		if rows, err = s.recommended(ctx, h, dayCode(monday(today(now)))); err != nil {
			return err
		}
		rows = slices.DeleteFunc(rows, func(r history.Recommended) bool { return r.Day != dayCode(today(now)) && r.Shelf != ShelfWeekly })
	}
	if err := h.ChooseArtist(ctx, c); err != nil {
		return err
	}
	// A row left under an old key would be merged into this choice at the next
	// start, and undo it.
	for _, old := range s.unsaved[key] {
		if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: old}); err != nil {
			return err
		}
	}
	delete(s.unsaved, key)
	s.mu.Lock()
	s.choices[key] = c
	if against {
		// Only the last choice can be undone into the same shelves: later ones
		// changed them again.
		s.before = map[string][]history.Recommended{}
		if redraws == s.redraws {
			s.before[key] = rows
		}
	} else {
		s.restore = s.before[key]
		delete(s.before, key)
	}
	s.mu.Unlock()
	s.Changed(true)
	if (c.HiddenAt > 0) != (was.HiddenAt > 0) {
		s.publishBlocked()
	}
	return nil
}

// decide makes a choice that Undo can take back.
func decide(c *history.ArtistChoice, less, hidden int64) {
	c.LessBefore, c.HiddenBefore = c.LessAt, c.HiddenAt
	c.LessAt, c.HiddenAt = less, hidden
}

// Less has the artist suggested less often for half a year.
func (s *Service) Less(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, now int64) { decide(c, now, c.HiddenAt) })
}

// BlockArtist keeps the artist out of every suggestion and out of autoplay.
func (s *Service) BlockArtist(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, now int64) {
		hidden := c.HiddenAt
		if hidden == 0 {
			hidden = now
		}
		decide(c, c.LessAt, hidden)
	})
}

// UnblockArtist takes BlockArtist back.
func (s *Service) UnblockArtist(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, _ int64) { decide(c, c.LessAt, 0) })
}

// Undo takes the last choice about the artist back, and only that one.
func (s *Service) Undo(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, _ int64) { c.LessAt, c.HiddenAt = c.LessBefore, c.HiddenBefore })
}

// BlockedArtists are the blocked artists by name.
func (s *Service) BlockedArtists(ctx context.Context) ([]HiddenArtist, error) {
	h, err := s.store()
	if err != nil {
		return nil, err
	}
	if err := s.load(ctx, h); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []HiddenArtist{}
	for _, key := range sortedKeys(s.choices) {
		if c := s.choices[key]; c.HiddenAt > 0 {
			out = append(out, HiddenArtist{Artist{c.Library, c.ArtistID, c.Artist}, c.HiddenAt})
		}
	}
	return out, nil
}

// Home is what is prepared for now, without waiting for anything else.
func (s *Service) Home(ctx context.Context) (Home, error) {
	h, err := s.store()
	if err != nil {
		return Home{}, err
	}
	if err := s.load(ctx, h); err != nil {
		return Home{}, err
	}
	now := h.Now()
	s.mu.Lock()
	s.asked = true
	home, stale := s.home, s.homeSlot != slotName(now)
	pending := home == nil || stale || s.dirty || s.urgent || s.working
	s.wanted = s.wanted || pending
	// The song of last time would be gone again in a moment.
	reseed := s.reseed
	pending = pending || reseed
	s.promised = s.promised || pending
	s.mu.Unlock()
	if pending {
		s.poke()
	}
	if home == nil {
		if home, err = s.stored(ctx, h, now); err != nil {
			return Home{}, err
		}
	}
	out, err := s.shown(ctx, *home, now, pending)
	if reseed {
		out.Shelves = slices.DeleteFunc(out.Shelves, func(s Shelf) bool { return s.ID == ShelfBecause })
	}
	return out, err
}

// stored are today's shelves as an earlier run of the daemon left them.
func (s *Service) stored(ctx context.Context, h *history.Store, now time.Time) (*Home, error) {
	on := today(now)
	rows, err := s.recommended(ctx, h, dayCode(monday(on)))
	if err != nil {
		return nil, err
	}
	k := readKept(rows)
	home := &Home{Day: now.Format(time.DateOnly), Shelves: []Shelf{}}
	for _, p := range shelfPlans {
		at := on
		if p.fixed {
			at = monday(on)
		}
		shelf := k.at(partOf(p.id, now), at)
		// Songs from before the rules would be gone again in a moment.
		if p.id == ShelfDiscover && shelf.Rules < discoverRules {
			continue
		}
		if items := shelf.items(); len(items) >= p.least {
			home.Shelves = append(home.Shelves, Shelf{ID: p.id, Seed: shelf.Seed, Items: items})
		}
	}
	return home, nil
}

// shown leaves out what was chosen against or went away since the shelves
// were made.
func (s *Service) shown(ctx context.Context, home Home, now time.Time, pending bool) (Home, error) {
	barred := s.barred(today(now), now.Location())
	libs, err := s.cfg.Catalog.Libraries(ctx)
	if err != nil {
		return Home{}, err
	}
	s.mu.Lock()
	s.libraries = libs
	s.mu.Unlock()
	// Without a model yet, names alone tell artists apart.
	m := s.model.Load()
	if m == nil {
		m = &Model{}
	}
	gone := func(library string) bool { return library != "" && !slices.Contains(libs, library) }
	out := Home{Day: home.Day, Preparing: pending, Shelves: []Shelf{}}
	for _, shelf := range home.Shelves {
		if seed := shelf.Seed; seed != nil && gone(seed.Library) {
			continue
		}
		shelf.Items = slices.DeleteFunc(slices.Clone(shelf.Items), func(it Item) bool {
			k := it.key()
			return gone(k.library) || slices.ContainsFunc(m.artistsOf(it), barred) || slices.ContainsFunc(it.SeedArtists, barred) ||
				s.blockedItem(it) ||
				k.kind == kindPlaylist && s.cfg.Catalog.PlaylistGone(ctx, k.library, k.id)
		})
		if len(shelf.Items) > 0 {
			if i := slices.IndexFunc(shelfPlans, func(p shelfPlan) bool { return p.id == shelf.ID }); i >= 0 && shelfPlans[i].paged {
				shelf.First = shelfPlans[i].size
			}
			out.Shelves = append(out.Shelves, shelf)
		}
	}
	return out, nil
}

// blockedItem says whether an item is a blocked song.
func (s *Service) blockedItem(it Item) bool { return it.Track != nil && s.SongBlocked(it.Track.Ref()) }

// Autoplay is what auto-continue asks about its candidates.
type Autoplay struct {
	Hidden func(source.Track) bool
	Weigh  func(source.Track) float64
	Policy int
}

// Autoplay reads the history when nothing did yet today. Without one, blocked artists
// are still left out and every track weighs the same.
func (s *Service) Autoplay(ctx context.Context) Autoplay {
	h, err := s.store()
	if err == nil {
		err = s.load(ctx, h)
	}
	if err != nil {
		log.Warnf("recommendations: autoplay goes on without the blocks: %v", err)
	}
	m := s.model.Load()
	if err == nil && (m == nil || today(m.now) != today(h.Now())) {
		if err := s.Prepare(ctx); err != nil {
			// The failed build may have taken over a wish that Run has to see to.
			s.poke()
			if ctx.Err() == nil {
				log.Warnf("recommendations: %v", err)
			}
		}
		m = s.model.Load()
	}
	if m == nil {
		m = NewModel(Records{}, s.now())
	}
	s.mu.Lock()
	hidden := map[string]bool{}
	for key, c := range s.choices {
		hidden[key] = c.HiddenAt > 0
	}
	s.mu.Unlock()
	return Autoplay{
		Hidden: func(t source.Track) bool {
			return s.SongBlocked(t.Ref()) || slices.ContainsFunc(m.trackKeys(t), func(a string) bool { return hidden[a] })
		},
		Weigh:  m.Weigh,
		Policy: policyRanked,
	}
}
