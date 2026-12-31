package ytmusic

import (
	"context"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
)

const (
	aheadTimeout = 15 * time.Second
	aheadTTL     = 2 * time.Minute
	aheadEntries = 4
)

type aheadKey struct{ query, kind, cursor string }

type aheadEntry struct {
	done chan struct{}
	page source.CatalogPage
	err  error
	at   time.Time
}

// pageAhead holds the next page of a track search, read and checked while the
// reader looks at the current one.
type pageAhead struct {
	mu      sync.Mutex
	entries map[aheadKey]*aheadEntry
}

// CatalogSearchPage lists one page of a single kind. With hiding AI-generated
// music on, the next page of tracks is read and checked in the background, so
// paging finds it ready.
func (d *discovery) CatalogSearchPage(ctx context.Context, query, kind, cursor string) (source.CatalogPage, error) {
	if !d.hide.active() || kind != source.CatalogTracks {
		return d.catalogPage(ctx, query, kind, cursor, aifilter.Search)
	}
	key := aheadKey{source.Clean(query), kind, cursor}
	if e := d.ahead.take(key, d.now()); e != nil {
		select {
		case <-e.done:
			if e.err == nil {
				d.readAhead(e.page.Cursor, key)
				return e.page, nil
			}
		case <-ctx.Done():
			return source.CatalogPage{}, ctx.Err()
		}
	}
	page, err := d.catalogPage(ctx, query, kind, cursor, aifilter.Search)
	if err == nil {
		d.readAhead(page.Cursor, key)
	}
	return page, err
}

// readAhead starts reading the page after the one with the key, when there is one.
func (d *discovery) readAhead(next string, from aheadKey) {
	if next == "" || !d.hide.active() {
		return
	}
	key := aheadKey{from.query, from.kind, next}
	e := d.ahead.start(key, d.now())
	if e == nil {
		return
	}
	if !d.work.Go(func() {
		ctx, cancel := context.WithTimeout(d.work.Context(), aheadTimeout)
		defer cancel()
		e.page, e.err = d.catalogPage(ctx, key.query, key.kind, key.cursor, aifilter.Background)
		close(e.done)
	}) {
		e.err = errClosed
		close(e.done)
	}
}

// take removes and returns the entry for the key if it is still fresh.
func (p *pageAhead) take(key aheadKey, now time.Time) *aheadEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entries[key]
	delete(p.entries, key)
	if e == nil || now.Sub(e.at) > aheadTTL {
		return nil
	}
	return e
}

// start adds an entry for the key; nil when one is there already.
func (p *pageAhead) start(key aheadKey, now time.Time) *aheadEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = map[aheadKey]*aheadEntry{}
	}
	if _, ok := p.entries[key]; ok {
		return nil
	}
	for k, e := range p.entries {
		if now.Sub(e.at) > aheadTTL {
			delete(p.entries, k)
		}
	}
	for len(p.entries) >= aheadEntries {
		for k := range p.entries {
			delete(p.entries, k)
			break
		}
	}
	e := &aheadEntry{done: make(chan struct{}), at: now}
	p.entries[key] = e
	return e
}

func (p *pageAhead) clear() {
	p.mu.Lock()
	p.entries = nil
	p.mu.Unlock()
}
