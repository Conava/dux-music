package innertube

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func (l *limiter) waiting() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.queue)
}

// With every slot taken, the waiting requests go foreground first, then
// background, then prefetch; equal priorities keep their order.
func TestLimiterServesForegroundBeforeBackgroundBeforePrefetch(t *testing.T) {
	t.Parallel()
	l := newLimiter()
	var held []func()
	for range maxInFlight {
		release, err := l.acquire(t.Context())
		require.NoError(t, err)
		held = append(held, release)
	}

	type ask struct {
		name string
		prio source.Priority
	}
	asks := []ask{
		{"prefetch", source.PriorityPrefetch},
		{"background1", source.PriorityBackground},
		{"foreground", source.PriorityForeground},
		{"background2", source.PriorityBackground},
	}
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	for i, a := range asks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := l.acquire(source.WithPriority(t.Context(), a.prio))
			if !assert.NoError(t, err) {
				return
			}
			mu.Lock()
			order = append(order, a.name)
			mu.Unlock()
			release()
		}()
		require.Eventually(t, func() bool { return l.waiting() == i+1 }, testenv.Wait, time.Millisecond)
	}
	for _, release := range held {
		release()
	}
	wg.Wait()
	assert.Equal(t, []string{"foreground", "background1", "background2", "prefetch"}, order)
}

func TestLimiterWaiterThatGivesUpLeavesTheQueue(t *testing.T) {
	t.Parallel()
	l := newLimiter()
	var held []func()
	for range maxInFlight {
		release, err := l.acquire(t.Context())
		require.NoError(t, err)
		held = append(held, release)
	}
	ctx, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { _, err := l.acquire(ctx); errc <- err }()
	require.Eventually(t, func() bool { return l.waiting() == 1 }, testenv.Wait, time.Millisecond)
	cancel()
	assert.ErrorIs(t, <-errc, context.Canceled)
	assert.Zero(t, l.waiting())
	for _, release := range held {
		release()
	}
	release, err := l.acquire(t.Context())
	require.NoError(t, err, "the slots are free again")
	release()
}

// A request that queued as background and was raised since goes ahead of
// older background ones when its turn comes.
func TestLimiterServesAWaiterRaisedWhileQueued(t *testing.T) {
	t.Parallel()
	l := newLimiter()
	var held []func()
	for range maxInFlight {
		release, err := l.acquire(t.Context())
		require.NoError(t, err)
		held = append(held, release)
	}
	var raised atomic.Bool
	ctxs := map[string]context.Context{
		"older": t.Context(),
		"raised": source.WithPriorityFunc(t.Context(), func() source.Priority {
			if raised.Load() {
				return source.PriorityForeground
			}
			return source.PriorityBackground
		}),
	}
	first := make(chan string, 2)
	for i, name := range []string{"older", "raised"} {
		go func() {
			release, err := l.acquire(ctxs[name])
			if err == nil {
				first <- name
				release()
			}
		}()
		require.Eventually(t, func() bool { return l.waiting() == i+1 }, testenv.Wait, time.Millisecond)
	}
	raised.Store(true)
	held[0]()
	select {
	case name := <-first:
		assert.Equal(t, "raised", name)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "no waiter was served")
	}
	held[1]()
}
