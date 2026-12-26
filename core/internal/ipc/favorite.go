package ipc

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

// applyMark shows a favorite or rating that was taken: in the index, the
// queue and to clients. The event is the change.
func applyMark(ctx context.Context, deps Deps, event map[string]any, fav *bool, rating *int) {
	lib, kind, id := event["library"].(string), event["kind"].(string), event["id"].(string)
	deps.Libraries.MarkChanged(ctx, lib, kind, id, fav, rating)
	if kind == source.ItemTrack {
		if err := deps.Player.Mark(ctx, source.Ref{Library: lib, ID: id}, fav, rating); err != nil {
			log.Warnf("queue marks: %v", err)
		}
	}
	deps.Bus.Publish(TopicMarks, event)
}

// SetFavorite is marks.setFavorite for callers inside the daemon, which isn't
// the user's reaction to a track. It queues nothing while a server is
// unreachable: a caller with many to set stops and is run again.
func SetFavorite(ctx context.Context, deps Deps, lib, kind, id string) error {
	f, err := deps.Libraries.FavoritesFor(lib)
	if err != nil {
		return err
	}
	if deps.Marks != nil {
		defer deps.Marks.Hold(lib, kind, id)()
	}
	if err := f.SetFavorite(ctx, kind, id, true); err != nil {
		return err
	}
	sentDirectly(ctx, deps, lib, kind, id, "marks.setFavorite")
	on := true
	applyMark(ctx, deps, map[string]any{"library": lib, "kind": kind, "id": id, "favorite": true}, &on, nil)
	return nil
}
