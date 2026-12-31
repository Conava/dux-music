// Package inhibit keeps the computer from suspending, through logind or the
// desktop portal. The screen may still turn off.
package inhibit

import (
	"context"
	"errors"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

const (
	logindName    = "org.freedesktop.login1"
	logindPath    = dbus.ObjectPath("/org/freedesktop/login1")
	logindManager = "org.freedesktop.login1.Manager"
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalInhibit = "org.freedesktop.portal.Inhibit"
	requestIface  = "org.freedesktop.portal.Request"
	suspendFlag   = uint32(4)
	callTimeout   = 5 * time.Second
	reason        = "Playing music"
)

// Locker takes one suspend lock; release gives it back. The lock also ends
// with the process: logind's is a file descriptor, the portal's lives as long
// as the bus connection.
type Locker func(ctx context.Context) (release func(), err error)

// Find picks what is there. A Flatpak may only use the portal; elsewhere
// logind comes first, since portal backends without a session manager accept
// the call and do nothing. Either connection may be nil.
func Find(ctx context.Context, flatpak bool, system, session *dbus.Conn) (Locker, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if !flatpak && system != nil {
		var owned bool
		err := system.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, logindName).Store(&owned)
		if err == nil && owned {
			return logind(system), nil
		}
	}
	if session != nil {
		var v dbus.Variant
		err := session.Object(portalName, portalPath).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, portalInhibit, "version").Store(&v)
		if err == nil {
			return portal(session), nil
		}
	}
	return nil, errors.New("neither logind nor the inhibit portal is available")
}

func logind(conn *dbus.Conn) Locker {
	return func(ctx context.Context) (func(), error) {
		var fd dbus.UnixFD
		err := conn.Object(logindName, logindPath).CallWithContext(ctx, logindManager+".Inhibit", 0,
			"sleep", "Dux Music", reason, "block").Store(&fd)
		if err != nil {
			return nil, err
		}
		// A child that inherited it would hold the lock after the release.
		syscall.CloseOnExec(int(fd))
		return func() {
			if err := syscall.Close(int(fd)); err != nil {
				log.Warnf("release the suspend lock: %v", err)
			}
		}, nil
	}
}

func portal(conn *dbus.Conn) Locker {
	return func(ctx context.Context) (func(), error) {
		var handle dbus.ObjectPath
		err := conn.Object(portalName, portalPath).CallWithContext(ctx, portalInhibit+".Inhibit", 0,
			"", suspendFlag, map[string]dbus.Variant{"reason": dbus.MakeVariant(reason)}).Store(&handle)
		if err != nil {
			return nil, err
		}
		return func() {
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			defer cancel()
			if call := conn.Object(portalName, handle).CallWithContext(ctx, requestIface+".Close", 0); call.Err != nil {
				log.Warnf("release the suspend lock: %v", call.Err)
			}
		}, nil
	}
}

// Wanted says whether the computer has to stay awake: something plays here,
// or this computer feeds the device that plays.
func Wanted(on bool, st player.Status, feedsCast bool) bool {
	return on && st.State == player.StatePlaying && (!st.Casting || feedsCast)
}

// Keeper holds at most one lock.
type Keeper struct {
	lock    Locker
	mu      sync.Mutex
	release func()
	closed  bool
}

func NewKeeper(lock Locker) *Keeper { return &Keeper{lock: lock} }

// Set takes or releases the lock.
func (k *Keeper) Set(want bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case want && k.release == nil && !k.closed:
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		release, err := k.lock(ctx)
		if err != nil {
			log.Warnf("keep the computer awake: %v", err)
			return
		}
		k.release = release
	case !want && k.release != nil:
		k.release()
		k.release = nil
	}
}

// Close releases for good.
func (k *Keeper) Close() {
	k.Set(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
}
