package main

import (
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/playreport"
	"github.com/Conava/dux-music/core/internal/source"
)

// Tells a service what is played of its own tracks while reportPlays is on.
func init() {
	addFeature(feature{register: func(*ipc.Registry, *daemon) {}, start: func(d *daemon) error {
		r := playreport.New(playreport.Config{
			Dir:     d.StateDir,
			Enabled: func() bool { return d.Settings.Get().ReportPlays },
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
		})
		go r.Run(d.Ctx)
		d.Bus.On(d.Ctx, func(_ string, data any) {
			switch v := data.(type) {
			case player.Status:
				r.Status(v)
			case player.Position:
				r.Position(v)
			case map[string]any:
				if v["type"] == "accountChanged" {
					lib, _ := v["library"].(string)
					r.Forget(lib)
				}
			}
		}, player.TopicStatus, player.TopicPosition, library.TopicLibraries)
		return nil
	}})
}
