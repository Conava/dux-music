package main

import (
	"os"
	"strings"
	"sync/atomic"

	"github.com/Conava/dux-music/core/internal/artists"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/playlists"
)

// artistService is set once the artists feature started.
var artistService atomic.Pointer[artists.Service]

func init() {
	var svc *artists.Service
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) { artists.Register(r, func() *artists.Service { return svc }) },
		start: func(d *daemon) error {
			svc = artists.New(artists.Config{
				Get: d.Libraries.Get,
				Local: func() *playlists.Store {
					if p := localPlaylists.Load(); p != nil {
						return p.Store
					}
					return nil
				},
				Online:   func() bool { return d.Settings.Get().ArtistInfoOnline },
				Secrets:  d.Secrets,
				CacheDir: d.CacheDir,
				Version:  d.Version,
				Lang:     systemLanguage(),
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
	})
}

// systemLanguage is the two-letter language of the locale ("de_DE.UTF-8"),
// empty for the C and POSIX locales, "C.UTF-8" included.
func systemLanguage() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		l, _, _ := strings.Cut(os.Getenv(v), "_")
		l, _, _ = strings.Cut(l, ".")
		if l != "" && l != "C" && l != "POSIX" {
			return strings.ToLower(l)
		}
	}
	return ""
}
