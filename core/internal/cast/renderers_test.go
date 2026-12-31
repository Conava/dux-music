package cast

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// What the helper reports for each kind of device, as it sends it.
const speakersLine = `{"event":"state","noCast":null,"session":null,"devices":[
{"id":"chromecast:1","name":"Living room TV","model":"Chromecast","protocol":"chromecast","protocols":["chromecast"]},
{"id":"sonos:RINCON_1","name":"Living room + Hallway","model":"Sonos One","protocol":"sonos","protocols":["sonos"],"speakers":2},
{"id":"dlna:2","name":"Study receiver","model":"AVR","protocol":"dlna","protocols":["dlna"]},
{"id":"airplay:4","name":"Bedroom TV","model":"TV","protocol":"dlna","protocols":["airplay","dlna"]},
{"id":"airplay:3","name":"Office speaker","model":"HomePod","protocol":"airplay","protocols":["airplay"]}]}`

func TestCastToEachKindOfDevice(t *testing.T) {
	var state event
	require.NoError(t, json.Unmarshal([]byte(speakersLine), &state))
	for _, tc := range []struct {
		device string
		// fed: the helper on this computer passes a server's stream on.
		fed bool
	}{{"chromecast:1", false}, {"sonos:RINCON_1", true}, {"dlna:2", true}, {"airplay:4", true}} {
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
			answered(t, b)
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
				{ID: "airplay:4", Name: "Bedroom TV", Model: "TV", Protocol: "dlna"},
			}, b.Devices())

			state.Devices = nil
			b.onEvent(p, state)
			assert.Equal(t, tc.fed, b.FedFromHere(), "also once it has left the list")
			require.NoError(t, json.Unmarshal([]byte(speakersLine), &state))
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
			b, _, _ := newBridge(t, "9")
			require.NoError(t, b.Play(context.Background(), "dlna:2"))
			answered(t, b)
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

// heldLibs answers a lookup once it is let go.
type heldLibs struct {
	fakeLibs
	asked, letGo chan struct{}
}

func (h heldLibs) Stream(ctx context.Context, ref source.Ref) (player.Stream, error) {
	select {
	case h.asked <- struct{}{}:
	default:
	}
	select {
	case <-h.letGo:
	case <-ctx.Done():
		return player.Stream{}, ctx.Err()
	}
	return h.fakeLibs.Stream(ctx, ref)
}

func sentOnly(commands func() []map[string]any, names ...string) (got []string) {
	for _, c := range commands() {
		name := fmt.Sprint(c["cmd"])
		if slices.Contains(names, name) {
			if d, ok := c["device"]; ok {
				name += " " + fmt.Sprint(d)
			}
			got = append(got, name)
		}
	}
	return got
}

func TestTheLastDevicePickedGetsTheCast(t *testing.T) {
	ctx := context.Background()
	t.Run("picked while the streams are looked up", func(t *testing.T) {
		b, pl, commands := newBridge(t, "9")
		libs := heldLibs{asked: make(chan struct{}, 1), letGo: make(chan struct{})}
		b.cfg.Libraries = libs
		require.NoError(t, b.Play(ctx, "chromecast:1"))
		<-libs.asked
		require.NoError(t, b.Play(ctx, "sonos:2"))
		require.NoError(t, b.Play(ctx, "dlna:3"))
		close(libs.letGo)
		require.Eventually(t, func() bool { u, _ := pl.seen(); return len(u) > 0 }, testenv.Wait, 10*time.Millisecond, "the player follows")
		assert.Equal(t, []string{"queue dlna:3"}, sentOnly(commands, "queue", "move", "stop"))
	})
	t.Run("picked while the first one plays", func(t *testing.T) {
		b, pl, commands := newBridge(t, "9")
		require.NoError(t, b.Play(ctx, "chromecast:1"))
		require.Eventually(t, func() bool { u, _ := pl.seen(); return len(u) > 0 }, testenv.Wait, 10*time.Millisecond)
		require.NoError(t, b.Play(ctx, "dlna:3"))
		require.Eventually(t, func() bool { return b.Status().Session != nil && b.Status().Session.Device == "dlna:3" }, testenv.Wait, 10*time.Millisecond)
		assert.Equal(t, []string{"queue chromecast:1", "stop", "queue dlna:3"}, sentOnly(commands, "queue", "move", "stop"))
		c := commands()
		last := slices.IndexFunc(c, func(m map[string]any) bool { return m["cmd"] == "queue" && m["device"] == "dlna:3" })
		assert.Len(t, c[last]["items"], 1, "it goes on with the second song, the one that played")
		require.Eventually(t, func() bool { return lastCmd(commands) == "seek" }, testenv.Wait, 10*time.Millisecond, "at the same position")
		_, detach := pl.seen()
		assert.Zero(t, detach, "the cast went on")
		assert.True(t, b.Status().Casting)
	})
	t.Run("picked while the first one is still connecting", func(t *testing.T) {
		b, pl, commands := newBridge(t, "9")
		b.mu.Lock()
		b.cfg.Find = func() string { return "" }
		p := unattended()
		b.proc, b.ready, b.protocol = p, make(chan struct{}), 9
		close(b.ready)
		b.mu.Unlock()
		commands = func() []map[string]any { return queuedCommands(p) }
		connecting := func(device string) event {
			return event{Event: "state", Session: &session{Device: device, Phase: "starting", Owner: &owner{ID: clientID}}}
		}
		sent := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.sent) > 0 }
		require.NoError(t, b.Play(ctx, "chromecast:1"))
		require.Eventually(t, sent, testenv.Wait, time.Millisecond)
		b.onEvent(p, connecting("chromecast:1"))
		commands()

		require.NoError(t, b.Play(ctx, "sonos:2"))
		b.onEvent(p, connecting("chromecast:1"))
		b.onEvent(p, event{Event: "error", Code: "deviceLost"}) // the first one's, it no longer matters
		assert.Equal(t, []string{"stop"}, sentOnly(commands, "queue", "move", "stop"), "one device at a time")
		st := b.Status()
		assert.True(t, st.Casting)
		assert.Nil(t, st.Session, "not the first device's")
		assert.Nil(t, st.Error)
		b.onEvent(p, event{Event: "state"})
		require.Eventually(t, sent, testenv.Wait, time.Millisecond)
		assert.Equal(t, []string{"queue sonos:2"}, sentOnly(commands, "queue", "move", "stop"))
		b.onEvent(p, event{Event: "error", Code: "deviceLost"})
		assert.False(t, b.Status().Casting)
		assert.Equal(t, "sonos:2", b.Status().Error.Device)
		_, detach := pl.seen()
		assert.Equal(t, 1, detach)
	})
}

