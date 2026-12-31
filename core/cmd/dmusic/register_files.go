package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"

	"github.com/duxlabs-dev/dux-go/files"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/portal"
	"github.com/godbus/dbus/v5"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/sandbox"
)

// The browsing half of dux-go/files, for DCommon's file picker (open and
// save dialogs). Nothing that changes files (mkdir, rename, trash) is offered.
func init() {
	addFeatureFunc(func() feature {
		var svc *files.Service
		portals := &portalFiles{}
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				path := ipc.Req("path", "absolute directory path")
				listing := []ipc.ParamSpec{path, ipc.Opt("includeHidden", "include dot-prefixed and .hidden entries"), ipc.Opt("sort", "name|size|mtime|type"),
					ipc.Opt("desc", "reverse the sort"), ipc.Opt("dirsFirst", "directories before files (default true)"), ipc.Opt("limit", "page size (default 500)"),
					ipc.Opt("filters", "file name globs, case-insensitive; directories always pass")}
				r.Group("files", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
					if svc == nil {
						w.RespondError(req.ID, "file browsing is not running")
						return
					}
					svc.Handle(ctx, w, req)
				},
					ipc.MethodSpec{Name: "files.list", Desc: "List a directory, or page a live watch when watchId is given", Params: append(listing, ipc.Opt("watchId", "page from this watch instead of re-reading"), ipc.Opt("cursor", "cursor from the previous page")), Read: true},
					ipc.MethodSpec{Name: "files.watch", Desc: "List a directory and stream changes on files:<watchId>", Params: listing},
					ipc.MethodSpec{Name: "files.unwatch", Desc: "Close a watch and its event topic", Params: []ipc.ParamSpec{ipc.Req("watchId", "id from files.watch")}},
					ipc.MethodSpec{Name: "files.stat", Desc: "Metadata for a single path", Params: []ipc.ParamSpec{ipc.Req("path", "absolute path")}, Read: true},
					ipc.MethodSpec{Name: "files.count", Desc: "Child counts for directories, capped at 10000", Params: []ipc.ParamSpec{ipc.Req("paths", "absolute directory paths"), ipc.Opt("includeHidden", "count dot-prefixed entries")}, Read: true},
					ipc.MethodSpec{Name: "files.thumbnail", Desc: "Thumbnail cache paths, generating what is missing", Params: []ipc.ParamSpec{ipc.Req("paths", "absolute file paths"), ipc.Opt("size", "normal|large|x-large|xx-large"), ipc.Opt("watchId", "deliver late results on this watch topic")}, Read: true},
					ipc.MethodSpec{Name: "files.userDirs", Desc: "XDG user directories, home first", Read: true},
					ipc.MethodSpec{Name: "files.icon", Desc: "Icon name ladders for paths or mime types", Params: []ipc.ParamSpec{ipc.Opt("paths", "absolute paths"), ipc.Opt("mimes", "mime types")}, Read: true},
				)
				// The pickers are reads so their dialogs don't hold up the
				// connection's other requests.
				r.Group("files", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) { portals.handle(ctx, w, req) },
					ipc.MethodSpec{Name: "files.pickFolder", Desc: "Pick a folder in the desktop portal's dialog; {} when cancelled", Params: []ipc.ParamSpec{ipc.Req("title", "dialog title"), ipc.Opt("folder", "folder to start in")}, Read: true},
					ipc.MethodSpec{Name: "files.pickFile", Desc: "Pick a file in the desktop portal's dialog; {} when cancelled", Params: []ipc.ParamSpec{ipc.Req("title", "dialog title"), ipc.Opt("filters", "glob patterns such as *.json")}, Read: true},
					ipc.MethodSpec{Name: "files.saveFile", Desc: "Pick where to save in the desktop portal's dialog; {} when cancelled", Params: []ipc.ParamSpec{ipc.Req("title", "dialog title"), ipc.Opt("name", "suggested file name")}, Read: true},
					ipc.MethodSpec{Name: "files.hostPaths", Desc: "The host paths of document portal paths; others map to themselves", Params: []ipc.ParamSpec{ipc.Req("paths", fmt.Sprintf("absolute paths, at most %d", maxHostPaths))}, Read: true},
				)
			},
			start: func(d *daemon) error {
				// CacheDir is $XDG_CACHE_HOME/dmusic; thumbnails go to the shared
				// $XDG_CACHE_HOME/thumbnails.
				svc = files.NewService(d.Bus, filepath.Dir(d.CacheDir), nil)
				// Our bus has no per-topic subscribe hook, so watches never buffer:
				// a change in the moment between files.watch and subscribing to its
				// topic is missed.
				svc.AttachOnOpen()
				go func() {
					<-d.Ctx.Done()
					svc.Close()
				}()
				portals.start(d.Ctx)
				if sandbox.InFlatpak() && d.Libraries != nil {
					d.Libraries.SetHostPaths(func(ctx context.Context, paths []string) map[string]string {
						hosts, err := portals.resolve(ctx, paths)
						if err != nil {
							log.Infof("library: host paths: %v", err)
						}
						return hosts
					})
				}
				return nil
			},
		}
	})
}

