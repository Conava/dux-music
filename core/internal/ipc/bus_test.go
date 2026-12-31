package ipc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A listener gets the published values in order; one that blocks never
// holds up the publisher.
func TestBusListeners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := NewBus()
	got := make(chan any, 10)
	b.On(ctx, func(_ string, v any) { got <- v }, "a")
	block := make(chan struct{})
	b.On(ctx, func(string, any) { <-block }, "a")

	published := make(chan struct{})
	go func() {
		for i := range 3 {
			b.Publish("a", i)
		}
		b.Publish("other", "ignored")
		close(published)
	}()
	select {
	case <-published:
	case <-time.After(testenv.Wait):
		t.Fatal("a blocked listener held up Publish")
	}
	close(block)
	for i := range 3 {
		select {
		case v := <-got:
			require.Equal(t, i, v)
		case <-time.After(testenv.Wait):
			t.Fatal("event missing")
		}
	}
	assert.Empty(t, got)
}

// Keep drops nothing, however far its listener is behind, and has passed all
// on once stop returns.
func TestKeptEventsAllArriveBeforeStopReturns(t *testing.T) {
	// Repeated: whether stop or the last events are seen first is up to chance.
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			b := NewBus()
			block := make(chan struct{})
			got := 0
			stop := b.Keep(func(string, any) {
				<-block
				got++
			}, "a")
			b.Publish("a", 0)
			synctest.Wait()
			for range 2 * maxPending {
				b.Publish("a", 1)
			}
			stopped := make(chan struct{})
			go func() {
				stop()
				close(stopped)
			}()
			synctest.Wait()
			close(block)
			<-stopped
			require.Equal(t, 2*maxPending+1, got)
		})
	}
}
