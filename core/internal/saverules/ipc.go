package saverules

import (
	"context"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer/request"
)

// Register adds the save methods; the runner is nil outside the daemon and
// when it couldn't open.
func Register(r *ipc.Registry, run func() *Runner) {
	r.Topics(Topic, TopicState)
	r.Group("save", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := run()
		if s == nil {
			w.RespondError(req.ID, "saving files is not available")
			return
		}
		p := req.Params
		switch req.Method {
		case "save.status":
			w.Respond(req.ID, s.Status())
		case "save.setFormat":
			ipc.ReplyOK(w, req.ID, s.SetFormat(ipc.Str(p, "format")))
		case "save.setLocation":
			var mode, folder *string
			for key, to := range map[string]**string{"mode": &mode, "folder": &folder} {
				if v, set := p[key]; set {
					s, ok := v.(string)
					if !ok {
						w.RespondError(req.ID, key+" must be text")
						return
					}
					*to = &s
				}
			}
			ipc.Reply(w, req.ID)(s.SetLocation(mode, folder))
		case "save.state":
			items, tracks, err := request.Params(p)
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			ipc.Reply(w, req.ID)(s.State(ctx, items, tracks, true))
		case "save.item":
			ipc.Reply(w, req.ID)(s.SaveItem(ctx, request.RefParam(p), ipc.Str(p, "folder")))
		case "save.open":
			var ref *transfer.Ref
			if it := request.RefParam(p); it != (transfer.Ref{}) {
				ref = &it
			}
			ipc.ReplyOK(w, req.ID, s.Open(ctx, ref))
		case "save.addRule":
			ipc.Reply(w, req.ID)(s.AddRule(ctx, Rule{Library: ipc.Str(p, "library"), Kind: ipc.Str(p, "kind"),
				ItemID: ipc.Str(p, "id"), Folder: ipc.Str(p, "folder")}))
		case "save.removeRule":
			ipc.ReplyOK(w, req.ID, s.RemoveRule(ipc.Str(p, "id")))
		case "save.tracks":
			refs, err := ipc.Refs(p, "tracks")
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			n, err := s.SaveTracks(ctx, refs, ipc.Str(p, "folder"))
			ipc.Reply(w, req.ID)(map[string]int{"queued": n}, err)
		case "save.cancel":
			if it := request.RefParam(p); it != (transfer.Ref{}) {
				n, err := s.StopItem(ctx, it)
				ipc.Reply(w, req.ID)(map[string]int{"canceled": n}, err)
				return
			}
			n, err := s.CancelPending(ctx, ipc.Str(p, "folder"))
			ipc.Reply(w, req.ID)(map[string]int{"canceled": n}, err)
		}
	},
		ipc.MethodSpec{Name: "save.status", Desc: "The file format, the save location, the save rules, the run in progress and the items being saved", Read: true},
		ipc.MethodSpec{Name: "save.setFormat", Desc: "Choose the file format of tracks saved from now on", Params: []ipc.ParamSpec{ipc.Req("format", "opus|aac")}},
		ipc.MethodSpec{Name: "save.setLocation", Desc: "Choose where tracks picked by hand are saved", Params: []ipc.ParamSpec{ipc.Opt("mode", "ask: every save names its folder; folder: always the same one"), ipc.Opt("folder", "absolute path of an existing folder; empty for the downloads folder")}},
		ipc.MethodSpec{Name: "save.item", Desc: "Save a track or all tracks of an album, playlist or artist as files once; replies with its state", Params: []ipc.ParamSpec{ipc.Req("library", "a source that can save files"), ipc.Req("kind", strings.Join(transfer.Kinds, "|")), ipc.Req("id", "the item's id"), ipc.Opt("folder", "absolute path of an existing folder; the save location without one")}},
		ipc.MethodSpec{Name: "save.state", Desc: "How far items are that were saved by hand, and whether tracks are saved; the saveState topic reports changes", Params: request.ParamSpecs(), Read: true},
		ipc.MethodSpec{Name: "save.open", Desc: "Open the folder of a saved item in the file manager, or the save location without one", Params: []ipc.ParamSpec{ipc.Opt("library", ""), ipc.Opt("kind", strings.Join(transfer.Kinds, "|")), ipc.Opt("id", "")}, Read: true},
		ipc.MethodSpec{Name: "save.addRule", Desc: "Save a source's tracks as files into a folder, now and after each sync", Params: []ipc.ParamSpec{ipc.Req("library", "a source that can save files"), ipc.Req("kind", strings.Join(kinds, "|")), ipc.Opt("id", "playlist, album or artist id"), ipc.Req("folder", "absolute path of an existing folder")}},
		ipc.MethodSpec{Name: "save.removeRule", Desc: "Remove a save rule; saved files stay", Params: []ipc.ParamSpec{ipc.Req("id", "the rule's id")}},
		ipc.MethodSpec{Name: "save.tracks", Desc: "Save tracks as files once", Params: []ipc.ParamSpec{ipc.Req("tracks", "track refs: library:id strings or {library,id} objects"), ipc.Opt("folder", "absolute path of an existing folder; the save location without one")}},
		ipc.MethodSpec{Name: "save.cancel", Desc: "Stop saving one item, or everything that was picked by hand and isn't saved yet; files and rules stay", Params: []ipc.ParamSpec{ipc.Opt("folder", "only what goes to this folder"), ipc.Opt("library", "the item's source"), ipc.Opt("kind", strings.Join(transfer.Kinds, "|")), ipc.Opt("id", "the item's id")}},
	)
}
