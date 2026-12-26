package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/settings"
	"github.com/Conava/dux-music/core/internal/testenv"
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
