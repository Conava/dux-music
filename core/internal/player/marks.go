package player

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Mark follows a favorite or rating set on a track, so the playing track and
// the saved queue don't keep the value they were queued with.
func (p *Player) Mark(ctx context.Context, ref source.Ref, favorite *bool, rating *int) error {
	return p.do(ctx, func(context.Context) error {
		if p.queue.Mark(ref, favorite, rating) {
			p.publishQueue()
			p.publishStatus()
		}
		return nil
	})
}

// MarkMany sets the favorite of a library's tracks wherever they are queued
// and publishes the queue and status once for all of them.
func (p *Player) MarkMany(ctx context.Context, lib string, ids []string, favorite bool) error {
	marked := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		marked[id] = struct{}{}
	}
	return p.do(ctx, func(context.Context) error {
		if p.queue.markFavorites(lib, marked, favorite) {
			p.publishQueue()
			p.publishStatus()
		}
		return nil
	})
}

func (q *Queue) markFavorites(lib string, ids map[string]struct{}, favorite bool) bool {
	changed := false
	for i := range q.items {
		t := &q.items[i].Track
		if _, ok := ids[t.ID]; !ok || t.Library != lib || t.Favorite == favorite {
			continue
		}
		t.Favorite, changed = favorite, true
	}
	return changed
}
