package main

import (
	"path/filepath"

	"github.com/duxlabs-dev/dux-music/core/internal/browsersession"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

// Online catalogs (search, recommendations, explore, radio) and the browser
// sign-in of session-based libraries.
func init() {
	addFeatureFunc(func() feature {
		var windows *ipc.SignInWindows
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				ipc.RegisterCatalog(r, &d.Deps)
				env := func() browsersession.Env { return browsersession.SystemEnv(d.Secrets) }
				ipc.RegisterSignIn(r, &d.Deps, env)
				windows = ipc.RegisterSignInWindow(r, &d.Deps, env, func() string { return filepath.Join(d.DataDir, "signin") })
			},
			start: func(*daemon) error {
				windows.Start()
				return nil
			},
			stop: func() { windows.Stop() },
		}
	})
}
