package main

import (
	"sync/atomic"

	"github.com/duxlabs-dev/dux-music/core/internal/artists"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// artistService is set once the artists feature started.
var artistService atomic.Pointer[artists.Service]

func init() {
	addFeatureFunc(func() feature {
		var svc *artists.Service
		return feature{
			register: func(r *ipc.Registry, d *daemon) { artists.Register(r, func() *artists.Service { return svc }) },
			stop: func() {
				if svc != nil {
					svc.Close()
				}
			},
			start: func(d *daemon) error {
				svc = artists.New(artists.Config{
					Get:    d.Libraries.Get,
					Stored: d.Libraries.Store().ArtistCover,
					Local: func() *playlists.Store {
						if p := localPlaylists.Load(); p != nil {
							return p.Store
						}
						return nil
					},
					Online:   func() bool { return d.Settings.Get().Allows(settings.ArtistInfo) },
					Secrets:  d.Secrets,
					CacheDir: d.CacheDir,
					Version:  d.Version,
					Lang:     source.SystemLanguage(),
					Publish:  d.Bus.Publish,
				})
				artistService.Store(svc)
				d.Bus.On(d.Ctx, func(_ string, data any) {
					if m, ok := data.(map[string]string); ok {
						svc.Invalidate(m["library"], m["id"])
					}
				}, ipc.TopicPlaylists)
				return nil
			},
		}
	})
}
