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

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

const (
	FileName = "pending-marks.json"
	maxItems = 1000
	// maxTries drops a change its server keeps refusing, so one bad item
	// can't hold up the rest of its library forever.
	maxTries = 5
	// refusalsInARow end a paced run for a library: it is likelier the server
	// than the items.
	refusalsInARow = 4
	// maxPause is the longest a refusing library is left alone, and countEvery
	// how often its refusals use up a try while it takes nothing.
	maxPause   = time.Hour
	countEvery = 24 * time.Hour
	// maxResends bounds how often one item is sent again because it changed
	// while it was on its way.
	maxResends = 5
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
	// seq tells a change made while a flush sent the older one, favSeq and
	// ratingSeq when those were last set.
	seq, favSeq, ratingSeq uint64
}

type key struct{ library, kind, id string }

func (c Change) key() key { return key{c.Library, c.Kind, c.ID} }

// stall is how many paced runs in a row a library's server refused, until when
// it is left alone, and when a refusal last used up a try.
type stall struct {
	runs           int
	until, counted time.Time
}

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
	// taken are the items something is being sent for.
	taken map[key]bool
	// Again is how long after a failure FlushPaced goes on by itself, and
	// again the timer that does.
	Again time.Duration
	again *time.Timer
	// stalls holds back libraries whose paced runs only met refusals, until one
	// takes a change or comes back.
	stalls map[string]stall
	// GaveUp, when set, is told a change dropped after too many refusals. Set
	// it before the first Flush.
	GaveUp func(Change)
	// Refused, when set, is told after a paced run how many favorites of a
	// library were dropped that way. Set it before the first Flush.
	Refused func(library string, n int)
}

// Open loads the queue; a file it can't read is set aside, not overwritten.
func Open(path string) *Queue {
	q := &Queue{path: path, items: map[key]Change{}, stalls: map[string]stall{}, taken: map[key]bool{}, busy: make(chan struct{}, 1), pacing: make(chan struct{}, 1), Every: time.Second, Again: 5 * time.Minute}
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

// Take claims an item for one request to its server, so that what the server
// gets for it arrives in one order. ok is false while another request is on its
// way: queue the change instead, and it goes right after.
func (q *Queue) Take(library, kind, id string) (release func(), ok bool) {
	k := key{library, kind, id}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.taken[k] {
		return nil, false
	}
	q.taken[k] = true
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		delete(q.taken, k)
	}, true
}

// Taken says whether a request for an item is on its way.
func (q *Queue) Taken(library, kind, id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.taken[key{library, kind, id}]
}

// Seq counts the changes queued so far.
func (q *Queue) Seq() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.seq
}

// Newer says whether a favorite or a rating was queued for an item after since.
func (q *Queue) Newer(library, kind, id string, since uint64) (favorite, rating bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.items[key{library, kind, id}]
	return c.Favorite != nil && c.favSeq > since, c.Rating != nil && c.ratingSeq > since
}

// Sent drops a favorite or rating queued up to since, which one sent directly
// has replaced.
func (q *Queue) Sent(library, kind, id string, favorite, rating bool, since uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.stalls, library)
	k := key{library, kind, id}
	cur, ok := q.items[k]
	if !ok {
		return
	}
	if favorite && cur.favSeq <= since {
		cur.Favorite = nil
	}
	if rating && cur.ratingSeq <= since {
		cur.Rating = nil
	}
	if cur.Favorite == nil && cur.Rating == nil && !cur.Dislike {
		delete(q.items, k)
	} else {
		q.items[k] = cur
	}
	_ = q.saveLocked()
}

// Add merges a change into the item's pending one: the latest favorite and
// rating win.
func (q *Queue) Add(c Change) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.addLocked(c); err != nil {
		return err
	}
	_ = q.saveLocked()
	return nil
}

// AddPaced queues what catches up. It is never full. An error says the changes
// wouldn't survive a restart.
func (q *Queue) AddPaced(changes []Change) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, c := range changes {
		c.Paced = true
		_ = q.addLocked(c)
	}
	return q.saveLocked()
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
	q.seq++
	if c.Favorite != nil {
		cur.Favorite, cur.favSeq = c.Favorite, q.seq
	}
	cur.Dislike = cur.Dislike || c.Dislike
	if c.Rating != nil {
		cur.Rating, cur.ratingSeq = c.Rating, q.seq
	}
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
	_ = q.saveLocked()
}

// Flush sends the changes of the libraries online says are available and
// drops those of libraries that no longer exist. online runs once the flush
// holds its turn, so a wait for a running flush can't leave it stale; nil
// means the libraries are unknown and nothing happens. A failure leaves the
// rest of that library for the next flush. send runs without the lock. A
// flush already running is waited for, until ctx ends, so the changes queued
// before the call are sent when it returns, except for items someone else is
// sending for. What is paced is left out.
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
	_ = q.saveLocked()
	q.mu.Unlock()
}

