package cache

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A check that finds a hundred changes starts one resync, plus one for what
// came during it; a change is never left without a run after it.
func TestBurstRunsOncePerBurst(t *testing.T) {
	var runs, other atomic.Int32
	entered := make(chan struct{}, 8)
	release := make(chan struct{})
	b := Burst{Run: func(_ context.Context, key string) {
		if key == "other" {
			other.Add(1)
			return
		}
		runs.Add(1)
		entered <- struct{}{}
		<-release
	}, Spawn: func(f func()) bool { go f(); return true }}
	ctx := context.Background()
	b.Trigger(ctx, "lib")
	<-entered
	for range 100 {
		b.Trigger(ctx, "lib")
	}
	b.Trigger(ctx, "other")
	require.Eventually(t, func() bool { return other.Load() == 1 }, testenv.Wait, time.Millisecond, "keys don't wait for each other")
	close(release)

	idle := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.again) == 0
	}
	require.Eventually(t, idle, testenv.Wait, time.Millisecond)
	assert.Equal(t, int32(2), runs.Load())

	b.Trigger(ctx, "lib")
	require.Eventually(t, func() bool { return runs.Load() == 3 }, testenv.Wait, time.Millisecond, "a later change runs again")
}
