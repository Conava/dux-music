package player

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// heldResolver has the library "yt", whose service can refuse every stream,
// and other libraries that always work.
type heldResolver struct {
	file string

	mu      *sync.Mutex
	refused *bool // the service's answer
	held    *bool // what is known of it
	asked   *[]string
	stamp   *uint64
}

func newRefusing(t *testing.T) heldResolver {
	file := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, file, 0.3)
	return heldResolver{file, &sync.Mutex{}, new(bool), new(bool), new([]string), new(uint64)}
}

func (r heldResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref.Library == "yt" {
		*r.asked = append(*r.asked, ref.ID)
		if strings.HasPrefix(ref.ID, "yr") {
			return Stream{}, fmt.Errorf("%w (%w)", source.ErrBotCheck, source.ErrAgeRestricted)
		}
		if *r.refused {
			return Stream{}, source.ErrBotCheck
		}
	}
	return Stream{URL: r.file}, nil
}

func (r heldResolver) StreamFailed(_ source.Ref, err error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if source.ConnectionRefused(err) && !errors.Is(err, source.ErrAgeRestricted) {
		*r.held = true
		return true
	}
	return false
}

func (r heldResolver) StreamWorked(ref source.Ref) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref.Library == "yt" {
		*r.held = false
	}
	return true
}

func (r heldResolver) Held(ref source.Ref) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ref.Library == "yt" && *r.held
}

// Stamp changes with every call, so the queue looks each time.
func (r heldResolver) Stamp() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.stamp++
	return *r.stamp
}

func (r heldResolver) set(refused, held bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.refused, *r.held = refused, held
}

func (r heldResolver) lookups() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, *r.asked...)
}

// mixed makes tracks of "yt" from ids that start with y, others of "local".
func mixed(ids ...string) []source.Track {
	out := tracks(ids...)
	for i := range out {
		out[i].Library = "local"
		if ids[i][0] == 'y' {
			out[i].Library = "yt"
		}
	}
	return out
}

// heard records which tracks played and the errors shown.
type heard struct {
	mu     sync.Mutex
	played []string
	errors []string
}

func (h *heard) publish(topic string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch topic {
	case TopicStatus:
		st := data.(Status)
		if st.State != StatePlaying || st.Loading || st.Track == nil {
			return
		}
		if n := len(h.played); n == 0 || h.played[n-1] != st.Track.ID {
			h.played = append(h.played, st.Track.ID)
		}
	case TopicError:
		h.errors = append(h.errors, data.(map[string]string)["code"])
	}
}

func (h *heard) tracks() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.played...)
}

func (h *heard) codes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.errors...)
}

func startHeld(t *testing.T, r heldResolver) (*Player, *heard, context.Context) {
	h := &heard{}
	p, ctx := startBuiltinPlayer(t, r, func(p *Player) { p.cfg.Publish = h.publish })
	return p, h, ctx
}

func TestAMixedQueueGoesOnWhileOneServiceRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, false)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.Play(ctx, mixed("a", "y1", "y2", "b", "y3", "c"), 0, Origin{}))
		require.Eventually(t, func() bool { return len(h.tracks()) == 3 && h.tracks()[2] == "c" }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(t, []string{"a", "b", "c"}, h.tracks())
		for _, id := range r.lookups() {
			assert.Equal(t, "y1", id, "nothing is asked for the tracks passed over")
		}
		assert.Equal(t, []string{"botCheck"}, h.codes())

		// The service answers again.
		r.set(false, false)
		require.NoError(t, p.Play(ctx, mixed("a", "y1", "b"), 0, Origin{}))
		require.Eventually(t, func() bool { return len(h.tracks()) == 6 }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(t, []string{"a", "y1", "b"}, h.tracks()[3:])
		assert.Len(t, h.codes(), 1)
	})
}

func TestAShuffleStartsWithATrackThatCanPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, true)
		p, h, ctx := startHeld(t, r)
		for i := range 6 {
			require.NoError(t, p.PlayShuffled(ctx, mixed("y1", "y2", "y3", "y4", "a"), Origin{}))
			q, err := p.Queue(ctx)
			require.NoError(t, err)
			require.Equal(t, "a", q.Items[q.Index].Track.ID, "start %d", i)
		}
		assert.Empty(t, r.lookups())
		assert.Empty(t, h.codes())
	})
}

func TestATrackTheUserPickedReportsItsRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, true)
		p, h, ctx := startHeld(t, r)
		index := func() int {
			q, err := p.Queue(ctx)
			require.NoError(t, err)
			return q.Index
		}
		require.ErrorIs(t, p.Play(ctx, mixed("y1", "a", "y2", "b"), 0, Origin{}), source.ErrBotCheck)
		assert.Equal(t, 0, index())
		require.ErrorIs(t, p.Jump(ctx, 2), source.ErrBotCheck)
		assert.Equal(t, 2, index())
		require.ErrorIs(t, p.Toggle(ctx), source.ErrBotCheck, "play pressed on it again")
		assert.Equal(t, 2, index())
		assert.Equal(t, []string{"y1", "y2", "y2"}, r.lookups())
		assert.Empty(t, h.tracks())

		require.NoError(t, p.Next(ctx))
		assert.Equal(t, 3, index())
	})
}

func TestWithOnlyTheRefusedServiceLeftPlaybackStopsOnItsTrack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, false)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.Play(ctx, mixed("a", "y1", "y2", "y3"), 0, Origin{}))
		require.Eventually(t, func() bool { return len(h.codes()) > 0 }, testenv.Wait, 5*time.Millisecond)
		time.Sleep(50 * time.Millisecond)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StateStopped, st.State)
		assert.Equal(t, "y1", st.Track.ID)
		assert.Equal(t, []string{"botCheck"}, h.codes())
		for _, id := range r.lookups() {
			assert.Equal(t, "y1", id)
		}

		r.set(false, false)
		require.NoError(t, p.Toggle(ctx))
		require.Eventually(t, func() bool { return len(h.tracks()) == 4 }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(t, []string{"a", "y1", "y2", "y3"}, h.tracks())
	})
}

// A refusal found only when the track should start, and found again after the
// hold has ended, is told once all the same.
func TestASkipToARefusedTrackGoesOnAndTellsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		writeWAV(t, r.file, 60)
		p, h, ctx := startHeld(t, r)
		list := mixed("a", "y1", "y2", "b", "y3", "c", "y4", "d")
		for i := range list {
			list[i].Duration = 600 // so that nothing is due ahead
		}
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		settled := func() {
			t.Helper()
			require.Eventually(t, func() bool {
				busy := true
				_ = p.do(ctx, func(context.Context) error { busy = !p.active || len(p.resolving) > 0; return nil })
				return !busy
			}, testenv.Wait, time.Millisecond)
		}
		for _, want := range []string{"b", "c"} {
			settled() // an early lookup that ends later would leave its address
			r.set(true, false)
			require.NoError(t, p.Stop(ctx)) // forgets the addresses looked up ahead
			require.NoError(t, p.Next(ctx))
			require.Eventually(t, func() bool { l := h.tracks(); return l[len(l)-1] == want }, testenv.Wait, time.Millisecond)
		}
		assert.Equal(t, []string{"a", "b", "c"}, h.tracks())
		assert.Equal(t, []string{"botCheck"}, h.codes())

		settled()
		r.set(false, false)
		require.NoError(t, p.Next(ctx))
		require.Eventually(t, func() bool { l := h.tracks(); return l[len(l)-1] == "y4" }, testenv.Wait, time.Millisecond)
	})
}

