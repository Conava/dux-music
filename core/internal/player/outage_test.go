package player

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// pingedServer answers as a server library does: a track that failed makes all
// of the library doubtful until a ping has answered. Tracks of the library
// "local" are files. slow holds up every lookup but the first track's.
type pingedServer struct {
	pathResolver
	slow, ping time.Duration
	// down is what the ping finds.
	down bool

	mu       sync.Mutex
	doubtful bool
	gone     bool
}

func (r *pingedServer) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if !strings.HasPrefix(ref.ID, "x") {
		time.Sleep(r.slow)
	}
	return r.pathResolver.Stream(ctx, ref)
}

func (r *pingedServer) Skip(ref source.Ref) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ref.Library != "local" && (r.doubtful || r.gone)
}

func (r *pingedServer) Failed(ref source.Ref, recheck func()) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case ref.Library == "local":
		return false
	case r.doubtful:
		return true
	}
	r.doubtful = true
	go func() {
		time.Sleep(r.ping)
		r.mu.Lock()
		r.doubtful, r.gone = false, r.down
		r.mu.Unlock()
		recheck()
	}()
	return true
}

func TestOneBadSongOfAServerDoesNotEndPlayback(t *testing.T) {
	for _, tt := range []struct {
		name  string
		queue string
		slow  time.Duration
		down  bool
		act   func(context.Context, *Player) error
		want  State
		plays string
	}{
		{name: "the next one is lined up", queue: "x1 b c", want: StatePlaying, plays: "b"},
		{name: "the next one is still looked up", queue: "x1 b c", slow: time.Second, want: StatePlaying, plays: "b"},
		{name: "two bad ones", queue: "x1 x2 c", slow: time.Second, want: StatePlaying, plays: "c"},
		{name: "the server is gone", queue: "x1 b c", slow: time.Second, down: true, want: StateStopped, plays: "x1"},
		{name: "the server is gone, a file follows", queue: "x1 b la", slow: time.Second, down: true, want: StatePlaying, plays: "la"},
		{name: "paused meanwhile", queue: "x1 b c", slow: time.Second, want: StateStopped, plays: "x1",
			act: func(ctx context.Context, p *Player) error { return p.Toggle(ctx) }},
		{name: "play pressed meanwhile", queue: "x1 b c", slow: time.Second, want: StatePlaying, plays: "b",
			act: func(ctx context.Context, p *Player) error { return p.Resume(ctx) }},
		{name: "a file added meanwhile", queue: "x1 b", slow: time.Second, down: true, want: StatePlaying, plays: "la",
			act: func(ctx context.Context, p *Player) error { return p.Enqueue(ctx, serverTracks("la"), false) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				res := &pingedServer{pathResolver: withDamaged(t, 60, append(strings.Fields(tt.queue), "la")...), slow: tt.slow, ping: 2 * time.Second, down: tt.down}
				p, ctx := startBuiltinPlayer(t, res)
				require.NoError(t, p.Play(ctx, serverTracks(strings.Fields(tt.queue)...), 0, Origin{}))
				time.Sleep(time.Second)
				if tt.act != nil {
					st, err := p.Status(ctx)
					require.NoError(t, err)
					require.True(t, st.Loading && st.State == StatePlaying && !st.Ended, "waiting shows as loading: %+v", st)
					require.NoError(t, tt.act(ctx, p))
				}
				time.Sleep(9 * time.Second)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				assert.Equal(t, tt.plays, st.Track.ID)
				assert.False(t, st.Loading)
				if tt.down && tt.want == StateStopped {
					assert.True(t, st.Ended)
				}
			})
		})
	}
}

// serverTracks are tracks whose library is "local" if their id starts with l.
func serverTracks(ids ...string) []source.Track {
	out := tracks(ids...)
	for i := range out {
		out[i].Library = "server"
		if ids[i][0] == 'l' {
			out[i].Library = "local"
		}
	}
	return out
}

// lookupFails can't look up the ids it holds: it takes its time and gives up.
type lookupFails struct {
	pathResolver
	bad  []string
	take time.Duration
	why  error // nil is one that could be anything
}

func (r lookupFails) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if !slices.Contains(r.bad, ref.ID) {
		return r.pathResolver.Stream(ctx, ref)
	}
	select {
	case <-time.After(r.take):
		return Stream{}, cmp.Or(r.why, errors.New("video unavailable"))
	case <-ctx.Done():
		return Stream{}, ctx.Err()
	}
}

func TestALookupThatFailsIsPassedOver(t *testing.T) {
	for _, tt := range []struct {
		name  string
		bad   []string
		take  time.Duration
		want  State
		plays string
		codes []string
	}{
		{"one", []string{"b"}, time.Second, StatePlaying, "c", []string{"trackFailed"}},
		{"one that never answers", []string{"b"}, time.Hour, StatePlaying, "c", []string{"timedOut"}},
		{"all that are left", []string{"b", "c"}, time.Second, StateStopped, "c", []string{"trackFailed", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				files := wavs(t, 10, "a", "b", "c")
				writeWAV(t, files["c"], 900)
				p, f, ctx := watched(t, lookupFails{pathResolver: files, bad: tt.bad, take: tt.take})
				require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
				time.Sleep(10 * time.Minute)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				assert.Equal(t, tt.plays, st.Track.ID)
				assert.Equal(t, tt.codes, f.codes())
			})
		})
	}
}

