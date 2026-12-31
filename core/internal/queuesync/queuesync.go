// Package queuesync keeps the play queue on the servers that can hold one, and
// offers the queue another device left there.
package queuesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// A change is saved once it has settled; a playing queue is saved again
	// for its position.
	settleWait = 3 * time.Second
	saveEvery  = 30 * time.Second
	// jump is a position change that counts as one, such as a seek while
	// paused.
	jump = 2 * time.Second
	// A queue saved this long before this device last played is older than
	// what played here; the slack covers clocks that differ.
	clockSlack = 5 * time.Minute
	// callTimeout bounds one call to a server.
	callTimeout = 15 * time.Second
)

// Player plays a queue that was taken over.
type Player interface {
	PlayFrom(ctx context.Context, tracks []source.Track, start int, position float64, origin player.Origin) error
}

// Config wires a Sync.
type Config struct {
	Player    Player
	Libraries func() []library.QueueLibrary
	// Path remembers what this device saved.
	Path string
	// Metered says the connection costs by the byte, nil for never.
	Metered func() bool
}

// Offer is a queue another device left on a server.
type Offer struct {
	Library     string       `json:"library"`
	LibraryName string       `json:"libraryName"`
	Track       source.Track `json:"track"`
	Index       int          `json:"index"`
	Count       int          `json:"count"`
	Position    float64      `json:"position"`
}

// mark is where this device left a server's queue.
type mark struct {
	Track    string `json:"track"`
	Position int64  `json:"positionMs"`
}

func (m mark) holds(q source.SavedQueue) bool {
	d := q.Position - time.Duration(m.Position)*time.Millisecond
	return q.Tracks[q.Current].ID == m.Track && d > -time.Second && d < time.Second
}

type memory struct {
	Saved map[string]mark `json:"saved"`
	// Tried is what the last save without an answer sent, which the server may
	// hold all the same.
	Tried map[string]mark `json:"tried,omitempty"`
	// Played is when music last played here.
	Played time.Time `json:"played"`
}

// Sync follows the player and saves its queue. Nothing is saved before
// something played, so a queue restored at start replaces no server's.
type Sync struct {
	cfg           Config
	settle, every time.Duration
	wake          chan struct{}
	// saving runs one save at a time; a channel, so a waiter can give up.
	saving chan struct{}
	// failed holds the libraries whose last save failed, to log it once.
	failed map[string]bool

	mu     sync.Mutex
	memory memory
	items  []player.Item
	index  int
	track  *source.Ref
	state  player.State
	// pos was true at posAt and moves on while playing.
	pos   time.Duration
	posAt time.Time
	speed float64
	armed bool
	// due is when to save, zero for never; saved says when a save was last
	// tried.
	due, saved time.Time
}

// New reads what was saved before; it does no network I/O.
func New(cfg Config) *Sync {
	s := &Sync{cfg: cfg, settle: settleWait, every: saveEvery, wake: make(chan struct{}, 1), speed: 1,
		saving: make(chan struct{}, 1), failed: map[string]bool{}}
	data, err := os.ReadFile(cfg.Path)
	if err == nil {
		err = json.Unmarshal(data, &s.memory)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warnf("play queue sync: can't read what was saved: %s", logtext.Clean(err.Error()))
	}
	if s.memory.Saved == nil {
		s.memory.Saved = map[string]mark{}
	}
	if s.memory.Tried == nil {
		s.memory.Tried = map[string]mark{}
	}
	return s
}

// position is the playback position now; callers hold mu.
func (s *Sync) position() time.Duration {
	if s.state != player.StatePlaying {
		return s.pos
	}
	return s.pos + time.Duration(float64(time.Since(s.posAt))*s.speed)
}

// changed schedules a save; callers hold mu.
func (s *Sync) changed() {
	if !s.armed {
		return
	}
	if at := time.Now().Add(s.settle); s.due.IsZero() || at.Before(s.due) {
		s.due = at
		s.nudge()
	}
}

