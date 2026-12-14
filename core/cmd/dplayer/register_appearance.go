package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/Conava/dux-player/core/internal/ipc"
)

// The desktop's light/dark preference from the settings portal
// (org.freedesktop.appearance color-scheme: 0 no preference, 1 dark,
// 2 light), so the UI needn't ask D-Bus itself.
const (
	topicColorScheme = "colorScheme"
	portalDest       = "org.freedesktop.portal.Desktop"
	portalPath       = "/org/freedesktop/portal/desktop"
	portalSettings   = "org.freedesktop.portal.Settings"
)

func init() {
	// -1 until the portal answered.
	var scheme atomic.Int32
	scheme.Store(-1)
	radius := newWindowRadius()
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			r.Topics(topicColorScheme)
			r.Group("appearance", func(_ context.Context, w *ipc.ConnWriter, req ipc.Request) {
				if s := scheme.Load(); s >= 0 {
					w.Respond(req.ID, map[string]int32{"scheme": s})
					return
				}
				w.RespondError(req.ID, "the desktop portal didn't report a color scheme")
			}, ipc.MethodSpec{Name: "appearance.colorScheme", Desc: "Desktop light/dark preference: 0 none, 1 dark, 2 light", Read: true})
			r.Group("appearance", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
				v, err := radius.get(ctx)
				if err != nil {
					w.RespondError(req.ID, "the compositor reports no window radius: "+err.Error())
					return
				}
				w.Respond(req.ID, map[string]int{"radius": v})
			}, ipc.MethodSpec{Name: "appearance.windowRadius", Desc: "Window corner radius in px from Hyprland, read at daemon start", Read: true})
		},
		start: func(d *daemon) error {
			go watchColorScheme(d, &scheme)
			go radius.load(d.Ctx, func(ctx context.Context) (int, error) {
				v, err := readRounding(ctx, os.Getenv("HYPRLAND_INSTANCE_SIGNATURE"), runHyprctl)
				if err != nil {
					log.Infof("window radius: %v", err)
				}
				return v, err
			})
			return nil
		},
	})
}

func watchColorScheme(d *daemon, scheme *atomic.Int32) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		log.Infof("color scheme: no session bus: %v", err)
		return
	}
	defer conn.Close()
	set := func(v dbus.Variant) {
		// Read (portal v1) wraps the value in one more variant than ReadOne.
		if inner, ok := v.Value().(dbus.Variant); ok {
			v = inner
		}
		s, ok := v.Value().(uint32)
		if !ok || s > 2 || scheme.Swap(int32(s)) == int32(s) {
			return
		}
		d.Bus.Publish(topicColorScheme, map[string]uint32{"scheme": s})
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(portalPath), dbus.WithMatchInterface(portalSettings),
		dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, "org.freedesktop.appearance")); err != nil {
		log.Infof("color scheme: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(d.Ctx, 5*time.Second)
	var v dbus.Variant
	obj := conn.Object(portalDest, portalPath)
	err = obj.CallWithContext(ctx, portalSettings+".ReadOne", 0, "org.freedesktop.appearance", "color-scheme").Store(&v)
	if err != nil {
		err = obj.CallWithContext(ctx, portalSettings+".Read", 0, "org.freedesktop.appearance", "color-scheme").Store(&v)
	}
	cancel()
	if err != nil {
		log.Infof("color scheme: portal: %v", err)
	} else {
		set(v)
	}
	for {
		select {
		case <-d.Ctx.Done():
			return
		case sig, ok := <-signals:
			if !ok {
				return
			}
			if len(sig.Body) == 3 && sig.Body[0] == "org.freedesktop.appearance" && sig.Body[1] == "color-scheme" {
				if v, ok := sig.Body[2].(dbus.Variant); ok {
					set(v)
				}
			}
		}
	}
}

// windowRadius is Hyprland's corner radius, read once at daemon start. A
// request that comes before the read has finished waits for it.
type windowRadius struct {
	ready chan struct{}
	v     int
	err   error
}

func newWindowRadius() *windowRadius { return &windowRadius{ready: make(chan struct{})} }

// load runs once; ready closes after the result is stored, on every path.
func (r *windowRadius) load(ctx context.Context, read func(context.Context) (int, error)) {
	defer close(r.ready)
	r.v, r.err = read(ctx)
}

func (r *windowRadius) get(ctx context.Context) (int, error) {
	select {
	case <-r.ready:
		return r.v, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

const (
	hyprctlTimeout = 2 * time.Second
	hyprctlMaxOut  = 4 << 10
	maxRadius      = 64
)

// readRounding asks Hyprland for decoration:rounding. Without a Hyprland
// session (empty signature) it runs nothing.
func readRounding(ctx context.Context, signature string, run func(context.Context, []string) ([]byte, error)) (int, error) {
	if signature == "" {
		return 0, errors.New("not running under Hyprland")
	}
	out, err := run(ctx, []string{"hyprctl", "-j", "getoption", "decoration:rounding"})
	if err != nil {
		return 0, err
	}
	return parseRounding(out)
}

// parseRounding reads the int field of hyprctl's getoption reply, clamped
// to a sane corner radius.
func parseRounding(out []byte) (int, error) {
	var reply struct {
		Int *int `json:"int"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return 0, fmt.Errorf("hyprctl reply: %w", err)
	}
	if reply.Int == nil {
		return 0, errors.New("hyprctl reply has no int value")
	}
	return min(max(*reply.Int, 0), maxRadius), nil
}

// limited keeps at most hyprctlMaxOut bytes and drops the rest.
type limited struct{ bytes.Buffer }

func (l *limited) Write(b []byte) (int, error) {
	if room := hyprctlMaxOut - l.Len(); room > 0 {
		l.Buffer.Write(b[:min(len(b), room)])
	}
	return len(b), nil
}

func runHyprctl(ctx context.Context, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hyprctlTimeout)
	defer cancel()
	var out limited
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w", argv[0], err)
	}
	return out.Bytes(), nil
}
