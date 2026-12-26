package cast

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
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
