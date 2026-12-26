package ipc

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/pendingmarks"
	"github.com/Conava/dux-music/core/internal/source"
)

// Dislikes says whether a library's account is told of dislikes: it takes them
// and Sync favorites is on.
func Dislikes(deps Deps, lib string) bool {
	src, err := deps.Libraries.Get(lib)
	if err != nil {
		return false
	}
	_, ok := src.(source.Dislikes)
	return ok && deps.Marks != nil && deps.Libraries.SyncFavorites(lib)
}

// QueueDislike sends a track's dislike, or takes it back, the way hearts are
// sent: in the background, and later when the service can't be reached. One
// taken back before it went out sends nothing.
func QueueDislike(deps Deps, lib, id string, disliked bool) {
	if !disliked && deps.Marks.CancelDislike(lib, id) {
		return
	}
	if err := deps.Marks.Add(pendingmarks.Change{Library: lib, Kind: source.ItemTrack, ID: id, Dislike: &disliked}); err != nil {
		log.Warnf("queue a dislike: %v", err)
		return
	}
	go FlushMarks(deps.Ctx, deps)
}

// HeartOverDislike drops a waiting dislike of a track the user just hearted.
// One already on its way is followed by the heart again.
func HeartOverDislike(deps Deps, lib, id string) {
	if deps.Marks == nil || deps.Marks.CancelDislike(lib, id) || !deps.Marks.Has(lib, source.ItemTrack, id) {
		return
	}
	on := true
	if err := deps.Marks.Add(pendingmarks.Change{Library: lib, Kind: source.ItemTrack, ID: id, Favorite: &on}); err != nil {
		log.Warnf("queue a heart: %v", err)
		return
	}
	go FlushMarks(deps.Ctx, deps)
}

// Unfavorite takes a track's heart away, as marks.setFavorite does, if it has
// one; seen says the client showed it with one.
func Unfavorite(ctx context.Context, deps Deps, ref source.Ref, seen bool) error {
	t := []source.Track{{Library: ref.Library, ID: ref.ID}}
	deps.Libraries.Refresh(ctx, t)
	if !seen && !t[0].Favorite {
		return nil
	}
	_, err := setMark(ctx, deps, "marks.setFavorite", map[string]any{"library": ref.Library, "kind": source.ItemTrack, "id": ref.ID, "favorite": false})
	return err
}
