package main

import (
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/duxlabs-dev/dux-music/core/internal/cast"
	"github.com/duxlabs-dev/dux-music/core/internal/inhibit"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/sandbox"
)

// No suspend while music plays, when the setting is on.
func init() {
	addFeatureFunc(func() feature {
		var keeper atomic.Pointer[inhibit.Keeper]
		return feature{
			register: func(*ipc.Registry, *daemon) {},
			start: func(d *daemon) error {
				d.CanStayAwake = func() bool { return keeper.Load() != nil }
				go keepAwake(d, &keeper)
				return nil
			},
			stop: func() {
				if k := keeper.Load(); k != nil {
					k.Close()
				}
			},
		}
	})
}

// keepAwake runs in the background: neither bus may be there.
func keepAwake(d *daemon, keeper *atomic.Pointer[inhibit.Keeper]) {
	system, err := dbus.ConnectSystemBus(dbus.WithContext(d.Ctx))
	if err != nil {
		log.Debugf("keep awake: no system bus: %v", err)
		system = nil
	}
	session, err := dbus.ConnectSessionBus(dbus.WithContext(d.Ctx))
	if err != nil {
		log.Debugf("keep awake: no session bus: %v", err)
		session = nil
	}
	lock, err := inhibit.Find(d.Ctx, sandbox.InFlatpak(), system, session)
	if err != nil {
		log.Infof("keep awake: %v", err)
		return
	}
	k := inhibit.NewKeeper(lock)
	keeper.Store(k)
	var st player.Status
	update := func() {
		b := castBridge.Load()
		k.Set(inhibit.Wanted(d.Settings.Get().KeepAwake, st, b != nil && b.FedFromHere()))
	}
	// One goroutine delivers all three, so st needs no lock.
	d.Bus.On(d.Ctx, func(topic string, data any) {
		if v, ok := data.(player.Status); ok && topic == player.TopicStatus {
			st = v
		}
		update()
	}, player.TopicStatus, cast.Topic, ipc.TopicSettings)
	// The settings page shows the row now, and the event reads the player's state.
	// Published from the player's loop, so it can't overtake a newer one.
	_ = d.Player.Snapshot(d.Ctx, func(now player.Status, _ player.QueueSnapshot) { d.Bus.Publish(player.TopicStatus, now) })
	ipc.PublishSettings(d.Deps)
}
