package sandbox

import (
	"context"
	"errors"

	"github.com/godbus/dbus/v5"
)

// SetAutostart asks the Background portal to start the daemon at login, or to
// stop doing so. The portal may ask the user first.
func SetAutostart(ctx context.Context, conn *dbus.Conn, on bool) error {
	token := newHandleToken()
	waiter, err := newResponseWaiter(conn, requestPath(conn, token))
	if err != nil {
		return err
	}
	defer waiter.close()
	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"autostart":    dbus.MakeVariant(on),
		"commandline":  dbus.MakeVariant([]string{"dmusic", "daemon"}),
	}
	var handle dbus.ObjectPath
	call := conn.Object(desktopBus, desktopPath).CallWithContext(ctx, "org.freedesktop.portal.Background.RequestBackground", 0, "", options)
	if err := call.Store(&handle); err != nil {
		return callFailure(ctx, err)
	}
	if err := waiter.redirect(handle); err != nil {
		return err
	}
	results, err := waiter.wait(ctx)
	if err != nil {
		return err
	}
	if granted, _ := results["autostart"].Value().(bool); on && !granted {
		return errors.New("the desktop didn't allow starting at login")
	}
	return nil
}
