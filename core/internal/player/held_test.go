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

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

func (r heldResolver) CanAsk(ref source.Ref) bool { return r.Held(ref) }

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
	// goesOn is what each error said about other songs playing meanwhile.
	goesOn []any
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
		switch e := data.(type) {
		case map[string]string:
			h.errors, h.goesOn = append(h.errors, e["code"]), append(h.goesOn, nil)
		case map[string]any:
			code, _ := e["code"].(string)
			h.errors, h.goesOn = append(h.errors, code), append(h.goesOn, e["goesOn"])
		}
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

func (h *heard) others() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]any{}, h.goesOn...)
}

func startHeld(t *testing.T, r heldResolver) (*Player, *heard, context.Context) {
	h := &heard{}
	p, ctx := startBuiltinPlayer(t, r, func(p *Player) { p.cfg.Publish = h.publish })
	return p, h, ctx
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
		require.Eventually(t, func() bool { l := h.tracks(); return l[len(l)-1] == "y1" }, testenv.Wait, time.Millisecond)
	})
}

// counting says what the queue asked of a resolver that holds "yt".
type counting struct {
	heldResolver
	held, skips *int
	stamp       *uint64
}

func (c counting) Held(ref source.Ref) bool       { *c.held++; return ref.Library == "yt" }
func (c counting) Skip(source.Ref) bool           { *c.skips++; return false }
func (c counting) Failed(source.Ref, func()) bool { return false }
func (c counting) Stamp() uint64                  { return *c.stamp }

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
			p.askedDuring = 1 // a's one look for a held song behind it is made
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
		"auto":     func() { q.ExtendAuto(some(), nil) },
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
func idle(t testing.TB, p *Player, ctx context.Context) Status {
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

func TestAMixedQueueGoesOnWhileOneServiceRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		r := newRefusing(s.T)
		r.set(true, false)
		p, h, ctx := startHeld(s.T, r)

		s.Step("its tracks are passed over, nothing is asked for them and the reason is told once")
		require.NoError(s, p.Play(ctx, mixed("a", "y1", "y2", "b", "y3", "c"), 0, Origin{}))
		require.Eventually(s, func() bool { return len(h.tracks()) == 3 && h.tracks()[2] == "c" }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(s, []string{"a", "b", "c"}, h.tracks())
		for _, id := range r.lookups() {
			assert.Equal(s, "y1", id, "nothing is asked for the tracks passed over")
		}
		assert.Equal(s, []string{"botCheck"}, h.codes())

		s.Step("once the service answers again they play")
		r.set(false, false)
		require.NoError(s, p.Play(ctx, mixed("a", "y1", "b"), 0, Origin{}))
		require.Eventually(s, func() bool { return len(h.tracks()) == 6 }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(s, []string{"a", "y1", "b"}, h.tracks()[3:])
		assert.Len(s, h.codes(), 1)

		s.Step("a shuffle starts with a track that can play, asking and telling nothing")
		require.NoError(s, p.Stop(ctx))
		writeWAV(s.T, r.file, 100) // long, or it is at once late enough to ask for the next held one
		r.set(true, true)
		asked := len(r.lookups())
		for i := range 6 {
			require.NoError(s, p.PlayShuffled(ctx, mixed("y1", "y2", "y3", "y4", "a"), Origin{}, StartPlaying))
			q, err := p.Queue(ctx)
			require.NoError(s, err)
			require.Equal(s, "a", q.Items[q.Index].Track.ID, "start %d", i)
		}
		assert.Len(s, r.lookups(), asked)
		assert.Len(s, h.codes(), 1)
	})
}

func TestATrackTheUserPickedReportsItsRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		r := newRefusing(s.T)
		r.set(true, true)
		p, h, ctx := startHeld(s.T, r)
		index := func() int {
			s.Helper()
			q, err := p.Queue(ctx)
			require.NoError(s, err)
			return q.Index
		}

		s.Step("a play, a jump and a toggle each answer with the refusal and stay on it")
		require.ErrorIs(s, p.Play(ctx, mixed("y1", "a", "y2", "b"), 0, Origin{}), source.ErrBotCheck)
		assert.Equal(s, 0, index())
		require.ErrorIs(s, p.Jump(ctx, 2), source.ErrBotCheck)
		assert.Equal(s, 2, index())
		require.ErrorIs(s, p.Toggle(ctx), source.ErrBotCheck, "play pressed on it again")
		assert.Equal(s, 2, index())
		assert.Equal(s, []string{"y1", "y2", "y2"}, r.lookups())
		assert.Empty(s, h.tracks())

		s.Step("next moves on from it")
		require.NoError(s, p.Next(ctx))
		assert.Equal(s, 3, index())

		s.Step("a picked restricted track stops there as well")
		r.set(false, false)
		require.ErrorIs(s, p.Play(ctx, mixed("yr1", "a"), 0, Origin{}), source.ErrAgeRestricted)
		assert.Equal(s, "yr1", idle(s, p, ctx).Track.ID)
	})
}

func TestStopAfterThisTrackHoldsForARefusedOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		r := newRefusing(s.T)
		r.set(true, false)
		p, h, ctx := startHeld(s.T, r)
		require.NoError(s, p.PlayShuffled(ctx, mixed("a"), Origin{}, StartPlaying))
		// not picked by the user, as after a track ends
		ends := func(first string) Status {
			s.Helper()
			require.NoError(s, p.do(ctx, func(ctx context.Context) error {
				p.stop(ctx)
				p.queue.Replace(mixed(first, "b"), 0, Origin{})
				p.sleep = Sleep{Mode: SleepEndOfTrack}
				if err := p.loadCurrent(ctx, 0, true); !errors.Is(err, errLoading) {
					return err
				}
				return nil
			}))
			return idle(s, p, ctx)
		}

		for _, c := range []struct {
			step, track string
			held        bool
		}{
			{"a refusal found now stops on the track", "y1", false},
			{"so does a known one", "y1", true},
			{"and a restricted track", "yr1", false},
		} {
			s.Step(c.step)
			r.set(true, c.held)
			st := ends(c.track)
			assert.Equal(s, c.track, st.Track.ID)
			assert.Equal(s, StateStopped, st.State)
		}
		assert.NotContains(s, h.tracks(), "b")
	})
}

func TestRestrictedTracksArePassedOver(t *testing.T) {
	t.Run("in a mixed queue, telling the reason once", func(t *testing.T) {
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
			assert.Equal(t, []string{"botCheck"}, h.codes())
		})
	})
	for _, repeat := range []string{RepeatOff, RepeatAll, RepeatOne} {
		t.Run("a run of them is tried once and slowly, repeat "+repeat, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				p, h, ctx := startHeld(t, r)
				p.passPause = 50 * time.Millisecond
				require.NoError(t, p.SetRepeat(ctx, repeat))
				start := time.Now()
				_ = p.PlayShuffled(ctx, mixed("yr1", "yr2", "yr3", "yr4"), Origin{}, StartPlaying)
				st := idle(t, p, ctx)
				assert.Equal(t, StateStopped, st.State)
				assert.ElementsMatch(t, []string{"yr1", "yr2", "yr3", "yr4"}, r.lookups())
				assert.GreaterOrEqual(t, time.Since(start), 3*p.passPause)
				assert.Equal(t, []string{"botCheck"}, h.codes())
			})
		})
	}
}

// order is the queue's ids, the current one in brackets, Play next ones with +.
func order(q *Queue) []string {
	var out []string
	for i, it := range q.items {
		id := it.Track.ID
		if it.Next {
			id += "+"
		}
		if i == q.cur {
			id = "[" + id + "]"
		}
		out = append(out, id)
	}
	return out
}