func TestStopAfterThisTrackHoldsForARefusedOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, false)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.PlayShuffled(ctx, mixed("a"), Origin{}))
		for name, held := range map[string]bool{"found out now": false, "known": true} {
			r.set(true, held)
			// not picked by the user, as after a track ends
			require.NoError(t, p.do(ctx, func(ctx context.Context) error {
				p.stop(ctx)
				p.queue.Replace(mixed("y1", "b"), 0, Origin{})
				p.sleep = Sleep{Mode: SleepEndOfTrack}
				if err := p.loadCurrent(ctx, 0, true); err != errLoading {
					return err
				}
				return nil
			}))
			require.Eventually(t, func() bool {
				busy := true
				_ = p.do(ctx, func(context.Context) error { busy = p.loading != nil; return nil })
				return !busy
			}, testenv.Wait, time.Millisecond)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, "y1", st.Track.ID, name)
			assert.Equal(t, StateStopped, st.State, name)
		}
		assert.NotContains(t, h.tracks(), "b")
	})
}

// counting says what the queue asked of a resolver that holds "yt".
type counting struct {
	heldResolver
	held, skips *int
	stamp       *uint64
}

func (c counting) Held(ref source.Ref) bool  { *c.held++; return ref.Library == "yt" }
func (c counting) Skip(source.Ref) bool      { *c.skips++; return false }
func (c counting) Failed(source.Ref, func()) {}
func (c counting) Stamp() uint64             { return *c.stamp }

func TestPositionReportsDontGoThroughTheQueue(t *testing.T) {
	const n = 5000
	for name, sleep := range map[string]Sleep{"plain": {}, "stop after an entry": {Mode: SleepAfterEntry, Entry: n + 1}} {
		t.Run(name, func(t *testing.T) {
			c := counting{newRefusing(t), new(int), new(int), new(uint64)}
			p := New(Config{Binary: "no-mpv", Resolver: c, Options: Options{Crossfade: 5}})
			ids := []string{"a"}
			for range n - 1 {
				ids = append(ids, "y")
			}
			list := append(mixed(ids...), mixed("b")...)
			for i := range list {
				list[i].Duration = 200
			}
			p.queue.Replace(list, 0, Origin{})
			p.sleep = sleep
			p.active, p.loaded, p.dur, p.volume = true, true, 200, 100
			// lined up already, so that nothing has to be looked up
			p.streams[n+1] = Stream{URL: "b"}
			next, ok := p.queue.Peek()
			require.True(t, ok)
			require.Equal(t, "b", next.Track.ID)
			require.Equal(t, n, *c.held)
			*c.held, *c.skips = 0, 0
			reports := 0
			for pos := 0.0; pos < 199; pos += 0.1 {
				p.onProperty("time-pos", fmt.Appendf(nil, "%f", pos))
				reports++
			}
			assert.Greater(t, reports, 1900)
			p.proc = &process{}
			p.opts.Crossfade = 5
			for range 100 { // what every report near the end asks
				assert.True(t, p.crossfadeNext() || sleep.Mode != "")
			}
			p.proc = nil
			assert.Zero(t, *c.held)
			assert.Zero(t, *c.skips)

			*c.stamp++
			p.onProperty("time-pos", []byte("199"))
			assert.Equal(t, n, *c.held, "a change is looked at, once")
		})
	}
}

