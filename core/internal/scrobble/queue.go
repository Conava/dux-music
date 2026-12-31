package scrobble

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

// maxQueued bounds the offline queue; the oldest plays go first.
const maxQueued = 1000

// Listen is one play, with what the services need to identify it.
type Listen struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	// Credit is every artist joined for ListenBrainz; Artist is the primary
	// one, which is all Last.fm takes. Plays queued before this field have
	// only Artist.
	Credit   string    `json:"credit,omitempty"`
	Title    string    `json:"title"`
	Album    string    `json:"album,omitempty"`
	Duration float64   `json:"duration,omitempty"`
	PlayedAt time.Time `json:"playedAt"`
}

// pending is a play that couldn't be sent. Target is a service name, or
// targetLibrary for a play of a server track.
type pending struct {
	Target string `json:"target"`
	Listen
	// Loved is a heart set, not removed (targetHeart).
	Loved bool `json:"loved,omitempty"`
}

const targetLibrary = "library"

// route is what fails as one: an account, or one library's server.
func (p pending) route() string {
	if p.Target == targetLibrary {
		return targetLibrary + ":" + p.Library
	}
	return p.Target
}

// targetUnknown is a play whose library was down: it goes wherever that
// library's plays go once it is back.
const targetUnknown = "unknown"

// queue is the persisted list of plays waiting to be sent.
type queue struct {
	path  string
	mu    sync.Mutex
	items []pending
}

func openQueue(path string) *queue {
	q := &queue{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		return q
	}
	var saved struct {
		Version int       `json:"version"`
		Items   []pending `json:"items"`
	}
	if json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
		setAside(path)
		return q
	}
	q.items = saved.Items
	return q
}

// setAside keeps a file this version can't read next to it instead of
// overwriting it.
func setAside(path string) {
	aside := atomicfile.Aside(path)
	if err := os.Rename(path, aside); err != nil {
		log.Warnf("%s is unreadable and couldn't be set aside: %v", filepath.Base(path), err)
		return
	}
	log.Warnf("%s is unreadable; kept as %s", filepath.Base(path), filepath.Base(aside))
}

func (q *queue) add(p pending) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, p)
	if over := len(q.items) - maxQueued; over > 0 {
		q.items = q.items[over:]
	}
	q.saveLocked()
}

func (q *queue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

func (q *queue) snapshot() []pending {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]pending(nil), q.items...)
}

// count is how many wait for target.
func (q *queue) count(target string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, p := range q.items {
		if p.Target == target {
			n++
		}
	}
	return n
}

// drop removes every play waiting for target.
func (q *queue) drop(target string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.items)
	if q.items = slices.DeleteFunc(q.items, func(p pending) bool { return p.Target == target }); len(q.items) == n {
		return
	}
	q.saveLocked()
}

// has says that p is still waiting.
func (q *queue) has(p pending) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Contains(q.items, p)
}

// replace swaps every entry for what with returns for it.
func (q *queue) replace(with func(pending) []pending) {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := make([]pending, 0, len(q.items))
	for _, p := range q.items {
		next = append(next, with(p)...)
	}
	q.items = next[max(0, len(next)-maxQueued):]
	q.saveLocked()
}

// remove drops the given entries (compared by value) and saves.
func (q *queue) remove(done []pending) {
	if len(done) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	gone := map[pending]int{}
	for _, d := range done {
		gone[d]++
	}
	kept := q.items[:0]
	for _, it := range q.items {
		if gone[it] > 0 {
			gone[it]--
			continue
		}
		kept = append(kept, it)
	}
	q.items = kept
	q.saveLocked()
}

func (q *queue) saveLocked() {
	if len(q.items) == 0 {
		_ = os.Remove(q.path)
		return
	}
	data, err := json.Marshal(map[string]any{"version": 1, "items": q.items})
	if err == nil {
		err = atomicfile.WriteFile(q.path, data, 0o600)
	}
	if err != nil {
		log.Warnf("save the scrobble queue: %v", err)
	}
}
