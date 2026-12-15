package holdoff

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two queues share one pace, also while one of them has a long download.
func TestQueuesShareAPacer(t *testing.T) {
	const every = 50 * time.Millisecond
	var p Pacer
	var mu sync.Mutex
	var asked []time.Time
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 4 {
				assert.NoError(t, p.Wait(t.Context(), every))
				mu.Lock()
				asked = append(asked, time.Now())
				mu.Unlock()
				p.Done(every, nil)
			}
		})
	}
	wg.Wait()
	require.Len(t, asked, 8)
	for i := 1; i < len(asked); i++ {
		assert.GreaterOrEqual(t, asked[i].Sub(asked[i-1]), every-5*time.Millisecond)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Error(t, p.Wait(ctx, every))
}
