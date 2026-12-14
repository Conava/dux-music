package main

import (
	"github.com/Conava/dux-player/core/internal/browsersession"
	"github.com/Conava/dux-player/core/internal/ipc"
)

// Online catalogs (search, recommendations, explore, radio) and the browser
// sign-in of session-based libraries.
func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			ipc.RegisterCatalog(r, &d.Deps)
			ipc.RegisterSignIn(r, &d.Deps, func() browsersession.Env { return browsersession.SystemEnv(d.Secrets) })
		},
	})
}
