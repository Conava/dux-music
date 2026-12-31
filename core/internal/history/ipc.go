package history

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const Topic = "history"

// Register adds the history methods; store is read per request because it
// exists only in the daemon.
func Register(r *ipc.Registry, store func() *Store, publish func(topic string, data any)) {
	r.Topics(Topic)
	kindDesc := "track|album|artist, default track"
	r.Group("history", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := store()
		if s == nil {
			w.RespondError(req.ID, "history is not available")
			return
		}
		p := req.Params
		limit, _ := ipc.Int(p, "limit", 50)
		limit = min(max(limit, 1), 500)
		kind := source.ItemTrack
		if k, _ := p["kind"].(string); k == source.ItemAlbum || k == source.ItemArtist {
			kind = k
		}
		var v any
		var err error
		switch req.Method {
		case "history.list":
			before, _ := ipc.Int(p, "before", 0)
			v, err = s.List(ctx, limit, int64(before))
		case "history.top":
			v, err = s.shown(ctx, kind, limit, false)
		case "history.recent":
			v, err = s.shown(ctx, kind, limit, true)
		case "history.albums":
			v, err = s.PlayedAlbums(ctx)
		case "history.stats":
			days, _ := ipc.Int(p, "days", 7)
			v, err = s.Stats(ctx, min(max(days, 1), 366))
		case "history.suggested":
			var batch []Suggestion
			if batch, err = suggestionsParam(p); err == nil {
				err = s.Suggested(ctx, batch)
				stored := 0
				if _, on := s.recording(); on {
					stored = len(batch)
				}
				v = map[string]int{"stored": stored}
			}
		case "history.suggestedArtists":
			days, _ := ipc.Int(p, "days", 30)
			v, err = s.SuggestedArtists(ctx, min(max(days, 1), suggestionDays))
		case "history.clear":
			if err = s.Clear(ctx); err == nil {
				publish(Topic, map[string]any{"type": "cleared"})
				v = map[string]bool{"ok": true}
			}
		}
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		w.Respond(req.ID, v)
	},
		ipc.MethodSpec{Name: "history.list", Desc: "Counted plays, newest first", Params: []ipc.ParamSpec{ipc.Opt("limit", "1-500, default 50"), ipc.Opt("before", "unix seconds: plays before this, for paging")}, Read: true},
		ipc.MethodSpec{Name: "history.top", Desc: "Most played tracks, albums or artists of every source: this device's plays and the servers' counts", Params: []ipc.ParamSpec{ipc.Opt("kind", kindDesc), ipc.Opt("limit", "1-500, default 50")}, Read: true},
		ipc.MethodSpec{Name: "history.recent", Desc: "Recently played tracks, albums or artists, each once", Params: []ipc.ParamSpec{ipc.Opt("kind", kindDesc), ipc.Opt("limit", "1-500, default 50")}, Read: true},
		ipc.MethodSpec{Name: "history.albums", Desc: "Every album played on this device once: library, id, name and artist", Read: true},
		ipc.MethodSpec{Name: "history.stats", Desc: "Plays per day, top artists and genres of this device's plays over the last days; listened is the seconds heard (a play recorded before that was kept counts its track's length), skipped the listens left with Next or another pick before they counted", Params: []ipc.ParamSpec{ipc.Opt("days", "1-366, default 7")}, Read: true},
		ipc.MethodSpec{Name: "history.suggested", Desc: "Count what was shown, opened, played or hidden of the suggestions on a shelf", Params: []ipc.ParamSpec{ipc.Req("items", "at most 200 of {shelf, library, kind: track|album|artist|playlist, id, artistId, artist, shown, opened, played, rejected, passed, position, row, policy, reason, seedKind, seedId, seedLibrary}; policy, reason and the seed are part of what is counted, so opened, played and passed name the ones shown did")}},
		ipc.MethodSpec{Name: "history.suggestedArtists", Desc: "Per artist, how often and on how many days suggestions were shown, opened, played, hidden and passed over, one per shelf and day", Params: []ipc.ParamSpec{ipc.Opt("days", "1-400, default 30")}, Read: true},
		ipc.MethodSpec{Name: "history.clear", Desc: "Delete everything recorded about listening on this device"},
	)
}
