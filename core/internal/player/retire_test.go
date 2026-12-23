package player

import (
	"context"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An mpv that ignores the request to end holds up no command, and is gone
// before Run returns.
func TestAHangingMPVIsKilledOffTheLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exited := make(chan struct{})
		var killed bool
		hanging := &process{exited: exited, signal: func(sig os.Signal) error {
			if sig == os.Kill {
				killed = true
				close(exited)
			}
			return nil
		}}
		p := New(Config{})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.Run(ctx)
		}()

		start := time.Now()
		require.NoError(t, p.do(ctx, func(context.Context) error {
			p.xf = &fade{out: hanging}
			p.endFade()
			return nil
		}))
		assert.Zero(t, time.Since(start), "the loop waited for mpv")
		cancel()
		<-done
		assert.True(t, killed)
	})
}
