package player

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// queuedEvent waits, on the loop, until mpv has sent an event the player
// hasn't read yet.
func queuedEvent(p *Player, match func(message) bool, count int) bool {
	c := p.proc.conn
	for deadline := time.Now().Add(testenv.Wait); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		n := 0
		for _, m := range c.events {
			if match(m) {
				n++
			}
		}
		c.mu.Unlock()
		if n >= count {
			return true
		}
	}
	return false
}

// racePlayer plays a..f on a real mpv and returns once a is running and b is
// lined up.
func racePlayer(t *testing.T) (*Player, context.Context, pathResolver) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], 1.5)
	}
	p := New(Config{Binary: mpv, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: DefaultOptions()})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "d", "e", "f"), 0, Origin{Kind: "adhoc"}))
	require.Eventually(t, func() bool {
		ready := false
		_ = p.do(ctx, func(context.Context) error { ready = p.loaded && p.nextEntry != 0; return nil })
		return ready
	}, testenv.Wait, 5*time.Millisecond)
	return p, ctx, res
}

func waitStopped(t *testing.T, ctx context.Context, p *Player) string {
	t.Helper()
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.State == StateStopped
	}, testenv.Wait, 20*time.Millisecond, "playback did not stop")
	st, err := p.Status(ctx)
	require.NoError(t, err)
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	assert.Equal(t, SleepOff, st.Sleep.Mode)
	return q.Items[st.Index].Track.ID
}

// The queue is edited after mpv has moved on to the lined-up track but before
// the player has read that it did.
func TestEditAsTheTrackChanges(t *testing.T) {
	tests := []struct {
		name        string
		on, to      int    // the current track when it changes, c's new place
		plays, next string // after the change, and lined up once the rule fired
	}{
		// a c b d: c replaces b.
		{"moved earlier", 0, 1, "c", "b"},
		// a b d c: d replaces c.
		{"moved later", 1, 3, "d", "e"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, ctx, res := racePlayer(t)
			require.NoError(t, p.SetSleepAfter(ctx, 2))
			require.Eventually(t, func() bool {
				ready := false
				_ = p.do(ctx, func(context.Context) error {
					ready = p.queue.Index() == tt.on && p.loaded && p.nextEntry != 0
					return nil
				})
				return ready
			}, testenv.Wait, 5*time.Millisecond)
			require.NoError(t, p.do(ctx, func(ctx context.Context) error {
				next := p.nextEntry
				assert.True(t, queuedEvent(p, func(m message) bool { return m.Event == "start-file" && m.EntryID == next }, 1))
				require.NoError(t, p.queue.Move(2, tt.to))
				// The new next track's stream is at hand, so it is lined up at
				// once, before the player reads what mpv did.
				want, _ := p.queue.Peek()
				p.streams[want.UID] = Stream{URL: res[tt.plays]}
				p.syncNext(ctx)
				p.publishQueue()
				return nil
			}))
			require.NoError(t, p.do(ctx, func(ctx context.Context) error {
				it, _ := p.queue.Current()
				assert.Equal(t, tt.plays, it.Track.ID)
				// mpv switches just after it answers the load; the wrong file
				// would stay for its whole length.
				assert.Eventually(t, func() bool {
					path, err := p.cmd(ctx, "get_property", "path")
					return err == nil && string(path) == `"`+res[tt.plays]+`"`
				}, time.Second, 10*time.Millisecond, "mpv plays what the queue shows")
				return nil
			}))
			assert.Equal(t, tt.next, waitStopped(t, ctx, p))
		})
	}
}

// The current track can end while the lined-up one is being replaced; mpv is
// idle by the time the new one is added.
func TestATrackLinedUpAfterTheCurrentOneEnded(t *testing.T) {
	t.Parallel()
	p, ctx, _ := racePlayer(t)
	require.NoError(t, p.SetSleepAfter(ctx, 1))
	require.NoError(t, p.do(ctx, func(ctx context.Context) error {
		p.dropNext(ctx)
		assert.True(t, queuedEvent(p, func(m message) bool { return m.Event == "end-file" }, 1))
		p.syncNext(ctx)
		return nil
	}))
	// Stopped after b, with c lined up.
	assert.Equal(t, "c", waitStopped(t, ctx, p))
}

// A cast took the queue over while mpv's start-file was on its way: nothing of
// mpv is current any more, so the late event moves nothing.
func TestALateStartFileLeavesACastAlone(t *testing.T) {
	p, ctx, _ := racePlayer(t)
	require.NoError(t, p.do(ctx, func(context.Context) error {
		before := p.queue.Index()
		p.curEntry, p.nextEntry, p.active = 0, 0, true
		p.onStartFile(2)
		assert.Equal(t, before, p.queue.Index())
		return nil
	}))
}
