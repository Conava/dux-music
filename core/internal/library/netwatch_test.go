package library

import (
	"context"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/testenv"
)

// Watching the network and whether it is metered.
func TestMeteredAndNetworkWatch(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// godbus closes the signal channel when the bus goes away; the watcher must
		// end instead of spinning on it.
		{"ends with the bus", func(t *testing.T) {
			signals := make(chan *dbus.Signal)
			close(signals)
			done := make(chan struct{})
			go func() {
				watch(context.Background(), signals, func() {})
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(testenv.Wait):
				t.Fatal("the watcher kept running on a closed channel")
			}
		}},
		// One watch serves every follower: nobody is told before the first answer, a
		// change reaches all of them until their context ends, and reading never waits.
		{"serves every follower", func(t *testing.T) {
			answer := make(chan struct{})
			var change func(bool)
			w := NewMeteredWatch(t.Context(), func(_ context.Context, onChange func(bool)) bool {
				change = onChange
				<-answer
				return true
			})
			assert.False(t, w.Metered(), "unknown yet, and reading doesn't wait")

			first := make(chan bool)
			var told []bool
			go func() { first <- w.Watch(t.Context(), func(m bool) { told = append(told, m) }) }()
			gone, leave := context.WithCancel(t.Context())
			var late []bool
			leave()
			w.Watch(gone, func(m bool) { late = append(late, m) })
			close(answer)
			assert.True(t, <-first)
			assert.True(t, w.Metered())

			change(false)
			assert.False(t, w.Metered())
			assert.Equal(t, []bool{false}, told)
			assert.Empty(t, late, "a follower that ended isn't called")
		}},
		// A change can overtake the first answer, which is older then.
		{"a change outlives the first answer", func(t *testing.T) {
			w := NewMeteredWatch(t.Context(), func(_ context.Context, onChange func(bool)) bool {
				onChange(true)
				return false
			})
			assert.True(t, w.Watch(t.Context(), func(bool) {}))
		}},
		{"no watch is never metered", func(t *testing.T) {
			var w *MeteredWatch
			assert.False(t, w.Metered())
			assert.False(t, w.Watch(t.Context(), func(bool) {}))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
