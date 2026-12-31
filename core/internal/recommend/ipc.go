package recommend

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

// Register adds the recs methods; svc is read per request because it exists
// only in the daemon. finish brings a Home about to be sent up to date;
// unblocked tells playback that an Undo may have lifted a block.
func Register(r *ipc.Registry, svc func() *Service, finish func(context.Context, *Home), unblocked func(context.Context)) {
	r.Topics(Topic)
	artist := []ipc.ParamSpec{ipc.Opt("artist", "the artist's name, which holds in every source"), ipc.Opt("library", "with artistId, for an artist without a name"), ipc.Opt("artistId", "")}
	r.Group("recs", Handler(svc, finish, unblocked),
		ipc.MethodSpec{Name: "recs.home", Desc: "The app's own shelves for Home as they are prepared, at once: because, discover, newReleases, forgotten, keepListening, timeOfDay and weekly, without those that lack data. Each item has a reason and the policy that placed it. preparing says a fuller answer follows, which topic recs tells", Read: true},
		ipc.MethodSpec{Name: "recs.refresh", Desc: "Draw the app's own shelves anew and answer like recs.home. What they show comes back only where there is too little else, and keepListening stays", Params: []ipc.ParamSpec{ipc.Opt("shelf", "only this one of them, like discover")}},
		ipc.MethodSpec{Name: "recs.less", Desc: "Suggest an artist less for half a year, and not at all today", Params: artist},
		ipc.MethodSpec{Name: "recs.undo", Desc: "Take the last recs.less or block of an artist back", Params: artist},
	)
}

// Handler answers the recs methods.
func Handler(svc func() *Service, finish func(context.Context, *Home), unblocked func(context.Context)) ipc.Handler {
	return func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		if s == nil {
			w.RespondError(req.ID, "recommendations are not available")
			return
		}
		p := req.Params
		a := Artist{Library: ipc.Str(p, "library"), ArtistID: ipc.Str(p, "artistId"), Artist: ipc.Str(p, "artist")}
		var v any = map[string]bool{"ok": true}
		var err error
		switch req.Method {
		case "recs.home":
			var h Home
			if h, err = s.Home(ctx); err == nil {
				finish(ctx, &h)
				v = h
			}
		case "recs.refresh":
			var h Home
			if h, err = s.Refresh(ctx, ipc.Str(p, "shelf")); err == nil {
				finish(ctx, &h)
				v = h
			}
		case "recs.less":
			err = s.Less(ctx, a)
		case "recs.undo":
			if err = s.Undo(ctx, a); err == nil {
				unblocked(context.WithoutCancel(ctx))
			}
		}
		ipc.Reply(w, req.ID)(v, err)
	}
}
