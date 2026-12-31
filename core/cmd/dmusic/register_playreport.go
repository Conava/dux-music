package main

import (
	"context"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/playreport"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const topicPlayReport = "playreport"

// Tells a service what is played of its own tracks while reportPlays is on.
func init() {
	addFeatureFunc(func() feature {
		// Set by start, which every request waits for.
		var r *playreport.Reporter
		return feature{register: func(reg *ipc.Registry, _ *daemon) {
			reg.Topics(topicPlayReport)
			reg.Group("playreport", func(_ context.Context, w *ipc.ConnWriter, req ipc.Request) { w.Respond(req.ID, r.Notice()) },
				ipc.MethodSpec{Name: "playreport.status", Desc: "Why reporting plays rests or was turned off", Read: true})
		}, start: func(d *daemon) error {
			r = playreport.New(playreport.Config{
				Dir:     d.StateDir,
				Enabled: func() bool { return d.Settings.Get().Allows(settings.PlayReports) },
				Reporter: func(lib string) (source.PlayReporter, bool) {
					src, err := d.Libraries.Get(lib)
					if err != nil || !slices.Contains(source.Capabilities(src), source.CapReportPlays) {
						return nil, false
					}
					rep, ok := src.(source.PlayReporter)
					return rep, ok
				},
				SwitchOff: func() {
					if _, err := ipc.SetSettings(d.Ctx, d.Deps, map[string]any{"reportPlays": false}); err != nil {
						log.Warnf("play report: turn it off: %v", err)
					}
				},
				Changed: func(n playreport.Notice) { d.Bus.Publish(topicPlayReport, n) },
			})
			go r.Run(d.Ctx)
			d.Bus.On(d.Ctx, func(topic string, data any) {
				switch v := data.(type) {
				case player.Status:
					r.Status(v)
				case player.Position:
					r.Position(v)
				case map[string]any:
					lib, _ := v["library"].(string)
					switch {
					case topic == ipc.TopicSettings:
						if s, ok := v["settings"].(settings.Settings); ok {
							r.Switch(s.Allows(settings.PlayReports))
						}
					case v["type"] == "accountChanged":
						r.Forget(lib)
					case v["type"] == "signedIn":
						r.SignedIn(lib)
					}
				}
			}, player.TopicStatus, player.TopicPosition, library.TopicLibraries, ipc.TopicSettings)
			return nil
		}}
	})
}
