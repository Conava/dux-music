package main

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-go/portal"
	"github.com/godbus/dbus/v5"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/sandbox"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
)

const notifyTimeout = 3 * time.Second

// notifyStartFailure shows a desktop notification, since a daemon started
// from a launcher or keybind has no terminal to print its error to.
func notifyStartFailure(cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	title := "Dux Music couldn't start"
	if sandbox.InFlatpak() {
		notifyPortal(ctx, title, cause.Error())
		return
	}
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return
	}
	defer conn.Close()
	conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(ctx,
		"org.freedesktop.Notifications.Notify", 0,
		ipc.AppName, uint32(0), window.AppID, title, cause.Error(),
		[]string{}, map[string]dbus.Variant{
			"urgency":       dbus.MakeVariant(byte(2)),
			"desktop-entry": dbus.MakeVariant(window.AppID),
		}, int32(-1))
}

// notifyPortal goes through the notification portal, the only one a Flatpak
// may use. Its client takes no context, so ctx bounds only the wait; the
// connection closes once the call returns, or with the process.
func notifyPortal(ctx context.Context, title, body string) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return
		}
		defer conn.Close()
		client, err := portal.NewNotificationClient(conn)
		if err != nil {
			return
		}
		defer client.Close()
		_ = client.Add("start-failure", portal.Notification{Title: title, Body: body, Priority: portal.PriorityUrgent})
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
