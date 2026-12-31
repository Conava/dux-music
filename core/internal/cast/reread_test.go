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

// A song that plays from another copy now is sent anew, not jumped to.
func TestRereadSendsTheQueueAgain(t *testing.T) {
	b, pl, commands := newBridge(t, "3")
	require.NoError(t, b.Play(context.Background(), "tv1"))
	queued := func(n int) func() bool {
		return func() bool {
			count := 0
			for _, c := range commands() {
				if c["cmd"] == "queue" {
					count++
				}
			}
			return count == n
		}
	}
	require.Eventually(t, queued(1), testenv.Wait, 10*time.Millisecond)
	pl.mu.Lock()
	items := pl.items
	pl.mu.Unlock()
	b.Reread()
	b.Load(items, 0, 0.5, false)
	assert.Eventually(t, queued(2), testenv.Wait, 10*time.Millisecond)
}

// A song with a copy goes to the device as that file.
func TestCastSendsTheCopy(t *testing.T) {
	b, pl, commands := newBridge(t, "3")
	pl.items = []player.Item{{UID: 7, Track: source.Track{Library: "copied", ID: "a", Title: "A"}}}
	require.NoError(t, b.Play(context.Background(), "tv1"))
	require.Eventually(t, func() bool { return lastCmd(commands) == "queue" }, testenv.Wait, 10*time.Millisecond)
	c := commands()
	item := c[len(c)-1]["items"].([]any)[0].(map[string]any)
	assert.Equal(t, "/music/copy.flac", item["path"])
	assert.Equal(t, "A", item["title"])
}

// Sending a paused queue anew, as after picking another copy, leaves it paused.
func TestRereadStaysPaused(t *testing.T) {
	b, pl, commands := newBridge(t, "3")
	require.NoError(t, b.Play(context.Background(), "tv1"))
	count := func(cmd string) int {
		n := 0
		for _, c := range commands() {
			if c["cmd"] == cmd {
				n++
			}
		}
		return n
	}
	playing := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.heard }
	require.Eventually(t, playing, testenv.Wait, 10*time.Millisecond)
	b.mu.Lock()
	b.sess.Paused = true
	b.mu.Unlock()
	pl.mu.Lock()
	items := pl.items
	pl.mu.Unlock()
	b.Reread()
	b.Load(items, 0, 3, false)
	require.Eventually(t, func() bool { return count("queue") == 2 }, testenv.Wait, 10*time.Millisecond)
	assert.Eventually(t, func() bool { return count("pause") == 1 }, testenv.Wait, 10*time.Millisecond)
}
