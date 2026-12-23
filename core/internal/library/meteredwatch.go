package library

import (
	"context"
	"slices"
	"sync"
)

// MeteredWatch is the daemon's one watch of whether the connection is metered,
// shared by everything that holds downloads back. A nil watch is never metered.
type MeteredWatch struct {
	// known closes once the first answer is in, which may take seconds.
	known chan struct{}

	mu        sync.Mutex
	metered   bool
	changed   bool
	followers []meteredFollower
}

type meteredFollower struct {
	ctx      context.Context
	onChange func(bool)
}

// NewMeteredWatch watches with watch, which is WatchMetered outside tests,
// until ctx ends. It doesn't wait for the first answer.
func NewMeteredWatch(ctx context.Context, watch func(context.Context, func(bool)) bool) *MeteredWatch {
	w := &MeteredWatch{known: make(chan struct{})}
	go func() {
		defer close(w.known)
		first := watch(ctx, w.change)
		w.mu.Lock()
		defer w.mu.Unlock()
		// A change that came in already is newer than the first answer.
		if !w.changed {
			w.metered = first
		}
	}()
	return w
}

func (w *MeteredWatch) change(metered bool) {
	w.mu.Lock()
	w.metered, w.changed = metered, true
	w.followers = slices.DeleteFunc(w.followers, func(f meteredFollower) bool { return f.ctx.Err() != nil })
	followers := slices.Clone(w.followers)
	w.mu.Unlock()
	for _, f := range followers {
		f.onChange(metered)
	}
}

// Metered is what is known right now, without waiting.
func (w *MeteredWatch) Metered() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.metered
}

// Watch waits for the first answer, returns it and calls onChange on every
// change after, until ctx ends. It has the shape of WatchMetered.
func (w *MeteredWatch) Watch(ctx context.Context, onChange func(bool)) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	w.followers = append(w.followers, meteredFollower{ctx, onChange})
	w.mu.Unlock()
	select {
	case <-w.known:
		return w.Metered()
	case <-ctx.Done():
		return false
	}
}