// FlushPaced sends the paced changes one by one, Every apart, each once a run,
// and leaves a library alone once it is unreachable or limiting requests, or
// has refused several in a row. One that only refuses is left alone longer
// each time.
// While anything paced is left, it runs again by itself after Again. It returns
// at once while another one runs.
func (q *Queue) FlushPaced(ctx context.Context, online func() map[string]bool, send func(context.Context, Change) error) {
	select {
	case q.pacing <- struct{}{}:
	default:
		return
	}
	defer func() { <-q.pacing }()
	defer q.later(ctx, online, send)
	failed, tried := map[string]bool{}, map[key]bool{}
	refused := map[string]int{}
	inARow, sent := map[string]int{}, map[string]bool{}
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for library, n := range inARow {
			if n >= refusalsInARow || n > 0 && !sent[library] {
				st := q.stalls[library]
				if st.runs == 0 || time.Since(st.counted) >= countEvery {
					st.counted = time.Now()
				}
				// The first time, the run that comes by itself is pause enough.
				if st.runs > 0 {
					st.until = time.Now().Add(min(q.Again<<min(st.runs, 8), maxPause))
				}
				st.runs++
				q.stalls[library] = st
			}
		}
	}()
	defer func() {
		for library, n := range refused {
			if q.Refused != nil {
				q.Refused(library, n)
			}
		}
	}()
	for ctx.Err() == nil {
		libs := online()
		if libs == nil {
			return
		}
		var next *Change
		for _, c := range q.due(libs, true) {
			if !failed[c.Library] && !tried[c.key()] && !q.stalled(c.Library) {
				next = &c
				break
			}
		}
		if next == nil {
			return
		}
		tried[next.key()] = true
		err := q.sendOne(ctx, *next, send)
		failed[next.Library] = errors.Is(err, ErrUnreachable)
		switch {
		case err == nil:
			inARow[next.Library], sent[next.Library] = 0, true
		case !failed[next.Library]:
			inARow[next.Library]++
			failed[next.Library] = inARow[next.Library] >= refusalsInARow
		}
		if err != nil && !errors.Is(err, ErrUnreachable) && next.Favorite != nil && !q.Has(next.Library, next.Kind, next.ID) {
			refused[next.Library]++
		}
		select {
		case <-ctx.Done():
		case <-time.After(q.Every):
		}
	}
}

func (q *Queue) stalled(library string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return time.Now().Before(q.stalls[library].until)
}

// later arranges the next run while something paced is left.
func (q *Queue) later(ctx context.Context, online func() map[string]bool, send func(context.Context, Change) error) {
	left := q.Paced()
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.again != nil {
		q.again.Stop()
		q.again = nil
	}
	if left && ctx.Err() == nil {
		q.again = time.AfterFunc(q.Again, func() {
			if ctx.Err() == nil {
				q.FlushPaced(ctx, online, send)
			}
		})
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
		if !available {
			// Back again, it starts afresh.
			delete(q.stalls, c.Library)
		}
		switch {
		case !known:
			delete(q.items, k)
		case available && c.Paced == paced:
			todo = append(todo, c)
		}
	}
	return todo
}

// sendOne sends what is queued for c's item now, and keeps or drops it. What
// changes while it is on its way goes right after.
func (q *Queue) sendOne(ctx context.Context, c Change, send func(context.Context, Change) error) error {
	if _, ok := q.Take(c.Library, c.Kind, c.ID); !ok {
		// Whoever has it sends what waits once it is done.
		return nil
	}
	var err error
	for sends := 1; ; sends++ {
		q.mu.Lock()
		// As it is now: it may have been replaced or its account dropped.
		now, waiting := q.items[c.key()]
		if !waiting {
			delete(q.taken, c.key())
		}
		q.mu.Unlock()
		if !waiting {
			return err
		}
		err = send(ctx, now)
		var dropped, changed bool
		q.mu.Lock()
		cur, ok := q.items[c.key()]
		switch {
		case !ok:
		case cur.seq != now.seq:
			changed = true
		case err == nil:
			delete(q.items, c.key())
			delete(q.stalls, now.Library)
		case errors.Is(err, ErrUnreachable) || q.free(now.Library):
		case cur.Tries+1 >= maxTries:
			log.Warnf("drop the %s change of %s %s after %d tries: %v", now.Kind, now.Library, now.ID, maxTries, err)
			delete(q.items, c.key())
			dropped = true
		default:
			cur.Tries++
			q.items[c.key()] = cur
		}
		if now.Paced {
			_ = q.saveLocked()
		}
		again := changed && sends < maxResends && !errors.Is(err, ErrUnreachable) && ctx.Err() == nil
		if !again {
			// In one step with the look at the queue, so nothing queued
			// meanwhile is left behind.
			delete(q.taken, c.key())
		}
		q.mu.Unlock()
		if dropped && q.GaveUp != nil {
			q.GaveUp(now)
		}
		if err != nil {
			log.Infof("send the %s change of %s %s: %v", now.Kind, now.Library, now.ID, err)
		}
		if !again {
			return err
		}
	}
}

// free says a refusal uses up no try: the library took nothing since the last
// one that did, less than countEvery ago.
func (q *Queue) free(library string) bool {
	st := q.stalls[library]
	return st.runs > 0 && time.Since(st.counted) < countEvery
}

// saveLocked writes the queue and logs a failure.
func (q *Queue) saveLocked() error {
	if len(q.items) == 0 {
		err := os.Remove(q.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			log.Warnf("remove the pending marks: %v", err)
		}
		return err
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
	return err
}
