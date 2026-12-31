package playlists

import (
	"context"
	"errors"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// Register adds the localPlaylists methods (server playlists stay in the
// playlists group); svc is nil outside the daemon, and in one that couldn't
// open the database, where why then says what is wrong with it.
func Register(r *ipc.Registry, svc func() *Service, why func() string) {
	id := ipc.Req("id", "local playlist id")
	registerImports(r, svc)
	registerFolders(r, svc)
	r.Topics(Topic)
	r.Group("localPlaylists", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		if s == nil {
			reason := why()
			if reason == "" {
				reason = "local playlists are not available"
			}
			w.RespondError(req.ID, reason)
			return
		}
		handle(ctx, w, req, s)
	},
		ipc.MethodSpec{Name: "localPlaylists.list", Desc: "Local playlists, without tracks", Read: true},
		ipc.MethodSpec{Name: "localPlaylists.get", Desc: "A local playlist with its tracks", Params: []ipc.ParamSpec{id}, Read: true},
		ipc.MethodSpec{Name: "localPlaylists.create", Desc: "Create a local playlist", Params: []ipc.ParamSpec{ipc.Req("name", ""), ipc.Opt("tracks", "track refs from any source"), ipc.Opt("reason", ipc.EditReasonDesc)}},
		ipc.MethodSpec{Name: "localPlaylists.saveQueue", Desc: "Create a local playlist from the current queue", Params: []ipc.ParamSpec{ipc.Req("name", "")}},
		ipc.MethodSpec{Name: "localPlaylists.rename", Desc: "Rename a local playlist", Params: []ipc.ParamSpec{id, ipc.Req("name", "")}},
		ipc.MethodSpec{Name: "localPlaylists.delete", Desc: "Delete a local playlist", Params: []ipc.ParamSpec{id}},
		ipc.MethodSpec{Name: "localPlaylists.duplicate", Desc: "Copy a local or server playlist into a new local one", Params: []ipc.ParamSpec{ipc.Req("id", "playlist id"), ipc.Opt("library", "set for a server playlist"), ipc.Opt("name", "default: the original's")}},
		ipc.MethodSpec{Name: "localPlaylists.add", Desc: "Add tracks to a local playlist", Params: []ipc.ParamSpec{id, ipc.Req("tracks", "track refs from any source"), ipc.Opt("at", "position; default: the end"), ipc.Opt("reason", ipc.EditReasonDesc), ipc.Opt("duplicates", ipc.DuplicatesDesc)}},
		ipc.MethodSpec{Name: "localPlaylists.remove", Desc: "Remove tracks from a local playlist", Params: []ipc.ParamSpec{id, ipc.Req("positions", "positions to remove")}},
		ipc.MethodSpec{Name: "localPlaylists.move", Desc: "Move a track within a local playlist", Params: []ipc.ParamSpec{id, ipc.Req("from", "position"), ipc.Req("to", "position")}},
		ipc.MethodSpec{Name: "localPlaylists.setCover", Desc: "Set a local playlist's cover", Params: []ipc.ParamSpec{id, ipc.Req("cover", `{type: auto} | {type: art, library, id} | {type: shape, accent: red|orange|yellow|green|teal|blue|purple|pink, shape}`)}},
		ipc.MethodSpec{Name: "localPlaylists.play", Desc: "Play a local playlist", Params: []ipc.ParamSpec{id, ipc.Opt("index", "start position"), ipc.Opt("shuffle", "true|false"), ipc.Opt("origin", "{kind,shelf}: only the shelf is taken, the id of the shelf or page it was started from")}},
		ipc.MethodSpec{Name: "localPlaylists.import", Desc: "Import an .m3u, .m3u8, .pls or Metrolist .csv file as a new local playlist, or a Metrolist backup", Params: []ipc.ParamSpec{ipc.Req("path", "absolute path of the file"), ipc.Opt("name", "default: the file name")}},
		ipc.MethodSpec{Name: "localPlaylists.export", Desc: "Write a local playlist as .m3u8 or .pls; tracks without a file are left out", Params: []ipc.ParamSpec{id, ipc.Req("path", "absolute path to write"), ipc.Opt("format", "m3u8|pls; default: by extension")}},
	)
}

