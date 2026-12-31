package main

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

// Ratings and favorites of local libraries that turned it on are copied
// into their files' tags.
func init() {
	addFeatureFunc(func() feature {
		var w *tagwrite.Writer
		var libs *library.Manager
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				registerMarkFiles(r, func() *tagwrite.Writer { return w }, func() *library.Manager { return libs })
			},
			start: func(d *daemon) error {
				libs = d.Libraries
				w = tagwrite.New(d.Bus.Publish)
				// A heart on the playing song outlives the app: its file is written
				// when the song ends, or at the next start.
				w.Keep(filepath.Join(d.StateDir, "pending-tags.json"), func(lib string) bool { return tagwrite.Enabled(d.Ctx, d.Libraries, lib) })
				go w.Run(d.Ctx)
				file := func(ref source.Ref) (tagwrite.Item, bool) {
					src, err := d.Libraries.Get(ref.Library)
					if err != nil {
						return tagwrite.Item{}, false
					}
					f, ok := src.(tagwrite.Files)
					if !ok {
						return tagwrite.Item{}, false
					}
					it, err := f.TrackFile(d.Ctx, ref.ID)
					return it, err == nil
				}
				var last source.Ref
				d.Bus.On(d.Ctx, func(topic string, data any) {
					switch topic {
					case player.TopicStatus:
						var ref source.Ref
						if st := data.(player.Status); st.Track != nil {
							ref = st.Track.Ref()
						}
						if ref == last {
							return
						}
						last = ref
						// In order, so the deferred write never misses a track change.
						w.SetCurrent(playingPath(d, ref))
					case ipc.TopicMarks:
						ref, fav, rating, ok := trackMark(data)
						if !ok {
							return
						}
						go func() {
							if !tagwrite.Enabled(d.Ctx, d.Libraries, ref.Library) {
								return
							}
							if it, ok := file(ref); ok {
								it.Library, it.Fields.Favorite, it.Fields.Rating = ref.Library, fav, rating
								w.Enqueue(it)
							} else {
								log.Warnf("write marks: no file for track %s", ref.ID)
							}
						}()
					}
				}, player.TopicStatus, ipc.TopicMarks)
				return nil
			},
		}
	})
}

// registerMarkFiles adds the methods; w is nil outside the daemon.
func registerMarkFiles(r *ipc.Registry, w func() *tagwrite.Writer, libs func() *library.Manager) {
	r.Topics(tagwrite.Topic)
	r.Group("marks", markFilesHandler(w, libs),
		ipc.MethodSpec{Name: "marks.setWriteToFiles", Desc: "Also write a local source's ratings and favorites to its files' tags; switching it on writes the existing ones in the background, progress on the markFiles topic",
			Params: []ipc.ParamSpec{ipc.Req("library", ""), ipc.Req("enabled", "true|false")}},
		ipc.MethodSpec{Name: "marks.writeFiles", Desc: "Write the existing ratings and favorites of a source to its files, in the background; progress on the markFiles topic",
			Params: []ipc.ParamSpec{ipc.Req("library", "")}},
		ipc.MethodSpec{Name: "marks.fileStatus", Desc: "Pending tag writes, the running pass and the files skipped or failed", Read: true},
	)
}

func markFilesHandler(w func() *tagwrite.Writer, libs func() *library.Manager) ipc.Handler {
	return func(ctx context.Context, cw *ipc.ConnWriter, req ipc.Request) {
		w, libs := w(), libs()
		if w == nil {
			cw.RespondError(req.ID, "writing marks to files is not available")
			return
		}
		lib := ipc.Str(req.Params, "library")
		switch req.Method {
		case "marks.fileStatus":
			cw.Respond(req.ID, w.Status())
		case "marks.setWriteToFiles":
			on, ok := ipc.Bool(req.Params, "enabled")
			if !ok {
				cw.RespondError(req.ID, "enabled must be true or false")
				return
			}
			f, err := ipc.Capability[tagwrite.Files](libs, lib, "writing marks to files")
			if err != nil {
				cw.RespondError(req.ID, err.Error())
				return
			}
			wasOn := tagwrite.Enabled(ctx, libs, lib)
			err = libs.SetConfig(ctx, lib, tagwrite.ConfigKey, on)
			if err == nil {
				libs.PublishChanges(ctx)
			}
			// A pass already running keeps going; the switch still succeeds.
			if err == nil && on && !wasOn && w.Begin(lib) {
				writeMarkedFiles(ctx, w, f, lib)
			}
			ipc.ReplyOK(cw, req.ID, err)
		case "marks.writeFiles":
			f, err := ipc.Capability[tagwrite.Files](libs, lib, "writing marks to files")
			switch {
			case err != nil:
			case !tagwrite.Enabled(ctx, libs, lib):
				err = errors.New("writing marks to files is off for this source")
			case !w.Begin(lib):
				err = errors.New("marks are being written already")
			}
			if err != nil {
				cw.RespondError(req.ID, err.Error())
				return
			}
			writeMarkedFiles(ctx, w, f, lib)
			cw.Respond(req.ID, map[string]bool{"ok": true})
		}
	}
}

// writeMarkedFiles queues every marked file of a library in the background,
// for the pass that w.Begin reserved.
func writeMarkedFiles(ctx context.Context, w *tagwrite.Writer, f tagwrite.Files, lib string) {
	go func() {
		items, err := f.MarkedFiles(context.WithoutCancel(ctx))
		if err == nil {
			err = w.WriteAll(lib, items)
		}
		if err != nil {
			log.Warnf("write marks of %s: %v", lib, err)
			w.Fail(lib, tagwrite.CodeListFailed, "Couldn't read the source's marked tracks")
		}
	}()
}

// trackMark is the track a marks event changed and which of its marks did;
// ok is false for an album, an artist, the reset that names no item and a
// sync's batch of "ids", which only server libraries send.
func trackMark(data any) (ref source.Ref, favorite, rating, ok bool) {
	m, _ := data.(map[string]any)
	lib, _ := m["library"].(string)
	id, _ := m["id"].(string)
	if m["kind"] != source.ItemTrack || lib == "" || id == "" {
		return source.Ref{}, false, false, false
	}
	_, favorite = m["favorite"]
	_, rating = m["rating"]
	return source.Ref{Library: lib, ID: id}, favorite, rating, true
}

// playingPath is the local file a track plays from, also for files opened
// outside a library; "" for server tracks, whose stream URL is never read here.
func playingPath(d *daemon, ref source.Ref) string {
	src, err := d.Libraries.Get(ref.Library)
	if ref.ID == "" || err != nil {
		return ""
	}
	if _, remote := src.(source.Pinger); remote {
		return ""
	}
	p, err := src.StreamURL(d.Ctx, ref.ID)
	if err != nil || !filepath.IsAbs(p) {
		return ""
	}
	return p
}
