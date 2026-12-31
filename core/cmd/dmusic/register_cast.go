package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/cast"
	"github.com/duxlabs-dev/dux-music/core/internal/devices"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

// castBridge is also the devices feature's extra output. This file's init
// runs before register_desktop.go's (files initialize in name order), so
// the cast feature starts first.
var castBridge atomic.Pointer[cast.Bridge]

func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) { cast.Register(r, castBridge.Load) },
		start: func(d *daemon) error {
			b := cast.New(cast.Config{Ctx: d.Ctx, Player: d.Player, Libraries: d.Libraries,
				Publish: d.Bus.Publish, HasSubscriber: d.Bus.HasSubscriber, MarkPath: filepath.Join(d.StateDir, "casting")})
			castBridge.Store(b)
			go func() {
				if err := b.EndLeftover(d.Ctx); err != nil && d.Ctx.Err() == nil {
					log.Warnf("cast: can't stop the one an earlier run left: %v", err)
				}
			}()
			return nil
		},
		// A cast ends with the daemon, for a quit and a restart alike: the device
		// would play on with nothing here to stop it.
		stop: func() {
			if b := castBridge.Load(); b != nil {
				b.Close()
			}
		},
	})
}

// castOutputs puts the cast devices into the playback device list.
type castOutputs struct{ b *cast.Bridge }

const castPrefix = "cast:"

func (c castOutputs) Devices() []devices.Device {
	var out []devices.Device
	for _, d := range c.b.Devices() {
		out = append(out, devices.Device{ID: castPrefix + d.ID, Name: d.Name, Kind: "cast", Protocol: d.Protocol, Speakers: d.Speakers, Available: true})
	}
	return out
}

// Select casts to a device; "" (a local output picked again) stops the
// cast and plays on here from its position.
func (c castOutputs) Select(ctx context.Context, id string) error {
	if id == "" {
		return c.b.StopCast(ctx, true)
	}
	return c.b.Play(ctx, strings.TrimPrefix(id, castPrefix))
}

func (c castOutputs) Casting() bool { return c.b.Status().Casting }