func (s *Sync) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Queue takes the player's queue events.
func (s *Sync) Queue(q player.QueueSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	same := slices.EqualFunc(s.items, q.Items, func(a, b player.Item) bool { return a.Track.Ref() == b.Track.Ref() })
	s.items, s.index = q.Items, q.Index
	if !same {
		s.changed()
	}
}

// Status takes the player's status events.
func (s *Sync) Status(st player.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var track *source.Ref
	if st.Track != nil {
		ref := st.Track.Ref()
		track = &ref
	}
	moved := (track == nil) != (s.track == nil) || track != nil && *track != *s.track || st.Index != s.index
	was := s.state
	at := time.Duration(st.Position * float64(time.Second))
	here := s.position()
	drift := at - here
	// A stopped player may report no place in the track: the last one stands.
	if st.State == player.StateStopped && at == 0 && !moved {
		at, drift = here, 0
	}
	s.state, s.track, s.index = st.State, track, st.Index
	s.pos, s.posAt = at, time.Now()
	if st.Speed > 0 {
		s.speed = st.Speed
	}
	if st.State == player.StatePlaying && track != nil && !s.armed {
		s.armed, moved = true, true
		s.memory.Played = time.Now()
	}
	if moved || was != st.State || drift > jump || drift < -jump {
		s.changed()
	}
}

// Position takes the player's position events, which is all a seek sends.
func (s *Sync) Position(p player.Position) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := time.Duration(p.Position * float64(time.Second))
	if s.state == player.StateStopped && at == 0 {
		return
	}
	drift := at - s.position()
	s.pos, s.posAt = at, time.Now()
	if p.Speed > 0 {
		s.speed = p.Speed
	}
	if drift > jump || drift < -jump {
		s.changed()
	}
}

// Close saves what is waiting, or where a playing queue got to, and remembers
// when music last played here.
func (s *Sync) Close(ctx context.Context) {
	s.mu.Lock()
	if s.armed && s.state == player.StatePlaying {
		s.due = time.Now()
	}
	s.mu.Unlock()
	s.Flush(ctx)
	s.mu.Lock()
	armed := s.armed
	s.mu.Unlock()
	if armed {
		s.write()
	}
}

// Run saves when a change has settled, and a playing queue now and then, until
// ctx ends.
func (s *Sync) Run(ctx context.Context) {
	for {
		s.mu.Lock()
		due := s.due
		// Only for the position, which isn't worth metered data.
		if due.IsZero() && s.armed && s.state == player.StatePlaying && (s.cfg.Metered == nil || !s.cfg.Metered()) {
			due = s.saved.Add(s.every)
		}
		s.mu.Unlock()
		var timer <-chan time.Time
		if !due.IsZero() {
			timer = time.After(time.Until(due))
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer:
			s.mu.Lock()
			// the position moves on by itself
			if s.state == player.StatePlaying {
				s.due = time.Now()
			}
			s.mu.Unlock()
			s.Flush(ctx)
		}
	}
}

// Flush saves now what is waiting to be saved.
func (s *Sync) Flush(ctx context.Context) {
	select {
	case s.saving <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-s.saving }()
	s.mu.Lock()
	if s.due.IsZero() {
		s.mu.Unlock()
		return
	}
	s.due, s.saved = time.Time{}, time.Now()
	track, position := s.track, s.position()
	if track == nil {
		s.mu.Unlock()
		return
	}
	var ids []string
	current := -1
	for i, it := range s.items {
		if it.Track.Library != track.Library {
			continue
		}
		if it.Track.ID == track.ID && (current < 0 || i <= s.index) {
			current = len(ids)
		}
		ids = append(ids, it.Track.ID)
	}
	s.memory.Played = time.Now()
	s.mu.Unlock()
	lib, ok := s.library(track.Library)
	if !ok || current < 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	sent := mark{track.ID, position.Milliseconds()}
	s.mu.Lock()
	s.memory.Tried[lib.ID] = sent
	s.mu.Unlock()
	// Before the call, which a quit may cut off after the server took it.
	s.write()
	err := lib.Store.SaveQueue(ctx, ids, current, position)
	s.mu.Lock()
	logged := s.failed[lib.ID]
	s.failed[lib.ID] = err != nil
	s.mu.Unlock()
	if err != nil {
		if !logged {
			log.Infof("save the play queue to %s: %s", lib.Name, logtext.Clean(err.Error()))
		}
		return
	}
	s.remember(lib.ID, sent)
}

