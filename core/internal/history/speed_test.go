package history

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// slowServer answers PlayStats once release closes.
type slowServer struct {
	source.Source
	release chan struct{}
	calls   atomic.Int32
}

func (f *slowServer) Library() source.Library { return source.Library{ID: "jf"} }
func (f *slowServer) PlayStats(ctx context.Context) ([]source.Track, error) {
	f.calls.Add(1)
	select {
	case <-f.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []source.Track{{ID: "far", Title: "far", PlayCount: 9, LastPlayed: 100}}, nil
}

func TestTopAnswersBeforeTheServerAndSaysWhenItsCountsChanged(t *testing.T) {
	ctx := context.Background()
	steps := testenv.NewSteps(t)
	s := openStore(t)
	var clock atomic.Int64
	clock.Store(1_800_000_000)
	s.now = func() time.Time { return time.Unix(clock.Load(), 0) }
	server := &slowServer{release: make(chan struct{})}
	s.Sources = func(context.Context) ([]source.Source, error) { return []source.Source{server}, nil }
	var said atomic.Int32
	s.Announce(func(topic string, data any) {
		if topic == Topic {
			said.Add(1)
		}
	})
	require.NoError(steps, s.Add(ctx, source.Track{Library: "l", ID: "near", Title: "near"}, s.now()))
	ids := func() (out []string) {
		top, err := s.Top(ctx, source.ItemTrack, 10, false)
		require.NoError(steps, err)
		for _, c := range top {
			out = append(out, c.Track.ID)
		}
		return out
	}

	steps.Step("a server that hangs holds nothing up")
	start := time.Now()
	assert.Equal(steps, []string{"near"}, ids())
	assert.Less(steps, time.Since(start), 5*time.Second)

	steps.Step("its counts are announced once they are in")
	close(server.release)
	require.Eventually(steps, func() bool { return said.Load() == 1 }, testenv.Wait, time.Millisecond)
	assert.Equal(steps, []string{"far", "near"}, ids())

	steps.Step("a refresh that finds nothing new says nothing")
	clock.Add(int64(recentEvery / time.Second))
	ids()
	require.Eventually(steps, func() bool { return server.calls.Load() == 2 }, testenv.Wait, time.Millisecond)
	s.work.Wait()
	assert.Equal(steps, int32(1), said.Load())
}

func TestAnnotateAsksAboutEachLibraryOnceAndOutsideItsLock(t *testing.T) {
	s := openStore(t)
	require.NoError(t, s.Add(context.Background(), source.Track{Library: "loc", ID: "a", AlbumID: "A"}, time.Unix(50, 0)))
	asked := map[string]int{}
	s.Server = func(lib string) bool {
		asked[lib]++
		if assert.True(t, s.mu.TryLock(), "asking %s may wait on the database", lib) {
			s.mu.Unlock()
		}
		return lib == "srv"
	}

	albums := []source.Album{
		{Library: "loc", ID: "A", Tracks: []source.Track{{Library: "loc", ID: "a"}, {Library: "loc", ID: "b"}}},
		{Library: "srv", ID: "B", PlayCount: 4, Tracks: []source.Track{{Library: "srv", ID: "c", PlayCount: 3}}},
	}
	s.Annotate(albums)

	assert.Equal(t, map[string]int{"loc": 1, "srv": 1}, asked)
	assert.Equal(t, 1, albums[0].PlayCount)
	assert.Equal(t, 1, albums[0].Tracks[0].PlayCount)
	assert.Equal(t, 4, albums[1].PlayCount)
	assert.Equal(t, 3, albums[1].Tracks[0].PlayCount)
}