// A song that stands in for held ones is brought forward, so those stay to come.
func TestAStandInLeavesTheHeldSongsUpNext(t *testing.T) {
	held := func(it Item) bool { return it.Track.Library == "yt" }
	advance := func(q *Queue) { q.Advance() }
	for _, tt := range []struct {
		name  string
		ids   []string
		start int
		setup func(*Queue)
		move  func(*Queue)
		want  []string
	}{
		{"the end of a track", []string{"a", "y1", "y2", "b", "c"}, 0, nil, advance,
			[]string{"a", "[b]", "y1", "y2", "c"}},
		{"a held current that never started", []string{"y1", "y2", "b"}, 0, nil, func(q *Queue) { q.PassHeld() },
			[]string{"[b]", "y1", "y2"}},
		{"a finished current stays behind", []string{"y1", "y2", "b"}, 0, nil, advance,
			[]string{"y1", "[b]", "y2"}},
		{"one passed for good stays behind", []string{"a", "x", "y1", "b"}, 0,
			func(q *Queue) { q.blocked = func(it Item) bool { return it.Track.ID == "x" } }, advance,
			[]string{"a", "x", "[b]", "y1"}},
		{"a failed one stays behind", []string{"a", "y1", "b"}, 0,
			func(q *Queue) { q.fail(q.items[1].UID) }, advance, []string{"a", "y1", "[b]"}},
		{"from before the current one with repeat all", []string{"b", "a", "y1"}, 1,
			func(q *Queue) { require.NoError(t, q.SetRepeat(RepeatAll)) }, advance,
			[]string{"a", "[b]", "y1"}},
		{"round the end with repeat all", []string{"y1", "b", "a"}, 2,
			func(q *Queue) { require.NoError(t, q.SetRepeat(RepeatAll)) }, advance,
			[]string{"[b]", "y1", "a"}},
		{"only held ones left", []string{"a", "y1", "y2"}, 0, nil, advance, []string{"a", "[y1]", "y2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQueue()
			q.held = held
			q.Replace(mixed(tt.ids...), tt.start, Origin{Kind: "playlist"})
			if tt.setup != nil {
				tt.setup(q)
			}
			tt.move(q)
			assert.Equal(t, tt.want, order(q))
			assert.False(t, q.Origin().Modified)
		})
	}
}

func TestPlayNextSongsPutBackKeepTheirPlace(t *testing.T) {
	q := NewQueue()
	refusing := false
	q.held = func(it Item) bool { return refusing && it.Track.Library == "yt" }
	q.Replace(mixed("a", "b", "c"), 0, Origin{})
	q.Add(mixed("y1", "y2"), true)
	q.Advance() // y1 was due
	require.Equal(t, []string{"a", "[y1]", "y2+", "b", "c"}, order(q))
	refusing = true
	q.PassHeld()
	assert.Equal(t, []string{"a", "[b]", "y1+", "y2+", "c"}, order(q))
	q.Add(mixed("d"), true)
	assert.Equal(t, []string{"a", "[b]", "y1+", "y2+", "d+", "c"}, order(q))
	q.SetShuffle(true)
	assert.Equal(t, []string{"[b]", "y1+", "y2+", "d+"}, order(q)[:4])
	q.SetShuffle(false)
	assert.Equal(t, []string{"a", "[b]", "y1+", "y2+", "d+", "c"}, order(q))
}

// A rule to stop after a held song holds on while another stands in for it.
func TestAHeldSongIsNotPassedOverForTheSleepTimer(t *testing.T) {
	q := NewQueue()
	q.skip = func(Item) bool { return false }
	q.held = func(it Item) bool { return it.Track.Library == "yt" }
	q.Replace(mixed("a", "y1", "b"), 0, Origin{})
	assert.False(t, q.PassesOver(q.items[1].UID))
}

func upNext(t testing.TB, p *Player, ctx context.Context) []string {
	t.Helper()
	var out []string
	require.NoError(t, p.do(ctx, func(context.Context) error { out = order(p.queue); return nil }))
	return out
}

// Play next songs that are refused when due come up after the songs that stood
// in, once the service answers again.
func TestPlayNextSongsRefusedWhenDueAreNotLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.Play(ctx, mixed("a", "y5", "b", "c"), 0, Origin{}))
		r.set(true, false) // before y1 is looked up ahead
		require.NoError(t, p.Enqueue(ctx, mixed("y1", "y2", "y3"), true))
		require.Eventually(t, func() bool { return len(h.codes()) > 0 }, testenv.Wait, 5*time.Millisecond)
		time.Sleep(10 * time.Second)

		assert.Equal(t, []string{"a", "b", "c"}, h.tracks())
		assert.Equal(t, []string{"a", "b", "c", "[y1]", "y2+", "y3+", "y5"}, upNext(t, p, ctx))
		// why songs are passed over, then the error of the one it stops on
		assert.Equal(t, []string{"botCheck", "botCheck"}, h.codes())
		assert.Equal(t, []any{true, nil}, h.others())

		r.set(false, false)
		require.NoError(t, p.Toggle(ctx))
		require.Eventually(t, func() bool { return len(h.tracks()) == 7 }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(t, []string{"a", "b", "c", "y1", "y2", "y3", "y5"}, h.tracks())
	})
}

