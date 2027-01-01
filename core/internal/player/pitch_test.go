package player

import (
	"context"
	"net"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pitch correction reaches the playing mpv, a crossfade's second one and the
// mpv that replaces a crashed one.
func TestPreservePitchReachesEveryMPV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		dir := t.TempDir()
		opts := DefaultOptions()
		opts.Crossfade = 2
		p := New(Config{
			Socket:   filepath.Join(dir, "mpv.sock"),
			Resolver: pathResolver{"a": "/a", "b": "/b"},
			Options:  opts,
		})
		var started atomic.Int32
		log := func(mpv int) string { return filepath.Join(dir, strconv.Itoa(mpv)) }
		useFake(p, func(c net.Conn) { servePlaying(c, log(int(started.Add(1))-1)) })
		ctx := run(t, context.Background(), p)
		sent := func(mpv int) any {
			synctest.Wait()
			return sentTo(t, log(mpv), "audio-pitch-correction")
		}
		list := tracks("a", "b")
		list[0].Duration, list[1].Duration = fakeDuration, fakeDuration

		s.Step("a started mpv keeps the pitch")
		require.NoError(s, p.Play(ctx, list, 0, Origin{}))
		assert.Equal(s, true, sent(0))

		s.Step("switching it off applies to the playing mpv and the fading one")
		require.NoError(s, p.Seek(ctx, 55, false))
		require.Eventually(s, func() bool {
			var lined bool
			_ = p.do(ctx, func(context.Context) error { lined = p.xf != nil && p.xf.in != nil; return nil })
			return lined
		}, 10*time.Second, 5*time.Millisecond)
		require.EqualValues(s, 2, started.Load())
		opts.PreservePitch = false
		require.NoError(s, p.Configure(ctx, opts))
		assert.Equal(s, false, sent(0))
		assert.Equal(s, false, sent(1))

		s.Step("a restarted mpv gets it too")
		require.NoError(s, p.do(ctx, func(ctx context.Context) error { return p.restart(ctx) }))
		assert.Equal(s, false, sent(2))
		// a fade the restart lined up again has its mpv up before the bubble ends
		time.Sleep(time.Second)
	})
}
