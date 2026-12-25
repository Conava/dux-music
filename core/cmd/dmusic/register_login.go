package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/Conava/dux-music/core/internal/autostart"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/sandbox"
)

// portalAskTimeout bounds a permission question the desktop leaves open.
// Playback commands wait behind the settings change meanwhile.
const portalAskTimeout = 30 * time.Second

// Start at login: the daemon alone, so no window opens.
func init() {
	addFeature(feature{
		register: func(*ipc.Registry, *daemon) {},
		start: func(d *daemon) error {
			if sandbox.InFlatpak() {
				d.SetStartAtLogin = portalAutostart
				return nil
			}
			entry, err := loginEntry()
			if err != nil {
				log.Warnf("start at login: %v", err)
				return nil
			}
			d.SetStartAtLogin = func(_ context.Context, on bool) error { return entry.Set(on) }
			followLoginEntry(d, entry)
			return nil
		},
	})
}

func loginEntry() (autostart.Entry, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return autostart.Entry{}, err
	}
	program, err := autostart.Program()
	return autostart.Entry{Dir: filepath.Join(config, "autostart"), Exec: program}, err
}

// followLoginEntry matches the setting and the entry at start: a removed entry
// turns the setting off, and one that is there gets the program's current path.
func followLoginEntry(d *daemon, entry autostart.Entry) {
	if !d.Settings.Get().StartAtLogin {
		return
	}
	if entry.Present() {
		if err := entry.Set(true); err != nil {
			log.Warnf("start at login: %v", err)
		}
		return
	}
	if _, err := d.Settings.Set(map[string]any{"startAtLogin": false}); err != nil {
		log.Warnf("start at login: %v", err)
	}
}

func portalAutostart(ctx context.Context, on bool) error {
	ctx, cancel := context.WithTimeout(ctx, portalAskTimeout)
	defer cancel()
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	return sandbox.SetAutostart(ctx, conn, on)
}
