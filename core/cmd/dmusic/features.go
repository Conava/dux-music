package main

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/searches"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/sysvol"
)

// daemon is what a feature gets: the core services, the daemon's context
// (cancelled at shutdown) and its directories.
type daemon struct {
	ipc.Deps
	features                     []feature
	ConfigDir, DataDir, StateDir string
	Secrets                      *keyring.Store
	// Mixer drives the system volume; nil without wpctl.
	Mixer *sysvol.Mixer
	// Meter reads audio through ffmpeg; unavailable without it.
	Meter *loudness.Meter
	// Intro is where a music video's part without music at the start ends.
	Intro func(context.Context, source.Track) float64
	// Metered watches whether the connection is metered.
	Metered *library.MeteredWatch
	// PipeWire says whether the PipeWire tools were found at startup.
	PipeWire bool
	// proxies follows the proxy setting and holds its password.
	proxies *proxySetup
	// Searches are the search field's recent ones, opened at start.
	Searches *searches.Recent
	// ready closes once every start has returned; it may never, when one hangs.
	ready <-chan struct{}
	// onNetwork runs after the network changed, before the player reconnects,
	// so none of them waits for a server; starts add to it.
	onNetwork []func()
}

// started waits until every start has returned, false when the daemon stops
// before that. Starts write to d.Deps, so work in the background that copies it
// waits here first.
func (d *daemon) started() bool {
	select {
	case <-d.ready:
		return true
	case <-d.Ctx.Done():
		return false
	}
}

// feature is one register_<name>.go file's contribution. register also runs
// in the CLI with an empty daemon (`dmusic ipc list`, completion), so it may
// store d but never read it. start runs once the core services are up;
// requests wait until every start has returned. stop runs at shutdown, before
// the library closes, and returns within a few seconds.
type feature struct {
	register func(r *ipc.Registry, d *daemon)
	start    func(d *daemon) error
	stop     func()
}

var features []func() feature

func addFeature(f feature) { addFeatureFunc(func() feature { return f }) }

// addFeatureFunc adds a feature with state of its own, which build makes anew
// for each start: tests start several daemons in one process.
func addFeatureFunc(build func() feature) { features = append(features, build) }

func newRegistry(d *daemon) *ipc.Registry {
	r := ipc.NewRegistry()
	d.features = nil
	for _, build := range features {
		f := build()
		f.register(r, d)
		d.features = append(d.features, f)
	}
	return r
}
