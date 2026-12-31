package library

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// ErrScanning refuses a scan of a library that is already scanning.
var ErrScanning = errors.New("already scanning")

// CanScan says why a library can't be scanned or synced; nil when it can.
func (m *Manager) CanScan(id string) error {
	src, err := m.Get(id)
	if err != nil {
		return err
	}
	if !scannable(src) {
		return fmt.Errorf("source %s does not support scanning", id)
	}
	return nil
}

// Answers says whether the server of a library answers at all.
func (m *Manager) Answers(ctx context.Context, id string) bool {
	src, err := m.get(id)
	if err != nil {
		return false
	}
	p, ok := src.(source.Pinger)
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, source.ProbeTimeout)
	defer cancel()
	_, err = p.Ping(ctx)
	return err == nil
}

// TurnIn is how long a call of Turn would wait.
func (m *Manager) TurnIn(id string) time.Duration {
	if !m.Gated(id) {
		return 0
	}
	return m.Pacer(id).In()
}

// NeverSyncs says whether a working remote library has nothing to sync, so that
// no sync ever brings news of it. It waits for a library that is being opened,
// and leaves a broken one alone.
func (m *Manager) NeverSyncs(id string) bool {
	m.await(m.ctx, id)
	src, err := m.get(id)
	if err != nil {
		return false
	}
	_, remote := src.(source.Pinger)
	return remote && !scannable(src)
}

// rebuiltUnder says that a folder scan's source was replaced by another one. A
// catalog walk is stopped on purpose, so it doesn't count.
func (m *Manager) rebuiltUnder(id string, src source.Source) bool {
	if _, walk := src.(source.CatalogSync); walk {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	cur, ok := m.sources[id]
	return ok && cur != src
}

func scannable(src source.Source) bool {
	_, scanner := src.(source.Scanner)
	_, catalog := src.(source.CatalogSync)
	return scanner || catalog
}

// Scan rescans a library or reads its server's catalog; a second scan of the
// same library is refused while one runs.
func (m *Manager) Scan(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncAsked, ClearPending{}, progress)
}

// ScanConfirmed is Scan after the user confirmed what a *ClearPending said:
// a server that lists no tracks, or far fewer, empties the app's copy, as far
// as told. If the server lists less by now, it returns the new *ClearPending.
func (m *Manager) ScanConfirmed(ctx context.Context, id string, told ClearPending, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncConfirmed, told, progress)
}

// Sync is Scan when nobody asked for it: a server that lists under half of
// what is stored keeps its rows, since nobody is there to judge the list.
func (m *Manager) Sync(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncAuto, ClearPending{}, progress)
}

func (m *Manager) scan(ctx context.Context, id string, mode scanMode, told ClearPending, progress func(done, total int)) (stats source.ScanStats, err error) {
	src, err := m.Get(id)
	if err != nil {
		return source.ScanStats{}, err
	}
	if !scannable(src) {
		return source.ScanStats{}, fmt.Errorf("source %s can't be scanned", id)
	}
	// Callers run scans on their own goroutines; Close still cancels and waits for them.
	done, open := m.work.Join()
	if !open {
		return source.ScanStats{}, fmt.Errorf("source %s: sources are closing", id)
	}
	defer done()
	caller := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.ctx, cancel)()
	if err := m.settle(ctx, id); err != nil {
		return source.ScanStats{}, err
	}
	m.mu.Lock()
	if m.scanning[id] {
		m.mu.Unlock()
		return source.ScanStats{}, fmt.Errorf("source %s: %w", id, ErrScanning)
	}
	if _, changing := m.forgetting[id]; changing {
		m.mu.Unlock()
		return source.ScanStats{}, fmt.Errorf("source %s: %w", id, errAccountChanging)
	}
	// An update may have rebuilt the library since Get.
	if cur, ok := m.sources[id]; ok {
		src = cur
	}
	m.scanning[id] = true
	gen := m.indexGen[id]
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.scanning, id)
		m.mu.Unlock()
		// The config moved while this scan read the old one, failed or not.
		// A plain failure doesn't, so it doesn't loop.
		if m.indexMoved(id, gen) {
			_ = m.store.ClearScanned(context.WithoutCancel(ctx), id)
			m.kick(id)
		} else if err != nil && caller.Err() == nil && m.rebuiltUnder(id, src) {
			// A rename or retry closed the source and cut the scan off.
			m.kick(id)
		}
	}()
	// Deferred last, so it compares before the next scan can start.
	changes := m.watchChanges(ctx, id)
	defer func() {
		if err == nil {
			changes(ctx, src, &stats)
		}
	}()
	if cs, ok := src.(source.CatalogSync); ok {
		stats, err := m.runWalk(ctx, id, src, cs, mode, told, progress)
		switch {
		case errors.Is(err, source.ErrSignInRefused):
			// The ping makes it a refused library, which nothing asks again.
			m.retry(ctx, id)
		case err != nil && testFailure(err).Code == CodeServerUnreachable:
			// The ping marks it down, so it shows as unreachable with Try again.
			m.retry(ctx, id)
			m.mu.RLock()
			down := m.down[id]
			m.mu.RUnlock()
			if down {
				err = fmt.Errorf("%w: %w", unreachable, err)
			}
		}
		return stats, err
	}
	stats, err = src.(source.Scanner).Scan(ctx, progress)
	if err == nil && !m.indexMoved(id, gen) {
		err = m.store.SetScanned(ctx, id)
	}
	return stats, err
}
