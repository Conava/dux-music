package library

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// emptyEvery is how often a server without its music is asked again, so that it
// is noticed soon when the music is back.
var emptyEvery = time.Minute

// watchEmpty checks an empty library again after emptyEvery, once at a time.
func (m *Manager) watchEmpty(id string) {
	run := m.catalog.Load()
	if run == nil {
		return
	}
	m.mu.Lock()
	waiting := m.emptied[id]
	m.emptied[id] = true
	m.mu.Unlock()
	if waiting {
		return
	}
	m.work.Go(func() { m.recheckEmpty(run.ctx, id) })
}

func (m *Manager) recheckEmpty(ctx context.Context, id string) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(emptyEvery):
	}
	m.mu.RLock()
	src := m.sources[id] // gone for a library that is switched off or removed
	// Asking after a refused sign-in would be one more failed one each time.
	ask := src != nil && m.reasonLocked(id).Code == ""
	m.mu.RUnlock()
	if ask {
		m.catalogCheck(id, src, true)
	}
	m.mu.Lock()
	delete(m.emptied, id)
	m.mu.Unlock()
	if e, ok := src.(source.Emptiable); ok && e.Empty() {
		m.watchEmpty(id)
	}
	m.PublishChanges(ctx)
}
