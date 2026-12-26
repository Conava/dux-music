package player

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// offlineService is library "yt" out of reach, with another library's copy of
// the song "has".
type offlineService struct {
	file   string
	broken bool
	// unreached: the broken copy may work later, so it still stands in.
	unreached bool
	failed    *atomic.Bool
}

func (r offlineService) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	switch {
	case ref.Library != "yt":
		return Stream{URL: r.file}, nil
	case ref.ID == "has" && !r.broken && !r.unreached:
		return Stream{URL: r.file, Copy: &diskCopy}, nil
	}
	if ref.ID == "has" && r.unreached {
		return Stream{}, ErrNoCopy
	}
	// The copy doesn't open and the service is out of reach.
	r.failed.Store(true)
	return Stream{}, errors.New("no connection")
}

func (offlineService) Skip(ref source.Ref) bool  { return ref.Library == "yt" }
func (offlineService) Failed(source.Ref, func()) {}
func (r offlineService) StandsIn(t source.Track) bool {
	return t.ID == "has" && !r.failed.Load()
}

func TestCopyStandsInWhileItsLibraryCantPlay(t *testing.T) {
	queue := []source.Track{{Library: "disk", ID: "first"}, {Library: "yt", ID: "has"}, {Library: "yt", ID: "none"}, {Library: "disk", ID: "last"}}
	for name, tt := range map[string]struct {
		start             int
		broken, unreached bool
		// want are the songs that come up, from the start and each Next.
		want []string
	}{
		"the copy plays":                      {0, false, false, []string{"first", "has", "last"}},
		"the copy of the next song fails too": {0, true, false, []string{"first", "last"}},
		"the copy of the picked song fails":   {1, true, false, []string{"last"}},
		"no copy of it can be reached now":    {1, false, true, []string{"last"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useNull(t)
				dir := t.TempDir()
				file := filepath.Join(dir, "song.wav")
				writeWAV(t, file, 60)
				res := offlineService{file, tt.broken, tt.unreached, new(atomic.Bool)}
				p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "s"), Resolver: res, Publish: func(string, any) {}})
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				run(t, ctx, p)
				require.NoError(t, p.Play(ctx, queue, tt.start, Origin{Kind: "tracks"}))
				for i, id := range tt.want {
					if i > 0 {
						require.NoError(t, p.Next(ctx))
					}
					require.Eventually(t, func() bool {
						st, err := p.Status(ctx)
						return err == nil && st.State == StatePlaying && !st.Loading && st.Track.ID == id
					}, testenv.Wait, 20*time.Millisecond, id)
				}
			})
		})
	}
}

// Blocked songs stay skipped, and a restored song starts from its copy.
func TestCopyStandsInAfterARestartButNotForBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useNull(t)
		dir := t.TempDir()
		file := filepath.Join(dir, "song.wav")
		writeWAV(t, file, 60)
		res := offlineService{file: file, failed: new(atomic.Bool)}
		q := newQueue(res)
		q.Replace([]source.Track{{Library: "disk", ID: "first"}, {Library: "yt", ID: "has"}, {Library: "disk", ID: "last"}}, 0, Origin{})
		q.blocked = func(it Item) bool { return it.Track.ID == "has" }
		next, ok := q.Peek()
		require.True(t, ok)
		assert.Equal(t, "last", next.Track.ID, "blocked")

		p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "s"), Resolver: res, Publish: func(string, any) {}})
		p.queue.Replace([]source.Track{{Library: "yt", ID: "has"}}, 0, Origin{})
		ctx := run(t, context.Background(), p)
		require.NoError(t, p.Cue(ctx))
		require.Eventually(t, func() bool {
			st, err := p.Status(ctx)
			return err == nil && st.State == StatePaused && !st.Loading && st.PlaysFrom == "disk"
		}, testenv.Wait, 20*time.Millisecond)
	})
}
