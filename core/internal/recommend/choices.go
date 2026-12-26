package recommend

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/source"
)

// Artist names an artist to choose about: by name, or by library and id.
type Artist struct {
	Library  string `json:"library"`
	ArtistID string `json:"artistId"`
	Artist   string `json:"artist"`
}

// HiddenArtist is one the user hid; Since is in unix seconds.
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
	all, err := h.ArtistChoices(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		s.loaded = true
		for _, c := range all {
			s.choices[c.Key] = c
		}
	}
	return nil
}

// barred are the hidden artists, and for the rest of the day those the user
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

// choose changes what is stored about an artist and the shelves with it.
func (s *Service) choose(ctx context.Context, a Artist, change func(c *history.ArtistChoice, now int64)) error {
	h, err := s.store()
	if err != nil {
		return err
	}
	if err := s.load(ctx, h); err != nil {
		return err
	}
	a.Artist = source.Clean(a.Artist)
	key := ArtistKey(a.Library, a.ArtistID, a.Artist)
	if m := s.model.Load(); m != nil && a.Artist == "" {
		key = m.key(a.Library, a.ArtistID, "")
		if st := m.artists[key]; st != nil {
			a.Artist = st.name
		}
	}
	if key == "" {
		return errors.New("an artist, or library and artistId, is required")
	}
	// A build under way would store shelves made before the choice.
	s.building.Lock()
	defer s.building.Unlock()
	s.mu.Lock()
	was, ok := s.choices[key]
	s.mu.Unlock()
	c := was
	if !ok {
		c = history.ArtistChoice{Key: key, Library: a.Library, ArtistID: a.ArtistID, Artist: a.Artist}
	}
	now := s.cfg.Now()
	change(&c, now.Unix())
	if c == was {
		return nil
	}
	if err := h.ChooseArtist(ctx, c); err != nil {
		return err
	}
	if err := s.setShelves(ctx, h, key, was, c, now); err != nil {
		return err
	}
	s.mu.Lock()
	if c.LessAt == 0 && c.HiddenAt == 0 {
		delete(s.choices, key)
	} else {
		s.choices[key] = c
	}
	s.mu.Unlock()
	s.Changed(true)
	s.cfg.Publish(Topic, map[string]any{"type": "artists"})
	return nil
}

// setShelves keeps the shelves as they stand before a choice against an
// artist, and puts them back when it is undone the same day.
func (s *Service) setShelves(ctx context.Context, h *history.Store, key string, was, c history.ArtistChoice, now time.Time) error {
	on := today(now)
	against := c.HiddenAt > was.HiddenAt || c.LessAt > was.LessAt
	if !against {
		s.mu.Lock()
		rows := s.before[key]
		delete(s.before, key)
		s.mu.Unlock()
		if len(rows) == 0 || rows[0].Day != dayCode(on) {
			return nil
		}
		return s.keepShelves(ctx, h, h.Generation(), rows, dayCode(on-keptDays))
	}
	rows, err := s.recommended(ctx, h, dayCode(monday(on)))
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(r history.Recommended) bool { return r.Day != dayCode(on) && r.Shelf != ShelfWeekly })
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the last choice can be undone into the same shelves: later ones
	// changed them again.
	s.before = map[string][]history.Recommended{key: rows}
	return nil
}

// Less has the artist suggested less often for half a year.
func (s *Service) Less(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, now int64) { c.LessAt = now })
}

// Hide keeps the artist out of every suggestion and out of autoplay.
func (s *Service) Hide(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, now int64) {
		if c.HiddenAt == 0 {
			c.HiddenAt = now
		}
	})
}

// Unhide takes Hide back.
func (s *Service) Unhide(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, _ int64) { c.HiddenAt = 0 })
}

// Undo takes the last choice about the artist back.
func (s *Service) Undo(ctx context.Context, a Artist) error {
	return s.choose(ctx, a, func(c *history.ArtistChoice, _ int64) {
		if c.HiddenAt > 0 && c.HiddenAt >= c.LessAt {
			c.HiddenAt = 0
			return
		}
		c.LessAt = 0
	})
}

// Hidden are the hidden artists by name.
func (s *Service) Hidden(ctx context.Context) ([]HiddenArtist, error) {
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
	now := s.cfg.Now()
	s.mu.Lock()
	s.asked = true
	home, stale := s.home, s.homeSlot != slotName(now)
	pending := home == nil || stale || s.urgent
	s.mu.Unlock()
	if pending {
		s.poke()
	}
	if home == nil {
		if home, err = s.stored(ctx, h, now); err != nil {
			return Home{}, err
		}
	}
	return s.shown(*home, now, pending), nil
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
		if items := shelf.items(); len(items) >= p.least {
			home.Shelves = append(home.Shelves, Shelf{ID: p.id, Seed: shelf.Seed, Items: items})
		}
	}
	return home, nil
}

// shown leaves out an artist chosen against since the shelves were made.
func (s *Service) shown(home Home, now time.Time, pending bool) Home {
	barred := s.barred(today(now), now.Location())
	// Without a model yet, names alone tell artists apart.
	m := s.model.Load()
	if m == nil {
		m = &Model{}
	}
	out := Home{Day: home.Day, Preparing: pending, Shelves: []Shelf{}}
	for _, shelf := range home.Shelves {
		shelf.Items = slices.DeleteFunc(slices.Clone(shelf.Items), func(it Item) bool { return slices.ContainsFunc(m.artistsOf(it), barred) })
		if len(shelf.Items) > 0 {
			out.Shelves = append(out.Shelves, shelf)
		}
	}
	return out
}

// Autoplay is what auto-continue asks about its candidates.
type Autoplay struct {
	Hidden func(source.Track) bool
	Weigh  func(source.Track) float64
	Policy int
}

// Autoplay reads the history when nothing did yet. Without one, hidden artists
// are still left out and every track weighs the same.
func (s *Service) Autoplay(ctx context.Context) Autoplay {
	m := s.model.Load()
	if m == nil {
		if h, err := s.store(); err == nil {
			_ = s.load(ctx, h)
		}
		if err := s.Prepare(ctx); err == nil {
			m = s.model.Load()
		}
	}
	if m == nil {
		m = NewModel(Records{}, s.cfg.Now())
	}
	s.mu.Lock()
	hidden := map[string]bool{}
	for key, c := range s.choices {
		hidden[key] = c.HiddenAt > 0
	}
	s.mu.Unlock()
	return Autoplay{
		Hidden: func(t source.Track) bool {
			return slices.ContainsFunc(m.trackKeys(t), func(a string) bool { return hidden[a] })
		},
		Weigh:  m.Weigh,
		Policy: policyRanked,
	}
}
