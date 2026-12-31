package library

import (
	"context"
	"maps"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// expectedItem names an item Expect holds the facts of.
type expectedItem struct{ lib, kind, id string }

// Expect holds what a job knows of items it is about to heart. MarkChanged
// writes an item's index row from it once the heart went through, instead of
// asking the server for each. forget drops what is left.
func (m *Manager) Expect(lib string, items source.SearchResult) (forget func()) {
	rows := map[expectedItem]source.SearchResult{}
	for _, t := range items.Tracks {
		rows[expectedItem{lib, source.ItemTrack, t.ID}] = source.SearchResult{Tracks: []source.Track{t}}
	}
	for _, a := range items.Albums {
		rows[expectedItem{lib, source.ItemAlbum, a.ID}] = source.SearchResult{Albums: []source.Album{a}}
	}
	for _, a := range items.Artists {
		rows[expectedItem{lib, source.ItemArtist, a.ID}] = source.SearchResult{Artists: []source.Artist{a}}
	}
	m.expectedMu.Lock()
	defer m.expectedMu.Unlock()
	if m.expected == nil {
		m.expected = map[expectedItem]source.SearchResult{}
	}
	maps.Copy(m.expected, rows)
	return func() {
		m.expectedMu.Lock()
		defer m.expectedMu.Unlock()
		for k := range rows {
			delete(m.expected, k)
		}
	}
}

// addExpected writes the row of a hearted item Expect holds, and says whether
// it held one. A row already there stays as it is.
func (m *Manager) addExpected(ctx context.Context, lib, kind, id string) bool {
	m.expectedMu.Lock()
	items, ok := m.expected[expectedItem{lib, kind, id}]
	m.expectedMu.Unlock()
	if !ok || m.indexed(ctx, lib, kind, id) {
		return ok
	}
	// With sync off the service hasn't saved an album, so it isn't listed.
	listed := m.SyncFavorites(lib)
	if err := m.store.addServer(ctx, lib, func(b *Batch) error {
		for _, a := range items.Artists {
			if err := b.PutServerArtist(ctx, a, true); err != nil {
				return err
			}
		}
		for _, a := range items.Albums {
			if err := b.putServerAlbum(ctx, a, true, listed); err != nil {
				return err
			}
			for _, t := range a.Tracks {
				if t.AlbumID == "" {
					t.AlbumID, t.Album = a.ID, a.Name
				}
				if err := b.PutServerTrack(ctx, t, true); err != nil {
					return err
				}
			}
		}
		for _, t := range items.Tracks {
			if err := b.PutServerTrack(ctx, t, true); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		log.Warnf("library %s: index a favorite %s: %s", lib, kind, logtext.Clean(err.Error()))
	}
	return true
}
