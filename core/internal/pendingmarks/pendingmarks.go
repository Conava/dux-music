// Package pendingmarks keeps favorites and ratings set on a server track
// while its server was unreachable, and sends them once it is back.
package pendingmarks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
)

const (
	FileName = "pending-marks.json"
	maxItems = 1000
	// maxTries drops a change its server keeps refusing, so one bad item
	// can't hold up the rest of its library forever.
	maxTries = 5
)

var (
	ErrFull = errors.New("too many favorite and rating changes are waiting for their servers")
	// ErrUnreachable from send keeps a change without counting a try.
	ErrUnreachable = errors.New("server unreachable")
)

// Change is the latest favorite, rating and dislike of one item; nil fields are
// unchanged.
type Change struct {
	Library  string `json:"library"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Favorite *bool  `json:"favorite,omitempty"`
	Rating   *int   `json:"rating,omitempty"`
	// Dislike has the account's dislike of the track brought in line with
	// what is blocked when the change is sent.
	Dislike bool `json:"dislike,omitempty"`
	// Paced marks what only catches up: FlushPaced sends it, and it takes no
	// room from what the user just changed.
	Paced bool `json:"paced,omitempty"`
	Tries int  `json:"tries,omitempty"`
	// seq tells a change made while a flush sent the older one.
	seq uint64
}

type key struct{ library, kind, id string }

func (c Change) key() key { return key{c.Library, c.Kind, c.ID} }

type Queue struct {
	path  string
	mu    sync.Mutex
	items map[key]Change
	seq   uint64
	// busy holds one token while a flush runs.
	busy chan struct{}
	// pacing is busy for FlushPaced, and Every the time between its sends.
	pacing chan struct{}
	Every  time.Duration
	// held are the items something is being sent for.
	held map[key]*hold
	// GaveUp, when set, is told a change dropped after too many refusals. Set
	// it before the first Flush.
	GaveUp func(Change)
}

// Open loads the queue; a file it can't read is set aside, not overwritten.
func Open(path string) *Queue {
	q := &Queue{path: path, items: map[key]Change{}, held: map[key]*hold{}, busy: make(chan struct{}, 1), pacing: make(chan struct{}, 1), Every: time.Second}
	data, err := os.ReadFile(path)
	if err != nil {
		return q
	}
	var saved struct {
		Version int      `json:"version"`
		Items   []Change `json:"items"`
	}
	if json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
		aside := atomicfile.Aside(path)
		if err := os.Rename(path, aside); err != nil {
			log.Warnf("%s is unreadable and couldn't be set aside: %v", filepath.Base(path), err)
		} else {
			log.Warnf("%s is unreadable; set aside as %s", filepath.Base(path), filepath.Base(aside))
		}
		return q
	}
	for _, c := range saved.Items {
		if c.Library == "" || c.ID == "" || !c.Paced && q.fullLocked() {
			continue
		}
		q.items[c.key()] = c
	}
	return q
}

func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Has says whether an item has a change waiting.
func (q *Queue) Has(library, kind, id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.items[key{library, kind, id}]
	return ok
}

type hold struct {
	sync.Mutex
	waiting int
}

// Hold makes everything else that sends for an item wait until release, so
// that what the server gets for it arrives in one order. Flush holds each item
// it sends.
func (q *Queue) Hold(library, kind, id string) (release func()) {
	k := key{library, kind, id}
	q.mu.Lock()
	h := q.held[k]
	if h == nil {
		h = &hold{}
		q.held[k] = h
	}
	h.waiting++
	q.mu.Unlock()
	h.Lock()
	return func() {
		h.Unlock()
		q.mu.Lock()
		defer q.mu.Unlock()
		if h.waiting--; h.waiting == 0 {
			delete(q.held, k)
		}
	}
}

// Sent drops a waiting favorite or rating that one sent directly has replaced.
// The caller holds the item.
func (q *Queue) Sent(library, kind, id string, favorite, rating bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	k := key{library, kind, id}
	cur, ok := q.items[k]
	if !ok {
		return
	}
	if favorite {
		cur.Favorite = nil
	}
	if rating {
		cur.Rating = nil
	}
	if cur.Favorite == nil && cur.Rating == nil && !cur.Dislike {
		delete(q.items, k)
	} else {
		q.items[k] = cur
	}
	q.saveLocked()
}

// Add merges a change into the item's pending one: the latest favorite and
// rating win.
func (q *Queue) Add(c Change) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.addLocked(c); err != nil {
		return err
	}
	q.saveLocked()
	return nil
}

// AddPaced queues what catches up. It is never full.
func (q *Queue) AddPaced(changes []Change) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, c := range changes {
		c.Paced = true
		_ = q.addLocked(c)
	}
	q.saveLocked()
}

func (q *Queue) fullLocked() bool {
	if len(q.items) < maxItems {
		return false
	}
	n := 0
	for _, c := range q.items {
		if !c.Paced {
			n++
		}
	}
	return n >= maxItems
}

func (q *Queue) addLocked(c Change) error {
	cur, ok := q.items[c.key()]
	if !c.Paced && (!ok || cur.Paced) && q.fullLocked() {
		return ErrFull
	}
	if !ok {
		cur = Change{Library: c.Library, Kind: c.Kind, ID: c.ID, Paced: c.Paced}
	}
	// What the user changes goes out at once.
	cur.Paced = cur.Paced && c.Paced
	if c.Favorite != nil {
		cur.Favorite = c.Favorite
	}
	cur.Dislike = cur.Dislike || c.Dislike
	if c.Rating != nil {
		cur.Rating = c.Rating
	}
	q.seq++
	cur.Tries, cur.seq = 0, q.seq
	q.items[c.key()] = cur
	return nil
}

// DropLibrary forgets a library's changes: they belong to an account it no
// longer signs in with.
func (q *Queue) DropLibrary(library string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for k := range q.items {
		if k.library == library {
			delete(q.items, k)
		}
	}
	q.saveLocked()
}

// Flush sends the changes of the libraries online says are available and
// drops those of libraries that no longer exist. online runs once the flush
// holds its turn, so a wait for a running flush can't leave it stale; nil
// means the libraries are unknown and nothing happens. A failure leaves the
// rest of that library for the next flush. send runs without the lock. A
// flush already running is waited for, until ctx ends, so the changes queued
// before the call are sent when it returns. What is paced is left out.
func (q *Queue) Flush(ctx context.Context, online func() map[string]bool, send func(context.Context, Change) error) {
	select {
	case q.busy <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-q.busy }()
	libs := online()
	if libs == nil {
		return
	}
	failed := map[string]bool{}
	for _, c := range q.due(libs, false) {
		if !failed[c.Library] && ctx.Err() == nil {
			failed[c.Library] = q.sendOne(ctx, c, send) != nil
		}
	}
	q.mu.Lock()
	q.saveLocked()
	q.mu.Unlock()
}

// FlushPaced sends the paced changes one by one, Every apart, and leaves a
// library alone after a failure. It returns at once while another one runs.
func (q *Queue) FlushPaced(ctx context.Context, online func() map[string]bool, send func(context.Context, Change) error) {
	select {
	case q.pacing <- struct{}{}:
	default:
		return
	}
	defer func() { <-q.pacing }()
	failed := map[string]bool{}
	for ctx.Err() == nil {
		libs := online()
		if libs == nil {
			return
		}
		var next *Change
		for _, c := range q.due(libs, true) {
			if !failed[c.Library] {
				next = &c
				break
			}
		}
		if next == nil {
			return
		}
		failed[next.Library] = q.sendOne(ctx, *next, send) != nil
		select {
		case <-ctx.Done():
		case <-time.After(q.Every):
		}
	}
}

// Paced says whether anything waits for FlushPaced.
func (q *Queue) Paced() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, c := range q.items {
		if c.Paced {
			return true
		}
	}
	return false
}

// due are the changes of one kind that can be sent; those of libraries that
// are gone are dropped.
func (q *Queue) due(libs map[string]bool, paced bool) []Change {
	q.mu.Lock()
	defer q.mu.Unlock()
	var todo []Change
	for k, c := range q.items {
		available, known := libs[c.Library]
		switch {
		case !known:
			delete(q.items, k)
		case available && c.Paced == paced:
			todo = append(todo, c)
		}
	}
	return todo
}

// sendOne sends what is queued for c's item now, and keeps or drops it.
func (q *Queue) sendOne(ctx context.Context, c Change, send func(context.Context, Change) error) error {
	release := q.Hold(c.Library, c.Kind, c.ID)
	q.mu.Lock()
	// As it is now: it may have been replaced or its account dropped.
	c, waiting := q.items[c.key()]
	q.mu.Unlock()
	if !waiting {
		release()
		return nil
	}
	err := send(ctx, c)
	var dropped bool
	q.mu.Lock()
	cur, ok := q.items[c.key()]
	switch {
	case !ok || cur.seq != c.seq:
		// Changed meanwhile: the newer change goes next time.
	case err == nil:
		delete(q.items, c.key())
	case errors.Is(err, ErrUnreachable):
	case cur.Tries+1 >= maxTries:
		log.Warnf("drop the %s change of %s %s after %d tries: %v", c.Kind, c.Library, c.ID, maxTries, err)
		delete(q.items, c.key())
		dropped = true
	default:
		cur.Tries++
		q.items[c.key()] = cur
	}
	if c.Paced {
		q.saveLocked()
	}
	q.mu.Unlock()
	release()
	if dropped && q.GaveUp != nil {
		q.GaveUp(c)
	}
	if err != nil {
		log.Infof("send the %s change of %s %s: %v", c.Kind, c.Library, c.ID, err)
	}
	return err
}

func (q *Queue) saveLocked() {
	if len(q.items) == 0 {
		if err := os.Remove(q.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf("remove the pending marks: %v", err)
		}
		return
	}
	items := make([]Change, 0, len(q.items))
	for _, c := range q.items {
		items = append(items, c)
	}
	data, err := json.Marshal(map[string]any{"version": 1, "items": items})
	if err == nil {
		err = atomicfile.WriteFile(q.path, data, 0o600)
	}
	if err != nil {
		log.Warnf("save the pending marks: %v", err)
	}
}
