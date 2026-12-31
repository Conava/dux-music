package main

import (
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// fakeNetwork stands in for the kernel: the daemon's connections to this
// machine come from an address it can take away.
type fakeNetwork struct {
	events chan struct{}
	mu     sync.Mutex
	now    link.Network
}

// vpnNetwork replaces the daemon's view of the network until the test ends. It
// has to be there before the daemon starts.
func vpnNetwork(t *testing.T) *fakeNetwork {
	n := &fakeNetwork{events: make(chan struct{}, 1), now: network("10.8.0.2", "127.0.0.1", "10.8.0.2")}
	events, read := networkEvents, readNetwork
	networkEvents = func(context.Context) <-chan struct{} { return n.events }
	readNetwork = func() (link.Network, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.now, nil
	}
	t.Cleanup(func() { networkEvents, readNetwork = events, read })
	return n
}

func network(def string, local ...string) link.Network {
	n := link.Network{Default: link.Address{V4: netip.MustParseAddr(def)}, Local: map[netip.Addr]bool{}}
	for _, a := range local {
		n.Local[netip.MustParseAddr(a)] = true
	}
	return n
}

// vpnOff takes away the address every connection so far was made from, and
// leaves those connections as silent as they are then.
func (n *fakeNetwork) vpnOff(s *server) { n.move(s, "192.168.1.5") }

// move is vpnOff to an address of choice.
func (n *fakeNetwork) move(s *server, to string) {
	s.conns.Mute()
	n.mu.Lock()
	n.now = network(to, to)
	n.mu.Unlock()
	n.events <- struct{}{}
}

// soon is shorter than any time-out that would find a dead connection by itself.
const soon = 3 * time.Second

func (j *journey) trackID(lib, title string) string {
	j.Helper()
	for _, t := range j.tracks(lib) {
		if t.Title == title {
			return lib + ":" + t.ID
		}
	}
	j.Fatalf("no track %q", title)
	return ""
}

func TestJourneyAVPNGoesAwayWhileAServerPlays(t *testing.T) {
	net := vpnNetwork(t)
	j := newJourney(t)
	long := song{Title: "Long", Artist: "Cy", Album: "Tides", Track: 1, Seconds: 600}
	music := subsonicServer(j, long)
	lib := j.addServer(music, 1)
	j.do("player.play", params{"tracks": j.trackID(lib, "Long")})
	j.until("it plays", func() bool { return j.status().Position > 0.5 })
	asked := music.asked("/rest/stream")

	net.vpnOff(music)

	require.Eventually(t, func() bool { return music.asked("/rest/stream") > asked }, soon, 10*time.Millisecond,
		"the playing song is asked for again")
	at := j.status().Position
	require.Eventually(t, func() bool { return j.status().Position > at+1 }, soon, 10*time.Millisecond, "it goes on")
	assert.Equal(t, player.StatePlaying, j.status().State)
	// The server waits for a song that is still read when it closes.
	j.cmd("stop")
}

func TestJourneyTheNextSongStartsAfterAVPNWentAway(t *testing.T) {
	net := vpnNetwork(t)
	j := newJourney(t)
	songs := album("Cy", "Tides", 2)
	for i := range songs {
		songs[i].Seconds = 2
	}
	music := subsonicServer(j, songs...)
	lib := j.addServer(music, 2)
	// Nothing may have fetched the second song before it is picked.
	j.do("settings.set", params{"autoContinue": "off"})
	j.do("player.play", params{"tracks": j.trackID(lib, songs[0].Title)})
	// Read to its end, so that its connection waits in the pool.
	j.until("the first song is over", func() bool { return j.status().State == player.StateStopped || j.status().Position > 1.5 })

	net.vpnOff(music)
	// The watch settles first.
	time.Sleep(time.Second)

	picked := time.Now()
	j.do("player.play", params{"tracks": j.trackID(lib, songs[1].Title)})
	require.Eventually(t, func() bool {
		st := j.status()
		return st.Track != nil && st.Track.Title == songs[1].Title && st.Position > 0.5
	}, soon, 10*time.Millisecond, "the next song starts")
	assert.Less(t, time.Since(picked), soon, "without waiting for a dead connection")
}

// A server that takes long over its ping holds up neither the playing song nor
// the look at the next change.
func TestJourneyASilentPingHoldsNothingUp(t *testing.T) {
	net := vpnNetwork(t)
	j := newJourney(t)
	long := song{Title: "Long", Artist: "Cy", Album: "Tides", Track: 1, Seconds: 600}
	music := subsonicServer(j, long)
	lib := j.addServer(music, 1)
	j.do("player.play", params{"tracks": j.trackID(lib, "Long")})
	j.until("it plays", func() bool { return j.status().Position > 0.5 })
	music.hang(t, "/rest/ping")
	// The server waits for a song that is still read when it closes.
	defer j.cmd("stop")

	for _, to := range []string{"192.168.1.5", "192.168.7.9"} {
		asked := music.asked("/rest/stream")
		net.move(music, to)
		require.Eventually(t, func() bool { return music.asked("/rest/stream") > asked }, soon, 10*time.Millisecond,
			"the playing song is asked for again on %s", to)
		at := j.status().Position
		require.Eventually(t, func() bool { return j.status().Position > at+1 }, soon, 10*time.Millisecond, "it goes on")
	}
}