func handle(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, svc *Service) {
	p := req.Params
	id := ipc.Str(p, "id")
	ok := func(err error) { ipc.ReplyOK(w, req.ID, err) }
	switch req.Method {
	case "localPlaylists.list":
		ipc.Reply(w, req.ID)(svc.List(ctx))
	case "localPlaylists.get":
		ipc.Reply(w, req.ID)(svc.Get(ctx, id))
	case "localPlaylists.create":
		refs, err := ipc.Refs(p, "tracks")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ipc.Reply(w, req.ID)(svc.Create(ctx, ipc.Str(p, "name"), refs, ipc.Str(p, "reason")))
	case "localPlaylists.saveQueue":
		ipc.Reply(w, req.ID)(svc.SaveQueue(ctx, ipc.Str(p, "name")))
	case "localPlaylists.rename":
		ok(svc.Rename(ctx, id, ipc.Str(p, "name")))
	case "localPlaylists.delete":
		ok(svc.Delete(ctx, id))
	case "localPlaylists.duplicate":
		ipc.Reply(w, req.ID)(svc.Duplicate(ctx, ipc.Str(p, "library"), id, ipc.Str(p, "name")))
	case "localPlaylists.add":
		refs, err := ipc.Refs(p, "tracks")
		at, aerr := ipc.Int(p, "at", -1)
		if err = errors.Join(err, aerr); err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ok(svc.Add(ctx, id, refs, at, ipc.Str(p, "reason"), ipc.Str(p, "duplicates")))
	case "localPlaylists.remove":
		pos, err := ipc.Ints(p, "positions")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ok(svc.Remove(ctx, id, pos))
	case "localPlaylists.move":
		from, ferr := ipc.Int(p, "from", -1)
		to, terr := ipc.Int(p, "to", -1)
		if err := errors.Join(ferr, terr); err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ok(svc.Move(ctx, id, from, to))
	case "localPlaylists.setCover":
		raw, _ := p["cover"].(map[string]any)
		c := Cover{Type: ipc.Str(raw, "type"), Library: ipc.Str(raw, "library"), ID: ipc.Str(raw, "id"),
			Accent: ipc.Str(raw, "accent"), Shape: ipc.Str(raw, "shape")}
		if raw == nil {
			// From the CLI: cover=auto, or the fields as flat params.
			c = Cover{Type: ipc.Str(p, "cover"), Library: ipc.Str(p, "library"), ID: ipc.Str(p, "track"),
				Accent: ipc.Str(p, "accent"), Shape: ipc.Str(p, "shape")}
		}
		ok(svc.SetCover(ctx, id, c))
	case "localPlaylists.play":
		index, err := ipc.Int(p, "index", 0)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		// Without an index the list plays from the top, past a blocked track.
		if _, named := p["index"]; !named {
			index = player.FromTop
		}
		shuffle, _ := ipc.Bool(p, "shuffle")
		shelf, err := ipc.OriginShelf(p)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ok(svc.Play(ctx, id, index, shuffle, shelf))
	case "localPlaylists.import":
		ipc.Reply(w, req.ID)(svc.Import(ctx, ipc.Str(p, "path"), ipc.Str(p, "name")))
	case "localPlaylists.export":
		ipc.Reply(w, req.ID)(svc.Export(ctx, id, ipc.Str(p, "path"), ipc.Str(p, "format")))
	}
}

// Rows of each section an import's status holds unless asked for more.
const importRows = 200

// registerImports adds the job that matches another service's export.
func registerImports(r *ipc.Registry, svc func() *Service) {
	job := ipc.Req("job", "id of the import job")
	row := ipc.Req("row", "number of the song")
	r.Topics(TopicImports)
	r.Group("imports", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		if s == nil {
			w.RespondError(req.ID, "local playlists are not available")
			return
		}
		handleImport(ctx, w, req, s)
	},
		ipc.MethodSpec{Name: "imports.open", Desc: "Read a Spotify export or CSV song list as the import to start; handled is false for other files", Params: []ipc.ParamSpec{ipc.Req("path", "absolute path of the file")}},
		ipc.MethodSpec{Name: "imports.start", Desc: "Match the songs of the file's playlists", Params: []ipc.ParamSpec{job, ipc.Opt("lists", "positions of the playlists to take; default: all")}},
		ipc.MethodSpec{Name: "imports.status", Desc: "The running import; state is empty without one", Params: []ipc.ParamSpec{ipc.Opt("limit", "songs per section, default 200")}, Read: true},
		ipc.MethodSpec{Name: "imports.pick", Desc: "Choose the match of a song", Params: []ipc.ParamSpec{job, row, ipc.Req("candidate", "position of the match; -1 leaves the song out")}},
		ipc.MethodSpec{Name: "imports.search", Desc: "Search for more matches of a song", Params: []ipc.ParamSpec{job, row, ipc.Req("query", "")}},
		ipc.MethodSpec{Name: "imports.finish", Desc: "Make local playlists of the import", Params: []ipc.ParamSpec{job, ipc.Opt("matchedOnly", "true: leave out every song that wanted checking")}},
		ipc.MethodSpec{Name: "imports.skipOnline", Desc: "Go on matching with the sources alone", Params: []ipc.ParamSpec{job}},
		ipc.MethodSpec{Name: "imports.retryOnline", Desc: "Try the online search again after it failed", Params: []ipc.ParamSpec{job}},
		ipc.MethodSpec{Name: "imports.cancel", Desc: "Drop the import", Params: []ipc.ParamSpec{job}},
	)
}

