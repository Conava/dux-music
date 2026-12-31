package cast

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// castingUnattended casts items from start to a device whose states the test
// makes, and returns once the queue is sent.
func castingUnattended(t *testing.T, start float64, one bool, items ...player.Item) (*Bridge, *proc, *fakePlayer, []map[string]any) {
	b, pl, _ := newBridge(t, "9")
	p := unattended()
	b.mu.Lock()
	b.proc, b.ready, b.protocol = p, make(chan struct{}), 9
	close(b.ready)
	b.mu.Unlock()
	pl.items = nil
	b.SetRepeatOne(one)
	require.NoError(t, b.Play(context.Background(), "chromecast:1"))
	b.Load(items, 0, start, one)
	var sent []map[string]any
	require.Eventually(t, func() bool {
		sent = append(sent, queuedCommands(p)...)
		return len(sentOnly(func() []map[string]any { return sent }, "queue")) > 0
	}, testenv.Wait, time.Millisecond)
	return b, p, pl, sent
}

func onDisk(uid uint64) player.Item {
	return player.Item{UID: uid, Track: source.Track{Library: "loc", ID: "a"}}
}

// publicHTTP is a track no receiver is given.
func publicHTTP(uid uint64) player.Item {
	return player.Item{UID: uid, Track: source.Track{Library: "plain", ID: "p"}}
}

func playingAt(index int) event {
	return event{Event: "state", Session: &session{Device: "chromecast:1", Phase: "casting", PlayerState: "PLAYING", Index: index, Owner: &owner{ID: clientID}}}
}

func TestTheStartPositionBelongsToItsSong(t *testing.T) {
	for name, tc := range map[string]struct {
		items []player.Item
		index int
		seeks []string
	}{
		"the queue starts on another song": {[]player.Item{publicHTTP(1), onDisk(2)}, 0, nil},
		"an index outside the queue":       {[]player.Item{onDisk(1)}, 1, []string{"seek"}},
	} {
		t.Run(name, func(t *testing.T) {
			b, p, _, _ := castingUnattended(t, 30, false, tc.items...)
			b.onEvent(p, playingAt(tc.index))
			got := queuedCommands(p)
			assert.Equal(t, tc.seeks, sentOnly(func() []map[string]any { return got }, "seek"))
		})
	}
}

// The stop entry plays once, also when the song asked for can't be cast.
func TestRepeatOneLooksAtTheSongTheReceiverStartsOn(t *testing.T) {
	_, _, _, sent := castingUnattended(t, 0, true, publicHTTP(1), onDisk(2))
	for _, c := range sent {
		if c["cmd"] == "queue" {
			assert.Nil(t, c["repeat"])
		}
	}
}

func TestAQueueTheDeviceMayNotOpenIsAFailedPick(t *testing.T) {
	b, pl, _ := newBridge(t, "9")
	pl.items = []player.Item{publicHTTP(1)}
	require.NoError(t, b.Play(context.Background(), "tv1"))
	require.Eventually(t, func() bool { _, detach := pl.seen(); return detach == 1 }, testenv.Wait, time.Millisecond)
	pl.mu.Lock()
	defer pl.mu.Unlock()
	assert.Equal(t, 1, pl.failed)
}
