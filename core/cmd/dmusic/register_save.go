package main

import (
	"context"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/saverules"
)

// Save rules: tracks of a library written as tagged files into folders.
func init() {
	var runner atomic.Pointer[saverules.Runner]
	var metered atomic.Bool
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) { saverules.Register(r, runner.Load) },
		start: func(d *daemon) error {
			opened, err := saverules.Open(d.Ctx, saverules.Config{DataDir: d.DataDir, ConfigDir: d.ConfigDir, Libraries: d.Libraries,
				Publish: d.Bus.Publish, HasSubscriber: d.Bus.HasSubscriber, Metered: metered.Load, OpenFolder: openFolder})
			if err != nil {
				log.Warnf("saving files unavailable: %v", err)
				return nil
			}
			opened.Resume()
			followMetered(d.Ctx, library.WatchMetered, metered.Store)
			runner.Store(opened)
			d.Bus.On(d.Ctx, func(topic string, data any) {
				if topic == library.TopicMarks {
					if lib, reset := favoritesChange(data); reset {
						opened.LibraryScanned(lib)
					}
					return
				}
				ev, _ := data.(map[string]any)
				lib, _ := ev["library"].(string)
				switch {
				case lib == "":
				case ev["type"] == "scanDone", ev["type"] == "accountChanged":
					opened.LibraryScanned(lib)
				case ev["type"] == "signedIn":
					opened.SignedIn(lib)
				case ev["type"] == "removed":
					if err := opened.DropLibrary(d.Ctx, lib); err != nil {
						log.Warnf("save: dropping the rules of removed library %s: %v", lib, err)
					}
				}
			}, library.TopicLibraries, library.TopicMarks)
			return nil
		},
		stop: func() {
			if r := runner.Swap(nil); r != nil {
				r.Close()
			}
		},
	})
}

// followMetered keeps store at whether the connection is metered. It doesn't
// wait for the first answer, as NetworkManager may take seconds.
func followMetered(ctx context.Context, watch func(context.Context, func(bool)) bool, store func(bool)) {
	go func() {
		// Changes report themselves, so only a metered start needs storing.
		if watch(ctx, store) {
			store(true)
		}
	}()
}
