package library

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// SetRescan sets what runs a scan the manager asks for itself; the default
// scans without reporting. The daemon sets one that publishes the scan events.
func (m *Manager) SetRescan(f func(id string)) { m.rescan.Store(&f) }

// indexMoved says whether the library's index config changed since a scan
// that started at generation gen chose its source.
func (m *Manager) indexMoved(id string, gen int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.indexGen[id] != gen
}

// kick scans a library in the background, unless a scan runs (its end asks
// again if the config moved) or the library has no source. A second kick that
// finds the first one scanning is refused by the scan itself.
func (m *Manager) kick(id string) {
	m.mu.RLock()
	busy := m.scanning[id]
	src := m.sources[id]
	m.mu.RUnlock()
	if busy || src == nil || !scannable(src) {
		return
	}
	m.work.Go(func() {
		if run := m.rescan.Load(); run != nil {
			(*run)(id)
			return
		}
		_, _ = m.Scan(m.ctx, id, nil)
	})
}

// IndexOutdated says whether a turned-on library's index follows its config
// but wasn't scanned since the config changed (or never): its last scan is 0.
func (m *Manager) IndexOutdated(ctx context.Context, id string) bool {
	src, err := m.Get(id)
	if err != nil {
		return false
	}
	if _, ok := src.(source.IndexConfig); !ok {
		return false
	}
	_, last, err := m.store.CatalogState(ctx, id)
	return err == nil && last == 0
}
