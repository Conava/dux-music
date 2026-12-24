package library

import (
	"context"

	"github.com/Conava/dux-music/core/internal/source"
)

// IndexItems gives items a job is about to heart their index rows from what
// it knows of them, so that MarkChanged asks the server nothing per item. Rows
// already there stay as they are.
func (m *Manager) IndexItems(ctx context.Context, lib string, items source.SearchResult) error {
	if !m.Server(lib) {
		return nil
	}
	var missing source.SearchResult
	for _, t := range items.Tracks {
		if !m.indexed(ctx, lib, source.ItemTrack, t.ID) {
			missing.Tracks = append(missing.Tracks, t)
		}
	}
	for _, a := range items.Albums {
		if !m.indexed(ctx, lib, source.ItemAlbum, a.ID) {
			missing.Albums = append(missing.Albums, a)
		}
	}
	for _, a := range items.Artists {
		if !m.indexed(ctx, lib, source.ItemArtist, a.ID) {
			missing.Artists = append(missing.Artists, a)
		}
	}
	// With sync off the service hasn't saved an album, so it isn't listed.
	listed := m.SyncFavorites(lib)
	return m.store.addServer(ctx, lib, func(b *Batch) error {
		for _, a := range missing.Artists {
			if err := b.PutServerArtist(ctx, a, true); err != nil {
				return err
			}
		}
		for _, a := range missing.Albums {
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
		for _, t := range missing.Tracks {
			if err := b.PutServerTrack(ctx, t, true); err != nil {
				return err
			}
		}
		return nil
	})
}