// The first song passed over is asked for once, in the last minute of the one
// that stands in.
func TestAStandInsLastMinuteAsksForTheSongItPassed(t *testing.T) {
	for _, answers := range []bool{true, false} {
		t.Run(fmt.Sprintf("answers %t", answers), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				writeWAV(t, r.file, 3)
				r.set(true, false)
				p, h, ctx := startHeld(t, r)
				require.NoError(t, p.Play(ctx, mixed("a", "y1", "b"), 0, Origin{}))
				require.Eventually(t, func() bool { return r.Held(source.Ref{Library: "yt"}) }, testenv.Wait, time.Millisecond)
				asked := len(r.lookups())
				if answers {
					r.set(false, true) // still held, though the service is back
				}
				require.Eventually(t, func() bool { l := h.tracks(); return l[len(l)-1] == "b" }, testenv.Wait, time.Millisecond)
				time.Sleep(time.Second)
				assert.Equal(t, asked+1, len(r.lookups()), "asked once")
				assert.Equal(t, []string{"botCheck"}, h.codes(), "a refusal isn't told again")
				time.Sleep(10 * time.Second)

				want := []string{"a", "b"}
				if answers {
					want = []string{"a", "b", "y1"}
				}
				assert.Equal(t, want, h.tracks())
			})
		})
	}
}

// With only held songs left, auto-continue gets its turn before playback stops
// on them.
func TestAutoContinueGoesOnWhileOnlyHeldSongsAreLeft(t *testing.T) {
	for _, tt := range []struct {
		name  string
		found []source.Track
		play  []string
		queue []string
	}{
		{"it finds a song", mixed("z"), []string{"a", "z"}, []string{"a", "z", "[y1]", "y2"}},
		{"it finds nothing", nil, []string{"a"}, []string{"a", "[y1]", "y2"}},
		{"it finds only held ones", mixed("y3"), []string{"a"}, []string{"a", "[y1]", "y2", "y3"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				r.set(true, false)
				h := &heard{}
				found := tt.found
				p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
					p.cfg.Publish = h.publish
					p.opts.AutoContinue = ContinueSimilar
					p.cfg.Continue = func(_ context.Context, _ string, _ []source.Track, have map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
						out := slices.DeleteFunc(found, func(t source.Track) bool { return have[t.Ref()] })
						found = nil // there is no more to it
						return out, nil, nil
					}
				})
				require.NoError(t, p.Play(ctx, mixed("a", "y1", "y2"), 0, Origin{}))
				time.Sleep(30 * time.Second)

				assert.Equal(t, tt.play, h.tracks())
				assert.Equal(t, tt.queue, upNext(t, p, ctx))
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StateStopped, st.State)
				assert.Equal(t, "y1", st.Track.ID)
				assert.Contains(t, h.codes(), "botCheck")
			})
		})
	}
}

// A feed is asked for more once only held songs are left, however many of them.
func TestAFeedGoesOnWhileOnlyHeldSongsAreLeft(t *testing.T) {
	held := make([]string, feedLow+5)
	for i := range held {
		held[i] = fmt.Sprintf("y%d", i)
	}
	for name, more := range map[string][]source.Track{"it has more": mixed("z"), "it is spent": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				r.set(true, true)
				p, h, ctx := startHeld(t, r)
				feed := &fakeFeed{batches: [][]source.Track{mixed(append([]string{"a"}, held...)...)}}
				if more != nil {
					feed.batches = append(feed.batches, more)
				}
				require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
				time.Sleep(30 * time.Second)

				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StateStopped, st.State)
				assert.Equal(t, "yt", st.Track.Library, "it ends on a held song")
				want := []string{"a"}
				if more != nil {
					want = []string{"a", "z"}
				}
				assert.Equal(t, want, h.tracks())
				assert.Contains(t, h.codes(), "botCheck")
			})
		})
	}
}

