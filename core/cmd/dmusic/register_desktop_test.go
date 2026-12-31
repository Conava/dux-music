package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/devices"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type heardDevices struct{ calls chan string }

func (h heardDevices) OnDeviceList(json.RawMessage)   { h.calls <- "list" }
func (h heardDevices) OnBackend()                     { h.calls <- "backend" }
func (h heardDevices) OnEqualizer(settings.Equalizer) {}
func (h heardDevices) ExtrasChanged()                 {}
func (h heardDevices) ExtraEnded()                    {}

// What the player announces reaches the devices service.
func TestDevicesHearTheBackendAndItsOutputs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := &daemon{Deps: ipc.Deps{Bus: ipc.NewBus(), Ctx: ctx}}
	h := heardDevices{make(chan string, 4)}
	followDevices(d, h)

	d.Bus.Publish(player.TopicBackend, player.BackendBuiltin)
	d.Bus.Publish(player.TopicAudioDevices, json.RawMessage("[]"))
	for _, want := range []string{"backend", "list"} {
		select {
		case got := <-h.calls:
			assert.Equal(t, want, got)
		case <-time.After(testenv.Wait):
			t.Fatal("not heard: " + want)
		}
	}
}

func TestFindOutput(t *testing.T) {
	outputs := []devices.Device{
		{ID: "default", Name: "System default", Available: true},
		{ID: "usb", Name: "Headphones", Available: true},
		{ID: "hdmi-1", Name: "Screen", Available: true},
		{ID: "hdmi-2", Name: "Screen", Available: true},
		{ID: "bt", Name: "Speaker"},
	}
	for name, want := range map[string]struct{ id, err string }{
		"headphones": {id: "usb"},
		"hdmi-2":     {id: "hdmi-2"},
		"Screen":     {err: "several outputs"},
		"Speaker":    {err: "not connected"},
		"Kitchen":    {err: "no output"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := findOutput(outputs, name)
			if want.err != "" {
				assert.ErrorContains(t, err, want.err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, want.id, got.ID)
		})
	}
}
