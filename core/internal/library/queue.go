package library

import (
	"cmp"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// QueueLibrary is a library whose server keeps the play queue.
type QueueLibrary struct {
	ID, Name string
	Store    source.QueueStore
}

// QueueStores are the libraries to keep the play queue on: built, answering
// and with Sync play queue on.
func (m *Manager) QueueStores() []QueueLibrary {
	m.mu.RLock()
	built := make(map[string]source.Source, len(m.sources))
	for id, src := range m.sources {
		if !m.queueOff[id] && !m.down[id] && !m.refused[id] && !m.uncompared[id] {
			built[id] = src
		}
	}
	m.mu.RUnlock()
	var out []QueueLibrary
	for id, src := range built {
		store, ok := src.(source.QueueStore)
		if !ok || !slices.Contains(source.Capabilities(src), source.CapPlayQueue) {
			continue
		}
		out = append(out, QueueLibrary{ID: id, Name: src.Library().Name, Store: store})
	}
	slices.SortFunc(out, func(a, b QueueLibrary) int { return cmp.Compare(a.ID, b.ID) })
	return out
}
