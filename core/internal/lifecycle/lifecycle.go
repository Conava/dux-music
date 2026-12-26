// Package lifecycle ties an owner's background work to its Close: the work is
// cancelled and waited for, with a bound.
package lifecycle

import (
	"context"
	"sync"
	"time"
)

// Group is the background work of one owner. New makes one.
type Group struct {
	ctx    context.Context
	cancel context.CancelFunc
	// mu keeps Go from adding work once Close waits for it.
	mu   sync.Mutex
	work sync.WaitGroup
}

// New returns an open group.
func New() *Group { return Under(context.Background()) }

// Under returns a group that also ends with parent.
func Under(parent context.Context) *Group {
	g := &Group{}
	g.ctx, g.cancel = context.WithCancel(parent)
	return g
}

// Context ends when Close is called.
func (g *Group) Context() context.Context { return g.ctx }

// Go runs f in the background for Close to wait on, and reports false without
// running it once the group is closed.
func (g *Group) Go(f func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil {
		return false
	}
	g.work.Go(f)
	return true
}

// Join makes Close wait for work on the caller's own goroutine, which calls
// done when it ends. ok is false once the group is closed.
func (g *Group) Join() (done func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil {
		return nil, false
	}
	g.work.Add(1)
	return g.work.Done, true
}

// Wait waits for the work without ending it.
func (g *Group) Wait() { g.work.Wait() }

// Detach is for work that outlives the request which started it: the context
// keeps ctx's values but not its cancellation, and ends at Close. The caller
// calls cancel when the work is done.
func (g *Group) Detach(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if g.ctx.Err() != nil {
		cancel()
		return ctx, cancel
	}
	stop := context.AfterFunc(g.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// Cancel ends the work without waiting for it: for an owner that has its own
// waiters to release before Close.
func (g *Group) Cancel() {
	g.mu.Lock()
	g.cancel()
	g.mu.Unlock()
}

// Close cancels the work and waits for it, at most wait, since not all work
// stops when cancelled. It reports whether all of it ended.
func (g *Group) Close(wait time.Duration) bool {
	g.Cancel()
	done := make(chan struct{})
	go func() {
		g.work.Wait()
		close(done)
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}
