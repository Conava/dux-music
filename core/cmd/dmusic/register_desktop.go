package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"
	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/cast"
	"github.com/Conava/dux-music/core/internal/devices"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/mpris"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/settings"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/winrules"
)

var equalizerCmd = &cobra.Command{
	Use:   "equalizer",
	Short: "Equalizer",
	Args:  cobra.NoArgs,
}

var equalizerImportCmd = &cobra.Command{
	Use:   "import <file>",
	Short: "Import a headphone correction (AutoEQ or Equalizer APO parametric file)",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		path, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		var reply map[string]any
		if err := call(true, "equalizer.import", map[string]any{"file": path}, &reply); err != nil {
			return err
		}
		if jsonOutput {
			return printJSON(reply)
		}
		fmt.Println("Correction imported")
		return nil
	},
}

func init() {
	equalizerCmd.AddCommand(equalizerImportCmd)
	rootCmd.AddCommand(equalizerCmd)
	addFeature(feature{register: func(*ipc.Registry, *daemon) {}, start: startMpris})

	addFeatureFunc(func() feature {
		var current atomic.Pointer[devices.Service]
		return feature{
			register: func(r *ipc.Registry, d *daemon) { devices.Register(r, current.Load) },
			start: func(d *daemon) error {
				var extra devices.Extra
				if b := castBridge.Load(); b != nil {
					extra = castOutputs{b}
				}
				dev := devices.New(d.Player, d.ConfigDir, filepath.Join(appPaths.SocketDir(), ipc.AppName), d.Settings.Get().Equalizer, extra,
					func(st devices.State) { d.Bus.Publish(devices.Topic, st) })
				current.Store(dev)
				d.Settings.SetOutput(func() string {
					ctx, cancel := context.WithTimeout(d.Ctx, 10*time.Second)
					defer cancel()
					return dev.EQOutput(ctx)
				})
				followDevices(d, dev)
				go dev.Run(d.Ctx)
				return nil
			},
		}
	})

	addFeatureFunc(func() feature {
		var wr *winrules.Service
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				winrules.Register(r, func() *winrules.Service { return wr }, func(st winrules.Status) { d.Bus.Publish(winrules.Topic, st) })
			},
			start: func(d *daemon) error {
				wr = winrules.New(d.ConfigDir)
				go func() {
					st, err := wr.Seed(d.Ctx)
					if err != nil {
						log.Warnf("open floating: %v", err)
					}
					d.Bus.Publish(winrules.Topic, st)
				}()
				return nil
			},
		}
	})
}

// deviceEvents is what the devices service hears of the rest of the daemon.
type deviceEvents interface {
	OnDeviceList(json.RawMessage)
	OnBackend()
	OnEqualizer(settings.Equalizer)
	ExtrasChanged()
	ExtraEnded()
}

func followDevices(d *daemon, dev deviceEvents) {
	casting := false
	d.Bus.On(d.Ctx, func(topic string, data any) {
		switch topic {
		case player.TopicAudioDevices:
			dev.OnDeviceList(data.(json.RawMessage))
		case player.TopicBackend:
			dev.OnBackend()
		case ipc.TopicSettings:
			// The equalizer runs in the devices' PipeWire path, not in mpv.
			dev.OnEqualizer(d.Settings.Get().Equalizer)
		case cast.Topic:
			// A cast that ends by itself hands the selection back to the
			// local one; every cast event may carry a new device list.
			dev.ExtrasChanged()
			st := data.(cast.Status)
			if casting && !st.Casting {
				dev.ExtraEnded()
			}
			casting = st.Casting
		}
	}, player.TopicAudioDevices, player.TopicBackend, ipc.TopicSettings, cast.Topic)
}

// startMpris connects in the background: no session bus only costs media
// keys and the shell's media widget.
func startMpris(d *daemon) error {
	go func() {
		conn, err := dbus.ConnectSessionBus(dbus.WithContext(d.Ctx))
		if err != nil {
			log.Warnf("mpris: no session bus: %v", err)
			return
		}
		go func() {
			<-d.Ctx.Done()
			conn.Close()
		}()
		srv, err := mpris.Start(d.Ctx, conn, mpris.Config{
			Player: d.Player,
			Cover:  func(ctx context.Context, t source.Track) (string, error) { return cover(ctx, d, t) },
			SetRate: func(ctx context.Context, rate float64) error {
				_, err := ipc.SetSettings(ctx, d.Deps, map[string]any{"speed": rate})
				return err
			},
			Raise: func() { raiseWindow(d, "mpris raise") },
			Quit:  d.Quit,
		})
		if err != nil {
			log.Warnf("mpris: %v", err)
			return
		}
		d.Bus.On(d.Ctx, func(_ string, data any) {
			switch v := data.(type) {
			case player.Status:
				srv.Update(v)
			case player.Position:
				srv.UpdatePosition(v.Position, v.Speed)
			}
		}, player.TopicStatus, player.TopicPosition)
		if st, err := d.Player.Status(d.Ctx); err == nil {
			srv.Update(st)
		}
	}()
	return nil
}

func cover(ctx context.Context, d *daemon, t source.Track) (string, error) {
	src, err := d.Libraries.Get(t.Library)
	if err != nil {
		return "", err
	}
	c, ok := src.(source.CoverArt)
	if !ok {
		return "", nil
	}
	return c.Cover(ctx, t.CoverID, 512)
}
