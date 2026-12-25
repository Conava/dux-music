package recommend

import (
	"context"

	"github.com/Conava/dux-music/core/internal/ipc"
)

// Register adds the recs methods; svc is read per request because it exists
// only in the daemon. finish brings a Home about to be sent up to date.
func Register(r *ipc.Registry, svc func() *Service, finish func(context.Context, *Home)) {
	r.Topics(Topic)
	artist := []ipc.ParamSpec{ipc.Opt("artist", "the artist's name, which holds in every library"), ipc.Opt("library", "with artistId, for an artist without a name"), ipc.Opt("artistId", "")}
	r.Group("recs", Handler(svc, finish),
		ipc.MethodSpec{Name: "recs.home", Desc: "The app's own shelves for Home as they are prepared, at once: because, discover, newReleases, forgotten, keepListening, timeOfDay and weekly, without those that lack data. Each item has a reason and the policy that placed it. preparing says a fuller answer follows, which topic recs tells", Read: true},
		ipc.MethodSpec{Name: "recs.less", Desc: "Suggest an artist less for half a year, and not at all today", Params: artist},
		ipc.MethodSpec{Name: "recs.hide", Desc: "Never suggest an artist or pick them in autoplay; libraries, playlists and search still show them", Params: artist},
		ipc.MethodSpec{Name: "recs.undo", Desc: "Take the last recs.less or recs.hide of an artist back", Params: artist},
		ipc.MethodSpec{Name: "recs.hidden", Desc: "The hidden artists by name", Read: true},
		ipc.MethodSpec{Name: "recs.unhide", Desc: "Suggest a hidden artist again", Params: artist},
	)
}

// Handler answers the recs methods.
func Handler(svc func() *Service, finish func(context.Context, *Home)) ipc.Handler {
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
		case "recs.less":
			err = s.Less(ctx, a)
		case "recs.hide":
			err = s.Hide(ctx, a)
		case "recs.unhide":
			err = s.Unhide(ctx, a)
		case "recs.undo":
			err = s.Undo(ctx, a)
		case "recs.hidden":
			v, err = s.Hidden(ctx)
		}
		ipc.Reply(w, req.ID)(v, err)
	}
}
