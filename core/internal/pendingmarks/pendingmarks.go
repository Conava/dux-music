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
	// Dislike sets or takes back the account's dislike of a blocked song.
	Dislike *bool `json:"dislike,omitempty"`
	Tries   int   `json:"tries,omitempty"`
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
	// sending is the change on its way out.
	sending key
	// GaveUp, when set, is told a change dropped after too many refusals. Set
	// it before the first Flush.
	GaveUp func(Change)
}

// Open loads the queue; a file it can't read is set aside, not overwritten.
func Open(path string) *Queue {
	q := &Queue{path: path, items: map[key]Change{}, busy: make(chan struct{}, 1)}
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
		if c.Library == "" || c.ID == "" || len(q.items) >= maxItems {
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

// Add merges a change into the item's pending one: the latest favorite, rating
// and dislike win, and a heart and a dislike exclude each other.
func (q *Queue) Add(c Change) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	cur, ok := q.items[c.key()]
	if !ok && len(q.items) >= maxItems {
		return ErrFull
	}
	if !ok {
		cur = Change{Library: c.Library, Kind: c.Kind, ID: c.ID}
	}
	if c.Favorite != nil {
		cur.Favorite = c.Favorite
		if *c.Favorite {
			cur.Dislike = nil
		}
	}
	if c.Dislike != nil {
		cur.Dislike = c.Dislike
		if *c.Dislike && cur.Favorite != nil && *cur.Favorite {
			cur.Favorite = new(false)
		}
	}
	if c.Rating != nil {
		cur.Rating = c.Rating
	}
	q.seq++
	cur.Tries, cur.seq = 0, q.seq
	q.items[c.key()] = cur
	q.saveLocked()
	return nil
}

// CancelDislike forgets a dislike that hasn't gone out. It is false when none
// waits or one is being sent, which only a later change can take back.
func (q *Queue) CancelDislike(library, id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	k := key{library, "track", id}
	cur, ok := q.items[k]
	if !ok || cur.Dislike == nil || !*cur.Dislike || q.sending == k {
		return false
	}
	cur.Dislike = nil
	if cur.Favorite == nil && cur.Rating == nil {
		delete(q.items, k)
	} else {
		q.items[k] = cur
	}
	q.saveLocked()
	return true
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
// before the call are sent when it returns.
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
	q.mu.Lock()
	var todo []Change
	for k, c := range q.items {
		available, known := libs[c.Library]
		switch {
		case !known:
			delete(q.items, k)
		case available:
			todo = append(todo, c)
		}
	}
	q.mu.Unlock()

	failed := map[string]bool{}
	for _, c := range todo {
		if failed[c.Library] || ctx.Err() != nil {
			continue
		}
		q.mu.Lock()
		// As it is now: a dislike may have been cancelled meanwhile.
		c, waiting := q.items[c.key()]
		if waiting {
			q.sending = c.key()
		}
		q.mu.Unlock()
		if !waiting {
			continue
		}
		err := send(ctx, c)
		var dropped bool
		q.mu.Lock()
		q.sending = key{}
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
		q.mu.Unlock()
		if dropped && q.GaveUp != nil {
			q.GaveUp(c)
		}
		if err != nil {
			failed[c.Library] = true
			log.Infof("send the %s change of %s %s: %v", c.Kind, c.Library, c.ID, err)
		}
	}
	q.mu.Lock()
	q.saveLocked()
	q.mu.Unlock()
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
