package player

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A sync that clears a library's favorites marks every queued entry of
// them with one queue event, not one per track.
func TestMarkManyPublishesTheQueueOnce(t *testing.T) {
	var mu sync.Mutex
	queues := 0
	p, ctx := castPlayer(t, Config{Publish: func(topic string, _ any) {
		if topic == TopicQueue {
			mu.Lock()
			queues++
			mu.Unlock()
		}
	}})
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "a"), 0, Origin{}))
	published := func() int {
		mu.Lock()
		defer mu.Unlock()
		return queues
	}
	before := published()

	require.NoError(t, p.MarkMany(ctx, "l", []string{"a", "c", "elsewhere"}, true))
	assert.Equal(t, before+1, published())
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	var favorites []bool
	for _, it := range q.Items {
		favorites = append(favorites, it.Track.Favorite)
	}
	assert.Equal(t, []bool{true, false, true, true}, favorites)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.True(t, st.Track.Favorite, "the playing track")

	require.NoError(t, p.MarkMany(ctx, "l", []string{"a", "c"}, true))
	require.NoError(t, p.MarkMany(ctx, "other", []string{"b"}, true))
	assert.Equal(t, before+1, published(), "nothing changed")
}