// The helper's list can lack the device for a while, such as during a search.
func TestTheComputerStaysAwakeForADeviceThatIsntListed(t *testing.T) {
	b, pl, commands := newBridge(t, "9")
	pl.items = []player.Item{{UID: 1, Track: source.Track{Library: "srv", ID: "x"}}}
	require.NoError(t, b.Play(context.Background(), "dlna:2"))
	require.Eventually(t, func() bool { return lastCmd(commands) == "queue" }, testenv.Wait, 10*time.Millisecond)
	assert.True(t, b.FedFromHere())
}

// A pause during the change to another device reaches the new one.
func TestAPauseWhileTheCastChangesDevices(t *testing.T) {
	playing := func(device, state string) event {
		return event{Event: "state", Session: &session{Device: device, Phase: "casting", PlayerState: state, Owner: &owner{ID: clientID}}}
	}
	connecting := event{Event: "state", Session: &session{Device: "dlna:3", Phase: "starting", Owner: &owner{ID: clientID}}}
	pause := func(b *Bridge) { b.SetPaused(true) }
	for name, tc := range map[string]struct {
		leaving, connecting func(*Bridge)
		want                []string
	}{
		"while the first one ends":      {pause, nil, []string{"stop", "queue dlna:3", "pause"}},
		"while the second one connects": {nil, pause, []string{"stop", "queue dlna:3", "pause"}},
		"and taken back":                {pause, func(b *Bridge) { b.SetPaused(false) }, []string{"stop", "queue dlna:3"}},
	} {
		t.Run(name, func(t *testing.T) {
			b, pl, _ := newBridge(t, "9")
			p := unattended()
			b.mu.Lock()
			b.proc, b.ready, b.protocol = p, make(chan struct{}), 9
			close(b.ready)
			b.mu.Unlock()
			sent := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.sent) > 0 }
			require.NoError(t, b.Play(context.Background(), "chromecast:1"))
			require.Eventually(t, sent, testenv.Wait, time.Millisecond)
			b.onEvent(p, playing("chromecast:1", "PLAYING"))
			queuedCommands(p)

			require.NoError(t, b.Play(context.Background(), "dlna:3"))
			if tc.leaving != nil {
				tc.leaving(b)
			}
			b.onEvent(p, event{Event: "state"})
			require.Eventually(t, sent, testenv.Wait, time.Millisecond)
			b.onEvent(p, connecting)
			if tc.connecting != nil {
				tc.connecting(b)
			}
			b.onEvent(p, connecting)
			b.onEvent(p, playing("dlna:3", "PLAYING"))
			b.onEvent(p, playing("dlna:3", "PLAYING"))
			got := queuedCommands(p)
			assert.Equal(t, tc.want, sentOnly(func() []map[string]any { return got }, "queue", "stop", "pause", "resume"))
			paused := len(tc.want) == 3
			pl.mu.Lock()
			assert.Equal(t, paused, pl.pausedAt[len(pl.pausedAt)-3], "the player shows it while the device connects")
			pl.mu.Unlock()

			b.onEvent(p, playing("dlna:3", "PAUSED"))
			b.SetPaused(false)
			got = queuedCommands(p)
			assert.Equal(t, []string{"resume"}, sentOnly(func() []map[string]any { return got }, "pause", "resume"), "from then on at once")
		})
	}
}

// queuedCommands takes what was sent to a helper that doesn't run.
func queuedCommands(p *proc) (out []map[string]any) {
	for {
		select {
		case line, ok := <-p.out:
			if !ok {
				return out
			}
			var c map[string]any
			_ = json.Unmarshal(line, &c)
			out = append(out, c)
		default:
			return out
		}
	}
}
