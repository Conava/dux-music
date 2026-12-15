package saverules

import (
	"context"
	"strings"

	"github.com/Conava/dux-player/core/internal/ipc"
)

// Register adds the save methods; the runner is nil outside the daemon and
// when it couldn't open.
func Register(r *ipc.Registry, run func() *Runner) {
	r.Topics(Topic)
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
			n, err := s.CancelPending(ctx, ipc.Str(p, "folder"))
			ipc.Reply(w, req.ID)(map[string]int{"canceled": n}, err)
		}
	},
		ipc.MethodSpec{Name: "save.status", Desc: "The file format, the save rules and the run in progress", Read: true},
		ipc.MethodSpec{Name: "save.setFormat", Desc: "Choose the file format of tracks saved from now on", Params: []ipc.ParamSpec{ipc.Req("format", "opus|aac")}},
		ipc.MethodSpec{Name: "save.addRule", Desc: "Save a library's tracks as files into a folder, now and after each sync", Params: []ipc.ParamSpec{ipc.Req("library", "a library that can save files"), ipc.Req("kind", strings.Join(kinds, "|")), ipc.Opt("id", "playlist, album or artist id"), ipc.Req("folder", "absolute path of an existing folder")}},
		ipc.MethodSpec{Name: "save.removeRule", Desc: "Remove a save rule; saved files stay", Params: []ipc.ParamSpec{ipc.Req("id", "the rule's id")}},
		ipc.MethodSpec{Name: "save.tracks", Desc: "Save tracks as files into a folder once", Params: []ipc.ParamSpec{ipc.Req("tracks", "track refs: library:id strings or {library,id} objects"), ipc.Req("folder", "absolute path of an existing folder")}},
		ipc.MethodSpec{Name: "save.cancel", Desc: "Stop saving the tracks that were picked by hand and aren't saved yet; files and rules stay", Params: []ipc.ParamSpec{ipc.Opt("folder", "only those for this folder")}},
	)
}
