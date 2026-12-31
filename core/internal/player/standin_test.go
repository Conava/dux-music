package player

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// offlineService is library "yt" out of reach, with another library's copy of
// the song "has".
type offlineService struct {
	file   string
	broken bool
	// unreached: the broken copy may work later, so it still stands in.
	unreached bool
	failed    *atomic.Bool
	lookups   *atomic.Int32
}

// A failed lookup holds the service.
func (offlineService) StreamFailed(source.Ref, error) bool { return true }
func (offlineService) StreamWorked(source.Ref) bool        { return false }
func (offlineService) CanAsk(source.Ref) bool              { return false }
func (offlineService) Held(ref source.Ref) bool            { return ref.Library == "yt" }
func (offlineService) Stamp() uint64                       { return 0 }

func (r offlineService) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	// A runaway retry stops here, so the test can fail instead of spinning.
	if r.lookups != nil && r.lookups.Add(1) > 50 {
		<-ctx.Done()
		return Stream{}, ctx.Err()
	}
	switch {
	case ref.Library != "yt":
		return Stream{URL: r.file}, nil
	case strings.HasPrefix(ref.ID, "has") && !r.broken && !r.unreached:
		return Stream{URL: r.file, Copy: &diskCopy}, nil
	}
	if strings.HasPrefix(ref.ID, "has") && r.unreached {
		return Stream{}, ErrNoCopy
	}
	// The copy doesn't open and the service is out of reach.
	r.failed.Store(true)
	return Stream{}, errors.New("no connection")
}

func (offlineService) Skip(ref source.Ref) bool       { return ref.Library == "yt" }
func (offlineService) Failed(source.Ref, func()) bool { return false }
func (r offlineService) StandsIn(t source.Track) bool {
	return strings.HasPrefix(t.ID, "has") && !r.failed.Load()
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
				res := offlineService{file, tt.broken, tt.unreached, new(atomic.Bool), nil}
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

// With the network off no copy can be reached either: every song is tried once
// and playback stops.
func TestUnreachableCopiesAreTriedOnce(t *testing.T) {
	for name, ids := range map[string][]string{"one song": {"has"}, "a repeating queue": {"has", "has2", "has3"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useNull(t)
				res := offlineService{unreached: true, failed: new(atomic.Bool), lookups: new(atomic.Int32)}
				p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(t.TempDir(), "s"), Resolver: res, Publish: func(string, any) {}})
				p.queue.SetRepeat(RepeatAll)
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				run(t, ctx, p)
				tracks := make([]source.Track, len(ids))
				for i, id := range ids {
					tracks[i] = source.Track{Library: "yt", ID: id}
				}
				_ = p.Play(ctx, tracks, 0, Origin{Kind: "tracks"})
				time.Sleep(time.Second)
				// One each, and one looked up ahead.
				assert.LessOrEqual(t, int(res.lookups.Load()), len(ids)+1)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.False(t, st.Loading)
				assert.Equal(t, StateStopped, st.State)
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

// batchFinder notes which songs a queue asked about that it hadn't named ahead.
type batchFinder struct {
	named  map[string]bool
	single *[]string
}

func (batchFinder) Stream(context.Context, source.Ref) (Stream, error) { return Stream{}, nil }
func (f batchFinder) StandsIn(t source.Track) bool {
	if !f.named[t.ID] {
		*f.single = append(*f.single, t.ID)
	}
	return false
}
func (f batchFinder) StandInsAhead(tracks []source.Track) {
	for _, t := range tracks {
		f.named[t.ID] = true
	}
}
func (batchFinder) Skip(ref source.Ref) bool       { return ref.ID != "a" }
func (batchFinder) Failed(source.Ref, func()) bool { return false }

func TestAQueueSearchNamesTheComingSongsAtOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		start  int
		search func(*Queue)
		single []string
	}{
		"onward": {0, func(q *Queue) { q.Peek() }, []string{"b"}},
		"back":   {4, func(q *Queue) { q.Back() }, []string{"d"}},
	} {
		t.Run(name, func(t *testing.T) {
			var single []string
			q := newQueue(batchFinder{map[string]bool{}, &single})
			q.Replace(tracks("a", "b", "c", "d", "e"), tt.start, Origin{})
			tt.search(q)
			assert.Equal(t, tt.single, single)
		})
	}
}

// awayCopies plays every song from url on another library until told it failed.
type awayCopies struct {
	url, file     string
	broke, failed *atomic.Int32
}

func (r awayCopies) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	if r.broke.Load()+r.failed.Load() > 0 {
		return Stream{URL: r.file}, nil
	}
	return Stream{URL: r.url, Copy: &source.Track{Library: "srv", ID: ref.ID, Duration: 60}}, nil
}
func (r awayCopies) CopyFailed(source.Ref) { r.failed.Add(1) }
func (r awayCopies) CopyBroke(source.Ref)  { r.broke.Add(1) }

func TestACopyThatFailsIsBannedOnlyWhenItIsGone(t *testing.T) {
	for name, tt := range map[string]struct {
		url           string
		broke, failed int32
	}{
		"a server that is away": {"http://127.0.0.1:1/song", 1, 0},
		"a file that is gone":   {"/nonexistent/song.wav", 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			res := awayCopies{url: tt.url, file: wavs(t, 30, "a")["a"], broke: new(atomic.Int32), failed: new(atomic.Int32)}
			p, ctx := startBuiltinPlayer(t, res)
			require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
			require.Eventually(t, func() bool {
				st, err := p.Status(ctx)
				return err == nil && st.State == StatePlaying && st.Position > 0.1
			}, testenv.Wait, 10*time.Millisecond, "the song plays from its own stream")
			assert.Equal(t, tt.broke, res.broke.Load())
			assert.Equal(t, tt.failed, res.failed.Load())
		})
	}
}
