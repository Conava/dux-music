package ipc

import "context"

// The window confirms that the question about online services was answered;
// settings.Allows says what waits for that.
func registerServices(r *Registry, d *Deps) {
	r.Group("services", func(ctx context.Context, w *ConnWriter, req Request) {
		if req.Method == "services.confirm" {
			next, err := d.Settings.Confirm()
			if err == nil {
				// the player takes some of it, as skipping parts without music
				_, err = applySettings(ctx, *d, next)
			}
			if err != nil {
				respondLocal(w, req.ID, err)
				return
			}
		}
		w.Respond(req.ID, map[string]bool{"seen": d.Settings.Get().ServicesSeen})
	},
		MethodSpec{Name: "services.seen", Desc: "Whether the notice about online services was confirmed", Read: true},
		MethodSpec{Name: "services.confirm", Desc: "Confirm the notice about online services; a new installation sends nothing before"},
	)
}