// A receiver that goes on to the next song it has leaves the held ones up next.
func TestAReceiverMovingOnKeepsTheHeldSongs(t *testing.T) {
	r := newRefusing(t)
	p, h, ctx := startHeld(t, r)
	remote := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, remote, false))
	require.NoError(t, p.Play(ctx, mixed("a", "y1", "y2", "b", "c"), 0, Origin{}))
	r.set(true, true)
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	remote.take()
	require.NoError(t, p.do(ctx, func(context.Context) error { p.refusals["yt"] = source.ErrBotCheck; return nil }))
	assert.Empty(t, h.codes())
	require.NoError(t, p.RemoteUpdate(ctx, q.Items[3].UID, 0, false, -1))
	assert.Equal(t, []any{true}, h.others(), "told as the receiver starts the song standing in")
	assert.Equal(t, []string{"a", "[b]", "y1", "y2", "c"}, upNext(t, p, ctx))
	remote.mu.Lock()
	defer remote.mu.Unlock()
	assert.Equal(t, []string{"a", "b", "y1", "y2", "c"}, remote.loaded, "the receiver has the new order")
}

// refusingAfterFirst gives one stream of the service and refuses from then on.
type refusingAfterFirst struct{ heldResolver }

func (r refusingAfterFirst) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	st, err := r.heldResolver.Stream(ctx, ref)
	if ref.Library == "yt" && err == nil && len(r.lookups()) == 1 {
		r.set(true, false)
	}
	return st, err
}

type failingFeed struct{ first []source.Track }

func (f *failingFeed) Next(context.Context, int) ([]source.Track, error) {
	if out := f.first; out != nil {
		f.first = nil
		return out, nil
	}
	return nil, errors.New("down")
}

// longList is the ids as tracks of secs seconds, played from a file that long.
func longList(t *testing.T, r heldResolver, secs float64, ids ...string) []source.Track {
	writeWAV(t, r.file, secs)
	out := mixed(ids...)
	for i := range out {
		out[i].Duration = secs
	}
	return out
}

func yts(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("y%d", i)
	}
	return out
}

// A song of the refusing service that played to its end is done with.
func TestAFinishedSongOfARefusingServiceIsNotPlayedAgain(t *testing.T) {
	for name, more := range map[string][]source.Track{"the feed brings a song": mixed("z"), "the feed is spent": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := refusingAfterFirst{newRefusing(t)}
				feed := &fakeFeed{batches: [][]source.Track{longList(t, r.heldResolver, 100, yts(feedLow+5)...)}}
				if more != nil {
					feed.batches = append(feed.batches, more)
				}
				h := &heard{}
				p, ctx := startBuiltinPlayer(t, r, func(p *Player) { p.cfg.Publish = h.publish })
				require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
				time.Sleep(300 * time.Second)

				played := h.tracks()
				require.NotEmpty(t, played)
				assert.Equal(t, more != nil, len(played) == 2 && played[1] == "z", "%v", played)
				assert.Len(t, played, 1+len(more), "%v", played)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StateStopped, st.State)
				assert.NotEqual(t, played[0], st.Track.ID)
				assert.Contains(t, h.codes(), "botCheck")
			})
		})
	}
}

func TestNextLeavesARefusedSongOnceTheServiceAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 60, "y1", "y2", "y3")
		r.set(true, false)
		p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
			p.opts.AutoContinue = ContinueSimilar
			p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				return nil, nil, errors.New("down")
			}
		})
		require.ErrorIs(t, p.Play(ctx, list, 0, Origin{}), source.ErrBotCheck)
		idle(t, p, ctx)
		r.set(false, true)
		require.NoError(t, p.Next(ctx))
		assert.Equal(t, "y2", idle(t, p, ctx).Track.ID)
	})
}

// The held song takes its turn even while more tracks can't be fetched.
func TestAHeldSongIsAskedWhileTheFeedFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 100, "a", "y1", "y2")
		r.set(true, true)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.PlayFeed(ctx, &failingFeed{list}, Origin{Kind: "tracks"}, StartPlaying))
		time.Sleep(70 * time.Second)
		r.set(false, true) // still held, though the service is back
		time.Sleep(300 * time.Second)
		assert.Len(t, h.tracks(), 3, "%v", h.tracks())
	})
}

