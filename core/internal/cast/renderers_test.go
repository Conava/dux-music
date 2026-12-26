package cast

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// What the helper reports for each kind of device, as it sends it.
const speakersLine = `{"event":"state","noCast":null,"session":null,"devices":[
{"id":"chromecast:1","name":"Living room TV","model":"Chromecast","protocol":"chromecast","protocols":["chromecast"]},
{"id":"sonos:RINCON_1","name":"Living room + Hallway","model":"Sonos One","protocol":"sonos","protocols":["sonos"],"speakers":2},
{"id":"dlna:2","name":"Study receiver","model":"AVR","protocol":"dlna","protocols":["dlna"]}]}`

func TestCastToEachKindOfDevice(t *testing.T) {
	var state event
	require.NoError(t, json.Unmarshal([]byte(speakersLine), &state))
	for _, tc := range []struct {
		device string
		// fed: the helper on this computer passes a server's stream on.
		fed bool
	}{{"chromecast:1", false}, {"sonos:RINCON_1", true}, {"dlna:2", true}} {
		t.Run(tc.device, func(t *testing.T) {
			b, pl, commands := newBridge(t, "9")
			var mu sync.Mutex
			var published []string
			b.cfg.Publish = func(topic string, data any) {
				line, _ := json.Marshal(data)
				mu.Lock()
				defer mu.Unlock()
				published = append(published, topic+" "+string(line))
			}
			pl.items = []player.Item{{UID: 1, Track: source.Track{Library: "srv", ID: "x", Title: "X"}}}
			require.NoError(t, b.Play(context.Background(), tc.device))
			require.Eventually(t, func() bool { return lastCmd(commands) == "queue" }, testenv.Wait, 10*time.Millisecond)
			c := commands()
			assert.Equal(t, tc.device, c[len(c)-1]["device"])
			assert.Contains(t, c[len(c)-1]["items"].([]any)[0].(map[string]any)["url"], "t=token", "the helper gets the stream")

			state.Session = &session{Kind: "media", Device: tc.device, Phase: "casting", PlayerState: "PLAYING", Owner: &owner{ID: clientID},
				Queue: []queueEntry{{Status: "ready", Source: "https://server/rest/stream?id=x&t=token"}}}
			b.mu.Lock()
			p := b.proc
			b.mu.Unlock()
			b.onEvent(p, state)

			assert.Equal(t, tc.fed, b.FedFromHere())
			assert.Equal(t, []Device{
				{ID: "chromecast:1", Name: "Living room TV", Model: "Chromecast", Protocol: "chromecast"},
				{ID: "sonos:RINCON_1", Name: "Living room + Hallway", Model: "Sonos One", Protocol: "sonos", Speakers: 2},
				{ID: "dlna:2", Name: "Study receiver", Model: "AVR", Protocol: "dlna"},
			}, b.Devices())
			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, published)
			assert.NotContains(t, strings.Join(published, "\n"), "token", "stream addresses stay out of what clients get")
		})
	}
}

// A device that can't be reached is named, one that fails later is not.
func TestTheErrorNamesADeviceThatDidntConnect(t *testing.T) {
	for phase, want := range map[string]string{"starting": "dlna:2", "authorizing": "dlna:2", "casting": ""} {
		t.Run(phase, func(t *testing.T) {
			b, _, commands := newBridge(t, "9")
			require.NoError(t, b.Play(context.Background(), "dlna:2"))
			require.Eventually(t, func() bool { return lastCmd(commands) == "queue" }, testenv.Wait, 10*time.Millisecond)
			b.mu.Lock()
			p := b.proc
			b.mu.Unlock()
			b.onEvent(p, event{Event: "state", Session: &session{Device: "dlna:2", Phase: phase, Owner: &owner{ID: clientID}}})
			b.onEvent(p, event{Event: "error", Code: "deviceLost"})
			require.NotNil(t, b.Status().Error)
			assert.Equal(t, want, b.Status().Error.Device)
		})
	}
}