func handleImport(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, svc *Service) {
	p := req.Params
	job := ipc.Str(p, "job")
	ok := func(err error) { ipc.ReplyOK(w, req.ID, err) }
	switch req.Method {
	case "imports.open":
		ipc.Reply(w, req.ID)(svc.ImportOpen(ctx, ipc.Str(p, "path")))
	case "imports.start":
		var lists []int
		if p["lists"] != nil {
			var err error
			if lists, err = ipc.Ints(p, "lists"); err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
		}
		ok(svc.ImportStart(job, lists))
	case "imports.status":
		limit, err := ipc.Int(p, "limit", importRows)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		ipc.Reply(w, req.ID)(svc.ImportStatus(max(0, min(limit, MaxItems))), nil)
	case "imports.pick", "imports.search":
		row, err := ipc.Int(p, "row", -1)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if req.Method == "imports.search" {
			ok(svc.ImportSearch(ctx, job, row, ipc.Str(p, "query")))
			return
		}
		candidate, err := ipc.Int(p, "candidate", -1)
		if err != nil || p["candidate"] == nil {
			w.RespondError(req.ID, "candidate is required")
			return
		}
		ok(svc.ImportPick(job, row, candidate))
	case "imports.finish":
		matched, _ := ipc.Bool(p, "matchedOnly")
		ipc.Reply(w, req.ID)(svc.ImportFinish(ctx, job, matched))
	case "imports.skipOnline":
		ok(svc.ImportSkipOnline(job))
	case "imports.retryOnline":
		ok(svc.ImportRetryOnline(job))
	case "imports.cancel":
		svc.ImportCancel(job)
		ok(nil)
	}
}

// registerFolders adds the folders of playlists, local and server ones alike.
func registerFolders(r *ipc.Registry, svc func() *Service) {
	folder := ipc.Req("folder", "folder id")
	r.Group("playlistFolders", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		if s == nil {
			w.RespondError(req.ID, "local playlists are not available")
			return
		}
		handleFolders(ctx, w, req, s)
	},
		ipc.MethodSpec{Name: "playlistFolders.list", Desc: "Playlist folders with their playlists", Read: true},
		ipc.MethodSpec{Name: "playlistFolders.create", Desc: "Make a folder, or take the one of that name, and move a playlist into it", Params: []ipc.ParamSpec{ipc.Req("name", ""), ipc.Opt("playlist", "playlist id to move in"), ipc.Opt("library", "set for a server playlist")}},
		ipc.MethodSpec{Name: "playlistFolders.rename", Desc: "Rename a playlist folder", Params: []ipc.ParamSpec{folder, ipc.Req("name", "")}},
		ipc.MethodSpec{Name: "playlistFolders.delete", Desc: "Delete a playlist folder; the playlists stay", Params: []ipc.ParamSpec{folder}},
		ipc.MethodSpec{Name: "playlistFolders.move", Desc: "Move a playlist into a folder or out of its own", Params: []ipc.ParamSpec{ipc.Req("playlist", "playlist id"), ipc.Opt("library", "set for a server playlist"), ipc.Opt("folder", "folder id; empty takes it out")}},
	)
}

func handleFolders(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, svc *Service) {
	p := req.Params
	folder, lib, playlist := ipc.Str(p, "folder"), ipc.Str(p, "library"), ipc.Str(p, "playlist")
	ok := func(err error) {
		if err == nil {
			svc.foldersChanged()
		}
		ipc.ReplyOK(w, req.ID, err)
	}
	switch req.Method {
	case "playlistFolders.list":
		ipc.Reply(w, req.ID)(svc.Store.Folders(ctx))
	case "playlistFolders.create":
		f, err := svc.Store.CreateFolder(ctx, ipc.Str(p, "name"))
		if err == nil && playlist != "" {
			err = svc.Store.MovePlaylist(ctx, lib, playlist, f.ID)
		}
		if err == nil {
			svc.foldersChanged()
		}
		ipc.Reply(w, req.ID)(f, err)
	case "playlistFolders.rename":
		ok(svc.Store.RenameFolder(ctx, folder, ipc.Str(p, "name")))
	case "playlistFolders.delete":
		ok(svc.Store.DeleteFolder(ctx, folder))
	case "playlistFolders.move":
		ok(svc.Store.MovePlaylist(ctx, lib, playlist, folder))
	}
}
