package player

import (
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

// events records what a player publishes, in order.
type events struct {
	mu   sync.Mutex
	list []any
}

func (e *events) publish(topic string, data any) {
	if topic != TopicQueue && topic != TopicStatus {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, data)
}

func (e *events) last() (q QueueSnapshot, s Status) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range e.list {
		switch v := d.(type) {
		case QueueSnapshot:
			q = v
		case Status:
			s = v
		}
	}
	return q, s
}

// The queue event of a track change goes out once, also when the next track
// never lined up and loads at the end of the one before.
func TestAnAutomaticNextTrackAnnouncesTheQueueOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
		writeWAV(t, files["a"], 0.6)
		writeWAV(t, files["b"], 5)
		res := newGate(files, "b")
		ev := &events{}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Publish = ev.publish })
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{Kind: "album", ID: "x"}))
		require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Loading && st.Index == 1 }, testenv.Wait, 5*time.Millisecond)
		ev.mu.Lock()
		defer ev.mu.Unlock()
		atB := 0
		for _, d := range ev.list {
			if q, ok := d.(QueueSnapshot); ok && q.Index == 1 {
				atB++
			}
		}
		assert.Equal(t, 1, atB)
		close(res.release)
	})
}