// A feed of nothing but held songs isn't drained into the queue.
func TestAFeedOfHeldSongsOnlyIsNotAskedForEver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		r.set(true, true)
		feed := &fakeFeed{batches: [][]source.Track{mixed(append([]string{"a"}, yts(feedLow+5)...)...)}}
		for range 50 {
			feed.batches = append(feed.batches, mixed(yts(feedLow+5)...))
		}
		p, _, ctx := startHeld(t, r)
		require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
		time.Sleep(60 * time.Second)
		feed.mu.Lock()
		defer feed.mu.Unlock()
		assert.Greater(t, len(feed.batches), 40)
	})
}

// A song that was heard in part isn't started over after the others.
func TestASongStoppedPartWayIsNotPlayedAgain(t *testing.T) {
	stalls := func(p *Player, ctx context.Context, r heldResolver) {
		r.set(false, true)
		it, _ := p.queue.Current()
		p.giveUpOn(ctx, it)
	}
	breaksOff := func(p *Player, ctx context.Context, r heldResolver) {
		r.set(true, false)
		it, _ := p.queue.Current()
		p.cut = cutOff{uid: it.UID, at: p.pos, tries: len(cutWaits)}
		delete(p.streams, it.UID)
		_ = p.reloadCurrent(ctx, p.pos, true)
	}
	for name, stop := range map[string]func(*Player, context.Context, heldResolver){"the server stalls": stalls, "the stream breaks off": breaksOff} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				list := longList(t, r, 100, "y1", "b", "c")
				p, h, ctx := startHeld(t, r)
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				time.Sleep(60 * time.Second)
				require.NoError(t, p.do(ctx, func(ctx context.Context) error { stop(p, ctx, r); return nil }))
				time.Sleep(time.Second)
				r.set(false, false) // the hold is over while b plays
				require.NoError(t, p.do(ctx, func(ctx context.Context) error { p.syncNext(ctx); return nil }))
				time.Sleep(300 * time.Second)
				assert.Equal(t, []string{"y1", "b", "c"}, h.tracks())
				if name == "the stream breaks off" {
					assert.Contains(t, h.others(), true)
				}
			})
		})
	}
}

// Songs passed over are told of as soon as a continued one is lined up.
func TestAContinuedSongTellsOfTheOnesItPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 100, "a", "y1", "y2")
		r.set(true, false)
		h := &heard{}
		found := mixed("z")
		p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
			p.cfg.Publish = h.publish
			p.opts.AutoContinue = ContinueSimilar
			p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				out := found
				found = nil
				return out, nil, nil
			}
		})
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		time.Sleep(150 * time.Second)
		assert.Equal(t, []string{"a", "z"}, h.tracks())
		assert.Equal(t, []string{"botCheck"}, h.codes())
		assert.Equal(t, []any{true}, h.others())
	})
}

func TestASongThatStartsOverAsksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 100, "b", "y1", "y2")
		r.set(true, false)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.SetRepeat(ctx, RepeatAll))
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		time.Sleep(350 * time.Second)
		assert.Equal(t, []string{"botCheck"}, h.codes(), "told once that it repeats in place of the others")
		r.set(false, true)
		time.Sleep(200 * time.Second)
		assert.Contains(t, h.tracks(), "y1")
	})
}

// Why songs are passed over is told when the one standing in starts, not while
// the song before it still plays.
func TestASongStandingInSaysSoWhenItStarts(t *testing.T) {
	for _, tt := range []struct {
		name   string
		cont   bool // the song standing in is one continuing brings
		change func(*Player, context.Context) error
		back   bool // the service answers again before the change
	}{
		{name: "after a song ends"},
		{name: "after Next", change: func(p *Player, ctx context.Context) error { return p.Next(ctx) }},
		{name: "after a continued song is lined up", cont: true},
		{name: "not when the service is back by then", back: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				ids := []string{"a", "y1", "b"}
				if tt.cont {
					ids = []string{"a", "y1", "y2"}
				}
				list := longList(t, r, 100, ids...)
				r.set(true, false)
				h := &heard{}
				found := mixed("z")
				p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
					p.cfg.Publish = h.publish
					if !tt.cont {
						return
					}
					p.opts.AutoContinue = ContinueSimilar
					p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
						out := found
						found = nil
						return out, nil, nil
					}
				})
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				time.Sleep(70 * time.Second)
				require.True(t, r.Held(source.Ref{Library: "yt"}), "refused ahead")
				assert.Empty(t, h.codes(), "not while the first song plays")
				if tt.back {
					r.set(false, false)
				}
				if tt.change != nil {
					require.NoError(t, tt.change(p, ctx))
				}
				time.Sleep(60 * time.Second)
				want := []any{true}
				if tt.back {
					want = []any{}
				}
				assert.Len(t, h.tracks(), 2, "%v", h.tracks())
				assert.Equal(t, want, h.others())
			})
		})
	}
}

