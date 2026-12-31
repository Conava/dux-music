package main

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
)

// Library availability: retried on network changes and on use, status
// changes published on the libraries topic.
func init() {
	addFeature(feature{
		register: func(*ipc.Registry, *daemon) {},
		start: func(d *daemon) error {
			d.Libraries.SetPublish(d.Bus.Publish)
			// A server that is back takes the marks set while it was away.
			d.Bus.On(d.Ctx, func(_ string, data any) {
				if ev, ok := data.(map[string]any); ok && ev["type"] == "changed" && d.started() {
					ipc.FlushMarks(d.Ctx, d.Deps)
				}
			}, library.TopicLibraries)
			// The refused ones stay in the app; the window says how many.
			d.Marks.Refused = func(lib string, n int) {
				d.Bus.Publish(ipc.TopicMarks, map[string]any{"library": lib, "refused": n})
			}
			// Before the first check, whose end is what starts a sync.
			d.Libraries.StartCatalogs(d.Ctx, library.CatalogHooks{
				Sync:    func(id string) { ipc.SyncCatalog(d.Deps, id) },
				Flush:   func(ctx context.Context) { ipc.FlushMarks(ctx, d.Deps) },
				Pending: d.Marks.Has,
				DropPending: func(lib string) {
					d.Marks.DropLibrary(lib)
					forgetDislikes(d.Ctx, lib)
				},
				DropPlays: func(lib string) {
					if s := scrobbler.Load(); s != nil {
						s.DropServerPlays(lib)
					}
				},
				TracksMarked: func(ctx context.Context, lib string, ids []string, favorite bool) {
					if err := d.Player.MarkMany(ctx, lib, ids, favorite); err != nil {
						log.Warnf("queue marks: %v", err)
					}
				},
				WatchMetered: d.Metered.Watch,
			})
			d.Libraries.SetRescan(func(id string) {
				if d.started() {
					ipc.Rescan(d.Deps, id)
				}
			})
			go func() {
				if d.started() {
					d.Libraries.Recheck(d.Ctx)
				}
			}()
			go ipc.RescanStale(d.Deps)
			d.onNetwork = append(d.onNetwork, func() {
				d.Libraries.NetworkChanged()
				go d.Libraries.RecheckNetwork(d.Ctx)
			})
			return nil
		},
	})
}
