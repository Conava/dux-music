package main

import (
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/lastfm"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/scrobble"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// scrobbler is set once scrobbling has started.
var scrobbler atomic.Pointer[scrobble.Service]

func init() {
	addFeatureFunc(func() feature {
		var svc *scrobble.Service
		var drain func()
		return feature{
			register: func(r *ipc.Registry, d *daemon) { scrobble.Register(r, func() *scrobble.Service { return svc }) },
			start: func(d *daemon) error {
				svc = scrobble.New(d.Ctx, scrobble.Config{ConfigDir: d.ConfigDir, StateDir: d.StateDir, Version: d.Version,
					Libraries: d.Libraries, Secrets: d.Secrets, Publish: d.Bus.Publish, Counted: d.Libraries.PlayCounted,
					LastFMKey: lastfm.APIKey, LastFMSecret: lastfm.APISecret})
				scrobbler.Store(svc)
				d.onNetwork = append(d.onNetwork, func() { go svc.Flush() })
				d.Bus.On(d.Ctx, func(_ string, data any) {
					switch v := data.(type) {
					case player.Status:
						svc.PlayerStatus(v)
					case player.Position:
						svc.Position(v.Position)
					case player.Played:
						svc.Played(v.Track, time.Unix(v.PlayedAt, 0))
					}
				}, player.TopicStatus, player.TopicPosition, player.TopicPlayed)
				// Plays held back while a library's server wasn't to be sent to.
				d.Bus.On(d.Ctx, func(_ string, data any) {
					if ev, ok := data.(map[string]any); ok && ev["type"] == "changed" {
						go svc.Flush()
					}
				}, library.TopicLibraries)
				drain = heartReactions(d.Bus, svc.Heart)
				return nil
			},
			stop: func() {
				if drain != nil {
					drain()
				}
			},
		}
	})
}

// heartReactions passes on the hearts set or removed on tracks in the app.
// Imports and syncs publish no reaction.
func heartReactions(bus *ipc.Bus, heart func(library, id string, loved bool)) (drain func()) {
	return bus.Keep(func(_ string, data any) {
		if r, ok := data.(ipc.Reaction); ok && r.Kind == source.ItemTrack && r.Favorite != nil {
			heart(r.Library, r.ID, *r.Favorite)
		}
	}, ipc.TopicReaction)
}
