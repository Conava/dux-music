package ipc

import "context"

// The window confirms that the notice about online services was seen; until
// then nothing is asked of ListenBrainz.
func registerServices(r *Registry, d *Deps) {
	r.Group("services", func(_ context.Context, w *ConnWriter, req Request) {
		if req.Method == "services.confirm" {
			if _, err := d.Settings.Confirm(); err != nil {
				respondLocal(w, req.ID, err)
				return
			}
			d.Bus.Publish(TopicSettings, settingsReply(*d))
		}
		w.Respond(req.ID, map[string]bool{"seen": d.Settings.Get().ServicesSeen})
	},
		MethodSpec{Name: "services.seen", Desc: "Whether the notice about online services was confirmed", Read: true},
		MethodSpec{Name: "services.confirm", Desc: "Confirm the notice about online services; similar artists are asked for only afterwards"},
	)
}
