package player

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// onceResolver answers until slow is set, then never.
type onceResolver struct {
	Resolver
	slow atomic.Bool
}

func (r *onceResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if r.slow.Load() {
		<-ctx.Done()
		return Stream{}, ctx.Err()
	}
	return r.Resolver.Stream(ctx, ref)
}

// The cast helper's events wait behind this call, so it doesn't wait for the
// stream of the song it gives back.
func TestGivingUpADeviceDoesntWaitForTheStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		res := &onceResolver{Resolver: wavs(t, 60, "a")}
		p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Options: DefaultOptions(), StatePath: filepath.Join(dir, "state.json")})
		useFake(p, playingMPV(filepath.Join(dir, "commands")))
		ctx := run(t, t.Context(), p)
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
		res.slow.Store(true)
		began := time.Now()

		require.NoError(t, p.RemoteFailed(ctx, false, false))

		assert.Zero(t, time.Since(began))
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.True(t, st.Loading)
		assert.False(t, st.Casting)
		require.NoError(t, p.Stop(ctx))
	})
}
