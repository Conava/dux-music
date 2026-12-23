package lifecycle_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/lifecycle"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestCloseCancelsTheWorkAndWaitsForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		type key struct{}
		g := lifecycle.New()
		var ended, detachedEnded bool

		s.Step("work runs until Close")
		require.True(s, g.Go(func() {
			<-g.Context().Done()
			time.Sleep(time.Second)
			ended = true
		}))

		s.Step("detached work keeps the request's values and outlives the request")
		request, leave := context.WithCancel(context.WithValue(t.Context(), key{}, "v"))
		ctx, done := g.Detach(request)
		defer done()
		require.True(s, g.Go(func() {
			<-ctx.Done()
			detachedEnded = true
		}))
		leave()
		synctest.Wait()
		assert.NoError(s, ctx.Err())
		assert.Equal(s, "v", ctx.Value(key{}))

		s.Step("Close ends both and waits for them")
		assert.True(s, g.Close(time.Minute))
		assert.True(s, ended)
		assert.True(s, detachedEnded)

		s.Step("a closed group takes no more work")
		assert.False(s, g.Go(func() { s.Error("ran after Close") }))
		late, done2 := g.Detach(t.Context())
		defer done2()
		assert.ErrorIs(s, late.Err(), context.Canceled)
		assert.True(s, g.Close(time.Minute), "closing again is harmless")
	})
}

func TestCloseGivesUpOnWorkThatDoesNotStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := lifecycle.New()
		release := make(chan struct{})
		g.Go(func() { <-release })
		start := time.Now()
		assert.False(t, g.Close(3*time.Second))
		assert.Equal(t, 3*time.Second, time.Since(start))
		close(release)
	})
}
