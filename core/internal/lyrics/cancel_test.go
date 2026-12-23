package lyrics

import (
	"context"
	"io"
	"math/rand/v2"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// A fit is for what plays or comes next: a track change cancels the others,
// also one started by a download, whose context never ends.
func TestATrackChangeCancelsTheFit(t *testing.T) {
	p := newPlayer(t, t.TempDir(), t.TempDir())
	p.play()
	reading := make(chan struct{})
	ended := make(chan error, 1)
	p.cfg.Decode = func(ctx context.Context, _ string, _ func(io.Reader) error) error {
		close(reading)
		select {
		case <-ctx.Done():
			ended <- ctx.Err()
		case <-t.Context().Done():
		}
		return context.Canceled
	}
	// only this track's audio is here
	p.cfg.AudioFile = func(_ context.Context, ref source.Ref) (string, bool) { return "/x", ref == p.track.Ref() }
	picked := make(chan struct{})
	go func() {
		defer close(picked)
		p.Buffered(context.Background(), p.track)
	}()
	<-reading

	p.TrackChanged(&source.Track{Library: "srv", ID: "other", Title: "o", Artist: "a"})

	select {
	case err := <-ended:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(testenv.Wait):
		require.Fail(t, "the old track's audio is still being read")
	}
	<-picked
	p.work.Wait()
	assert.Empty(t, p.picking)
}

func TestACancelledFitGivesNothing(t *testing.T) {
	starts := wordRhythm(rand.New(rand.NewPCG(9, 9)), 1, 40)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := heard{attacks: make([]float64, 2000), level: make([]float64, 400)}
	assert.Nil(t, fitTogether(ctx, []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}, rec))
}
