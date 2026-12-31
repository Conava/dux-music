package player

import (
	"context"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAMarkReachesTheQueueAndTheSavedState(t *testing.T) {
	s := testenv.NewSteps(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	var mu sync.Mutex
	queues := 0
	p, ctx := castPlayer(t, Config{StatePath: statePath, Publish: func(topic string, _ any) {
		if topic == TopicQueue {
			mu.Lock()
			queues++
			mu.Unlock()
		}
	}})
	published := func() int {
		mu.Lock()
		defer mu.Unlock()
		return queues
	}
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c", "a"), 0, Origin{}))
	favorites := func() (out []bool) {
		s.Helper()
		q, err := p.Queue(ctx)
		require.NoError(s, err)
		for _, it := range q.Items {
			out = append(out, it.Track.Favorite)
		}
		return out
	}
	current := func() *source.Track {
		s.Helper()
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st.Track
	}

	s.Step("a mark reaches the playing track and every entry of it")
	fav, stars := true, 4
	require.NoError(s, p.Mark(ctx, source.Ref{Library: "l", ID: "a"}, &fav, &stars))
	assert.True(s, current().Favorite)
	assert.Equal(s, 4, current().Rating)
	assert.Equal(s, []bool{true, false, false, true}, favorites())

	s.Step("a restart keeps it")
	require.NoError(s, p.do(ctx, func(context.Context) error { p.dirty = true; p.save(); return nil }))
	require.Eventually(s, func() bool {
		saved, err := loadState(statePath)
		return err == nil && saved.Queue.Items[0].Track.Favorite
	}, testenv.Wait, 5*time.Millisecond)

	s.Step("many marks at once go out as one queue event")
	before := published()
	require.NoError(s, p.MarkMany(ctx, "l", []string{"a", "c", "elsewhere"}, true))
	assert.Equal(s, before+1, published())
	assert.Equal(s, []bool{true, false, true, true}, favorites())

	s.Step("and none when nothing changes")
	require.NoError(s, p.MarkMany(ctx, "l", []string{"a", "c"}, true))
	require.NoError(s, p.MarkMany(ctx, "other", []string{"b"}, true))
	assert.Equal(s, before+1, published())
}

func TestAnUnchangedQueueIsPublishedOnce(t *testing.T) {
	var queues atomic.Int32
	p, ctx := castPlayer(t, Config{Blocked: func(Item) bool { return false }, Publish: func(topic string, _ any) {
		if topic == TopicQueue {
			queues.Add(1)
		}
	}})
	require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
	_, err := p.Status(ctx)
	require.NoError(t, err)
	was := queues.Load()
	require.NoError(t, p.SetRepeat(ctx, RepeatOff))
	_, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, was, queues.Load())
}