// A refusal after the service worked again is told again, also when a lookup
// ahead of time was what showed that it worked.
func TestARefusalAfterTheServiceWorkedIsToldAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 100, "a", "y1", "b", "c", "y2", "d")
		r.set(true, false)
		p, h, ctx := startHeld(t, r)
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		time.Sleep(120 * time.Second) // b stands in
		require.Len(t, h.codes(), 1)
		r.set(false, false)
		require.NoError(t, p.Enqueue(ctx, mixed("e"), false)) // looks y1 up ahead
		time.Sleep(200 * time.Second)                         // y1, then c
		r.set(true, false)
		require.NoError(t, p.do(ctx, func(ctx context.Context) error {
			next, _ := p.queue.Peek()
			delete(p.streams, next.UID)
			p.dropNext(ctx)
			p.syncNext(ctx)
			return nil
		}))
		time.Sleep(100 * time.Second)
		assert.Equal(t, []any{true, true}, h.others())
	})
}

func TestAHoldThatEndsDuringTheWaitPlaysTheRefusedSong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 10, "a", "y1", "y2")
		r.set(true, true)
		h := &heard{}
		p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
			p.cfg.Publish = h.publish
			p.opts.AutoContinue = ContinueSimilar
			p.cfg.Continue = func(ctx context.Context, _ string, _ []source.Track, _ map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
				select {
				case <-time.After(20 * time.Second):
					return mixed("z"), nil, nil
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				}
			}
		})
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		time.Sleep(15 * time.Second)
		r.set(false, false)
		time.Sleep(100 * time.Second)
		require.Greater(t, len(h.tracks()), 1)
		assert.Equal(t, "y1", h.tracks()[1], "%v", h.tracks())
	})
}

func TestASongThatBrokeOffKeepsItsPlaceAmongRefusedOnes(t *testing.T) {
	for name, cont := range map[string]bool{"without continuing": false, "continuing finds nothing": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				list := longList(t, r, 100, "y1", "y2", "y3")
				p, ctx := startBuiltinPlayer(t, r, func(p *Player) {
					if !cont {
						return
					}
					p.opts.AutoContinue = ContinueSimilar
					p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
						return nil, nil, nil
					}
				})
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				time.Sleep(60 * time.Second)
				r.set(true, false)
				require.NoError(t, p.do(ctx, func(ctx context.Context) error {
					it, _ := p.queue.Current()
					p.cut = cutOff{uid: it.UID, at: p.pos, tries: len(cutWaits)}
					delete(p.streams, it.UID)
					_ = p.reloadCurrent(ctx, p.pos, true)
					return nil
				}))
				time.Sleep(20 * time.Second)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, "y1", st.Track.ID)
				assert.Greater(t, st.Position, 50.0)
			})
		})
	}
}

// Playback that waits on a failing feed asks for the refused song again.
func TestARefusedSongIsAskedAgainWhileTheFeedFails(t *testing.T) {
	for name, stillHeld := range map[string]bool{"the hold is over": false, "still held but the service answers": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRefusing(t)
				list := longList(t, r, 100, "a", "y1", "y2")
				r.set(true, true)
				p, h, ctx := startHeld(t, r)
				require.NoError(t, p.PlayFeed(ctx, &failingFeed{list}, Origin{Kind: "tracks"}, StartPlaying))
				time.Sleep(110 * time.Second)
				require.Len(t, h.tracks(), 1)
				r.set(false, stillHeld)
				time.Sleep(60 * time.Second)
				assert.Len(t, h.tracks(), 2, "%v", h.tracks())
			})
		})
	}
}

func TestAQueueStoppedOnARefusedSongHasNotEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefusing(t)
		list := longList(t, r, 100, "a", "y1", "y2")
		r.set(true, false)
		p, _, ctx := startHeld(t, r)
		require.NoError(t, p.Play(ctx, list, 0, Origin{}))
		time.Sleep(200 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StateStopped, st.State)
		assert.False(t, st.Ended)
	})
}
