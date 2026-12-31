package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

// Show in folder: a local library's track file selected in the file manager.
func init() {
	addFeatureFunc(func() feature {
		var d *daemon
		return feature{
			register: func(r *ipc.Registry, dm *daemon) {
				d = dm
				r.Group("track", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
					files, err := ipc.Capability[tagwrite.Files](d.Libraries, ipc.Str(req.Params, "library"), "showing files")
					if err != nil {
						w.RespondError(req.ID, err.Error())
						return
					}
					path, err := localTrackFile(ctx, files, ipc.Str(req.Params, "id"))
					if err != nil {
						w.RespondError(req.ID, err.Error())
						return
					}
					ipc.ReplyOK(w, req.ID, revealFile(ctx, path))
				},
					ipc.MethodSpec{Name: "track.reveal", Desc: "Show a local source's track file in the file manager, selected where it can be", Params: []ipc.ParamSpec{ipc.Req("library", "a local source"), ipc.Req("id", "the track's id")}},
				)
			},
		}
	})
}

// localTrackFile is the indexed file of a track, which must still be a
// regular file. The path comes from the index, never from the client.
func localTrackFile(ctx context.Context, files tagwrite.Files, id string) (string, error) {
	item, err := files.TrackFile(ctx, id)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(item.Path) {
		return "", source.ErrNotFound
	}
	st, err := os.Stat(item.Path)
	if err != nil {
		return "", errors.New("the file is gone")
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	return filepath.Clean(item.Path), nil
}