// Upcoming is what Peek says, whatever was done to the queue in between.
func TestUpcomingFollowsEveryChangeOfTheQueue(t *testing.T) {
	stamp := uint64(0)
	q := NewQueue()
	q.skip = func(Item) bool { return false }
	q.held = func(it Item) bool { return it.Track.Library == "yt" }
	q.stamp = func() uint64 { return stamp }
	at := func() int { return rand.IntN(max(q.Len(), 1)) }
	some := func() []source.Track { return mixed("a", "y", "y", "b")[rand.IntN(3):] }
	changes := map[string]func(){
		"replace":  func() { q.Replace(append(some(), some()...), 0, Origin{}) },
		"add":      func() { q.Add(some(), rand.IntN(2) == 0) },
		"insert":   func() { q.Insert(some(), at()) },
		"grow":     func() { q.Grow(some(), some()) },
		"extend":   func() { q.Extend(some()) },
		"auto":     func() { q.ExtendAuto(some()) },
		"remove":   func() { _, _ = q.Remove(at()) },
		"drop":     func() { q.DropLibrary("yt") },
		"move":     func() { _ = q.Move(at(), at()) },
		"jump":     func() { _ = q.Jump(at()) },
		"undo":     func() { undo := q.undoJump(); _ = q.Jump(at()); q.Upcoming(); undo() },
		"only":     func() { q.KeepOnly(q.currentUID()) },
		"back":     func() { q.Back() },
		"advance":  func() { q.Advance() },
		"passheld": func() { q.PassHeld() },
		"repeat":   func() { _ = q.SetRepeat([]string{RepeatAll, RepeatOff}[rand.IntN(2)]) },
		"shuffle":  func() { q.SetShuffle(rand.IntN(2) == 0) },
		"restore":  func() { s := q.State(); s.Index = at(); q.Restore(s) },
		"clear":    func() { q.Clear() },
	}
	names := slices.Sorted(maps.Keys(changes))
	for range 20000 {
		name := names[rand.IntN(len(names))]
		if name == "clear" && rand.IntN(10) > 0 || q.Len() > 60 && name != "only" {
			name = "replace"
		}
		changes[name]()
		got, ok := q.Upcoming()
		want, more := q.Peek()
		require.Equal(t, more, ok, name)
		require.Equal(t, want.UID, got.UID, name)
	}
}

// idle waits until no track is being loaded.
func idle(t *testing.T, p *Player, ctx context.Context) Status {
	t.Helper()
	require.Eventually(t, func() bool {
		busy := true
		_ = p.do(ctx, func(context.Context) error { busy = p.loading != nil; return nil })
		return !busy
	}, testenv.Wait, time.Millisecond)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	return st
}

func TestAMixedQueuePassesOverRestrictedTracks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		p, h, ctx := startHeld(t, r)
		p.passPause = 100 * time.Millisecond
		list := mixed("a", "yr1", "yr2", "yr3", "y1", "yr4", "b")
		for i := range list {
			list[i].Duration = 600
		}
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		require.Eventually(t, func() bool { l := h.tracks(); return len(l) > 0 && l[len(l)-1] == "b" }, testenv.Wait, time.Millisecond)
		assert.Equal(t, []string{"a", "y1", "b"}, h.tracks(), "its library isn't held")
		assert.Equal(t, []string{"botCheck"}, h.codes(), "the reason is told once")
	})
}

func TestARunOfRestrictedTracksIsTriedOnceAndSlowly(t *testing.T) {
	for _, repeat := range []string{RepeatOff, RepeatAll, RepeatOne} {
		t.Run(repeat, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				p, h, ctx := startHeld(t, r)
				p.passPause = 50 * time.Millisecond
				require.NoError(t, p.SetRepeat(ctx, repeat))
				start := time.Now()
				_ = p.PlayShuffled(ctx, mixed("yr1", "yr2", "yr3", "yr4"), Origin{})
				st := idle(t, p, ctx)
				assert.Equal(t, StateStopped, st.State)
				assert.ElementsMatch(t, []string{"yr1", "yr2", "yr3", "yr4"}, r.lookups())
				assert.GreaterOrEqual(t, time.Since(start), 3*p.passPause)
				assert.Equal(t, []string{"botCheck"}, h.codes())
			})
		})
	}
}

func TestARestrictedTrackStopsWhereItShould(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		p, h, ctx := startHeld(t, r)
		require.ErrorIs(t, p.Play(ctx, mixed("yr1", "a"), 0, Origin{}), source.ErrAgeRestricted)
		st := idle(t, p, ctx)
		assert.Equal(t, "yr1", st.Track.ID, "picked by the user")

		require.NoError(t, p.do(ctx, func(ctx context.Context) error {
			p.sleep = Sleep{Mode: SleepEndOfTrack}
			if err := p.loadCurrent(ctx, 0, true); !errors.Is(err, errLoading) {
				return err
			}
			return nil
		}))
		st = idle(t, p, ctx)
		assert.Equal(t, "yr1", st.Track.ID, "stop after this track")
		assert.Empty(t, h.tracks())
	})
}
