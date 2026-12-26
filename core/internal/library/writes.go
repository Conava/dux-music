package library

import (
	"context"
	"errors"
	"sync"
)

// ErrLibraryChanged ends a long job whose library changed where its writes go.
var ErrLibraryChanged = errors.New("the library changed")

type writeGuard struct {
	mu       sync.RWMutex
	ctx      context.Context
	cancel   context.CancelFunc
	changing int // under Manager.mu
}

// Writes holds a library as it is now for a job that writes to it for long.
type Writes struct{ g *writeGuard }

// Writes starts a job's hold on the library.
func (m *Manager) Writes(id string) Writes {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Writes{m.guardLocked(id)}
}

func (m *Manager) guardLocked(id string) *writeGuard {
	g := m.guards[id]
	if g == nil {
		g = &writeGuard{}
		g.ctx, g.cancel = context.WithCancel(m.ctx)
		m.guards[id] = g
	}
	return g
}

// Context ends when the library's account or Sync favorites changes, or it is
// turned off or removed.
func (w Writes) Context() context.Context { return w.g.ctx }

// Do runs one write, unless the library changed since Writes. A change waits
// for the write under way, whose context it cancels.
func (w Writes) Do(write func(ctx context.Context) error) error {
	w.g.mu.RLock()
	defer w.g.mu.RUnlock()
	if w.g.ctx.Err() != nil {
		return ErrLibraryChanged
	}
	return write(w.g.ctx)
}

// endWrites refuses the writes of every job holding the library; done is for
// when the change is in. Call it before anything of the change is stored.
func (m *Manager) endWrites(id string) (done func()) {
	m.mu.Lock()
	g := m.guardLocked(id)
	g.changing++
	m.mu.Unlock()
	g.cancel()
	g.mu.Lock()
	return func() {
		m.mu.Lock()
		g.changing--
		if g.changing == 0 {
			delete(m.guards, id)
		}
		m.mu.Unlock()
		g.mu.Unlock()
	}
}