func (s *Sync) library(id string) (library.QueueLibrary, bool) {
	for _, lib := range s.cfg.Libraries() {
		if lib.ID == id {
			return lib, true
		}
	}
	return library.QueueLibrary{}, false
}

func (s *Sync) remember(id string, m mark) {
	// A library removed during the call stays forgotten.
	if _, ok := s.library(id); !ok {
		return
	}
	s.mu.Lock()
	s.memory.Saved[id] = m
	delete(s.memory.Tried, id)
	s.mu.Unlock()
	s.write()
}

func (s *Sync) write() {
	s.mu.Lock()
	data, err := json.Marshal(s.memory)
	s.mu.Unlock()
	if err == nil {
		err = atomicfile.WriteFile(s.cfg.Path, data, 0o600)
	}
	if err != nil {
		log.Warnf("play queue sync: can't remember what was saved: %s", logtext.Clean(err.Error()))
	}
}

func (s *Sync) read(ctx context.Context, lib library.QueueLibrary) (source.SavedQueue, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	q, err := lib.Store.SavedQueue(ctx)
	if err == nil && (q.Current < 0 || q.Current >= len(q.Tracks)) {
		q = source.SavedQueue{}
	}
	return q, err
}

// Offer is the newest queue on a server that another device left there, nil
// for none.
func (s *Sync) Offer(ctx context.Context) (*Offer, error) {
	var out *Offer
	var newest time.Time
	for _, lib := range s.cfg.Libraries() {
		q, err := s.read(ctx, lib)
		if err != nil {
			log.Infof("read the play queue of %s: %s", lib.Name, logtext.Clean(err.Error()))
			continue
		}
		if len(q.Tracks) == 0 {
			continue
		}
		s.mu.Lock()
		saved, known := s.memory.Saved[lib.ID]
		tried, sent := s.memory.Tried[lib.ID]
		played := s.memory.Played
		s.mu.Unlock()
		if known && saved.holds(q) || sent && tried.holds(q) || !q.Changed.IsZero() && q.Changed.Before(played.Add(-clockSlack)) {
			continue
		}
		if out != nil && !q.Changed.After(newest) {
			continue
		}
		newest = q.Changed
		out = &Offer{Library: lib.ID, LibraryName: lib.Name, Track: q.Tracks[q.Current], Index: q.Current,
			Count: len(q.Tracks), Position: q.Position.Seconds()}
	}
	return out, ctx.Err()
}

// Take replaces the queue with the one saved on the library's server and goes
// on where it stood.
func (s *Sync) Take(ctx context.Context, id string) error {
	lib, ok := s.library(id)
	if !ok {
		return errors.New("this source keeps no play queue")
	}
	q, err := s.read(ctx, lib)
	if err != nil {
		return err
	}
	if len(q.Tracks) == 0 {
		return errors.New("no queue is saved on the server")
	}
	if err := s.cfg.Player.PlayFrom(ctx, q.Tracks, q.Current, q.Position.Seconds(), player.Origin{}); err != nil {
		return err
	}
	s.remember(lib.ID, mark{q.Tracks[q.Current].ID, q.Position.Milliseconds()})
	return nil
}

// Forget drops what is remembered of a removed library.
func (s *Sync) Forget(id string) {
	s.mu.Lock()
	delete(s.memory.Saved, id)
	delete(s.memory.Tried, id)
	delete(s.failed, id)
	s.mu.Unlock()
	s.write()
}