// A server that is there but fails every song isn't flooded, a file that
// follows doesn't wait for it, and it isn't tried for ever.
func TestAServerThatFailsEverySongIsAskedMoreAndMoreSlowly(t *testing.T) {
	for _, tt := range []struct {
		name     string
		file     bool
		within   time.Duration
		min, max int
		want     State
	}{
		{name: "in the first seconds", within: 20 * time.Second, min: 6, max: 12, want: StatePlaying},
		{name: "in the end", within: 5 * time.Minute, min: 15, max: 30, want: StateStopped},
		{name: "a file follows", file: true, within: 10 * time.Second, min: 2, max: 7, want: StatePlaying},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "commands")
				urls, ids := pathResolver{"lok": "/music/ok.flac"}, []string{}
				for i := range 400 {
					id := fmt.Sprintf("s%d", i)
					urls[id] = "https://server/" + id
					if ids = append(ids, id); tt.file && i == 5 {
						ids = append(ids, "lok")
					}
				}
				h := &heard{}
				p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: &pingedServer{pathResolver: urls, ping: 20 * time.Millisecond}, Publish: h.publish})
				useFake(p, playingMPV(log))
				ctx := run(t, t.Context(), p)
				require.NoError(t, p.Play(ctx, serverTracks(ids...), 0, Origin{}))
				for start := time.Now(); time.Since(start) < tt.within; time.Sleep(10 * time.Millisecond) {
					require.NoError(t, p.do(ctx, func(ctx context.Context) error {
						if it, _ := p.queue.Current(); p.active && it.Track.Library == "server" {
							p.loaded = false // it never opened
							return endCurrent(ctx, p, "error")
						}
						return nil
					}))
				}
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				time.Sleep(time.Second) // for the last ping
				if tt.file {
					assert.Equal(t, "lok", st.Track.ID)
					assert.Greater(t, st.Position, 9.0)
				}
				n := len(loads(t, log))
				assert.GreaterOrEqual(t, n, tt.min)
				assert.LessOrEqual(t, n, tt.max)
			})
		})
	}
}

// Lookups that each take long to fail don't add up to minutes of silence.
func TestSlowLookupsThatFailAreGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := wavs(t, 300, "a", "b", "c", "d", "e")
		p, f, ctx := watched(t, lookupFails{pathResolver: files, bad: []string{"b", "c", "d"}, take: 50 * time.Second})
		require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "d", "e"), 0, Origin{}))
		go func() { _ = p.Next(ctx) }()
		time.Sleep(145 * time.Second) // 50 for b, 90 from then on
		for range 2 {
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, StateStopped, st.State)
			assert.Equal(t, "d", st.Track.ID)
			assert.Equal(t, []string{"trackFailed", ""}, f.codes())
			time.Sleep(5 * time.Minute)
		}
	})
}

// Whoever paused and plays on meanwhile is there to hear it.
func TestPlayDuringARunOfFailedLookupsTakesItsTimeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := wavs(t, 300, "a", "b", "c", "d", "e")
		p, ctx := startBuiltinPlayer(t, lookupFails{pathResolver: files, bad: []string{"b", "c", "d"}, take: 50 * time.Second})
		require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "d", "e"), 0, Origin{}))
		go func() { _ = p.Next(ctx) }()
		time.Sleep(100 * time.Second)
		require.NoError(t, p.Pause(ctx))
		time.Sleep(50 * time.Second)
		require.NoError(t, p.Resume(ctx))
		time.Sleep(30 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StatePlaying, st.State)
		assert.Equal(t, "e", st.Track.ID)
		assert.False(t, st.Loading)
	})
}

// The queue is cleared while its library is checked and more is fetched.
func TestClearDuringTheCheckOfTheLibraryEndsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := &pingedServer{pathResolver: withDamaged(t, 60, "x1"), ping: 2 * time.Second}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) {
			p.opts.AutoContinue, p.cfg.Continue = ContinueSimilar, slowly(20*time.Second, "c")
		})
		require.NoError(t, p.Play(ctx, serverTracks("x1"), 0, Origin{}))
		time.Sleep(time.Second)
		require.NoError(t, p.do(ctx, func(context.Context) error {
			require.True(t, p.waiting() && p.feeding && len(p.checking) == 1)
			return nil
		}))
		require.NoError(t, p.Clear(ctx, true))
		time.Sleep(25 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StateStopped, st.State)
	})
}

// Next during the check of a library doesn't turn continuing on for the queue.
func TestNextWaitsForTheCheckOfTheLibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := &pingedServer{pathResolver: withDamaged(t, 60, "x1", "b"), slow: time.Second, ping: 2 * time.Second}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Continue = slowly(0, "c") })
		require.NoError(t, p.Play(ctx, serverTracks("x1", "b"), 0, Origin{}))
		time.Sleep(time.Second)
		require.NoError(t, p.Next(ctx))
		time.Sleep(5 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, "b", st.Track.ID)
		assert.Equal(t, StatePlaying, st.State)
		assert.False(t, st.Continuing)
	})
}
