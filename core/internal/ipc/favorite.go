package ipc

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

// SetFavorite is marks.setFavorite for callers inside the daemon. It queues
// nothing while a server is unreachable: a caller with many to set stops and
// is run again.
func SetFavorite(ctx context.Context, deps Deps, lib, kind, id string) error {
	f, err := deps.Libraries.FavoritesFor(lib)
	if err != nil {
		return err
	}
	if err := f.SetFavorite(ctx, kind, id, true); err != nil {
		return err
	}
	on := true
	deps.Libraries.MarkChanged(ctx, lib, kind, id, &on, nil)
	if kind == source.ItemTrack {
		if err := deps.Player.Mark(ctx, source.Ref{Library: lib, ID: id}, &on, nil); err != nil {
			log.Warnf("queue marks: %v", err)
		}
	}
	deps.Bus.Publish(TopicMarks, map[string]any{"library": lib, "kind": kind, "id": id, "favorite": true})
	return nil
}