// maxHostPaths caps one files.hostPaths request.
const maxHostPaths = 256

// portalFiles answers the portal half of the files group: the file dialogs
// and host paths a Flatpak needs. Its session bus connection is opened on
// first use and lives as long as the daemon.
type portalFiles struct {
	ctx  context.Context
	mu   sync.Mutex
	conn *dbus.Conn
	docs *sandbox.Documents
}

func (p *portalFiles) start(ctx context.Context) {
	p.mu.Lock()
	p.ctx = ctx
	p.mu.Unlock()
}

func (p *portalFiles) bus() (*dbus.Conn, *sandbox.Documents, error) {
	p.mu.Lock()
	conn, docs, ctx := p.conn, p.docs, p.ctx
	p.mu.Unlock()
	if conn != nil {
		return conn, docs, nil
	}
	if ctx == nil {
		return nil, nil, errors.New("the file dialogs are not running")
	}
	// Dialled without the lock; of two racing first calls, one connection stays.
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, nil, fmt.Errorf("no session bus: %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil {
		conn.Close()
		return p.conn, p.docs, nil
	}
	p.conn, p.docs = conn, sandbox.NewDocuments(conn)
	return p.conn, p.docs, nil
}

func (p *portalFiles) handle(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
	if req.Method == "files.hostPaths" {
		p.hostPaths(ctx, w, req)
		return
	}
	conn, docs, err := p.bus()
	if err != nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	// Closing the connection or shutting down closes the dialog.
	ctx, cancel := context.WithTimeout(ctx, sandbox.PickTimeout)
	defer cancel()
	title := ipc.Str(req.Params, "title")
	var path string
	switch req.Method {
	case "files.pickFolder":
		path, err = sandbox.PickFolder(ctx, conn, title, ipc.Str(req.Params, "folder"))
	case "files.pickFile":
		path, err = sandbox.PickFile(ctx, conn, title, ipc.Strs(req.Params, "filters"))
	case "files.saveFile":
		path, err = portal.SaveFile(ctx, conn, portal.SaveFileOptions{Title: title, Name: ipc.Str(req.Params, "name")})
	}
	switch {
	case errors.Is(err, portal.ErrCancelled):
		w.Respond(req.ID, map[string]string{})
	case errors.Is(err, portal.ErrNoPortal):
		w.RespondError(req.ID, "no desktop portal offers a file dialog")
	case err != nil:
		w.RespondError(req.ID, err.Error())
	default:
		// The dialog may have used up most of ctx; the lookup has its own timeout.
		labels, err := docs.HostPaths(context.WithoutCancel(ctx), []string{path})
		if err != nil {
			log.Infof("files: host path: %v", err)
		}
		w.Respond(req.ID, map[string]string{"path": path, "label": labels[path]})
	}
}

func (p *portalFiles) hostPaths(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
	paths := ipc.Strs(req.Params, "paths")
	if len(paths) > maxHostPaths {
		w.RespondError(req.ID, fmt.Sprintf("at most %d paths at once", maxHostPaths))
		return
	}
	labels, err := p.resolve(ctx, paths)
	if labels == nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	if err != nil {
		log.Infof("files: host paths: %v", err)
	}
	w.Respond(req.ID, map[string]any{"labels": labels})
}

// resolve maps each path to its host path, or to itself. The map is nil
// without a session bus and complete for any other error.
func (p *portalFiles) resolve(ctx context.Context, paths []string) (map[string]string, error) {
	labels := make(map[string]string, len(paths))
	var shared []string
	for _, path := range paths {
		labels[path] = path
		if sandbox.IsDocumentPath(path) {
			shared = append(shared, path)
		}
	}
	// Outside a sandbox there is nothing to look up and no bus to open.
	if len(shared) == 0 {
		return labels, nil
	}
	_, docs, err := p.bus()
	if err != nil {
		return nil, err
	}
	found, err := docs.HostPaths(ctx, shared)
	maps.Copy(labels, found)
	return labels, err
}
