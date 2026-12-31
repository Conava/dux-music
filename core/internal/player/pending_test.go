package player

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func startBuiltinPlayer(t *testing.T, res Resolver, change ...func(*Player)) (*Player, context.Context) {
	t.Helper()
	useNull(t)
	dir := t.TempDir()
	p := New(Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Options: DefaultOptions()})
	for _, f := range change {
		f(p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return p, run(t, ctx, p)
}

// dueResolver notes which tracks it is told are due.
type dueResolver struct {
	pathResolver
	mu  *sync.Mutex
	due *[][]string
}

func (r dueResolver) StreamsDue(refs []source.Ref) {
	ids := []string{}
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	r.mu.Lock()
	*r.due = append(*r.due, ids)
	r.mu.Unlock()
}

// aheadResolver has every track but b, whose due lookup waits until it is ended.
type aheadResolver struct {
	pathResolver
	began, ended chan string
}

func (r aheadResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if ref.ID != "b" {
		return r.pathResolver.Stream(ctx, ref)
	}
	if source.UrgencyOf(ctx) < source.Due {
		return Stream{}, source.ErrBotCheck
	}
	r.began <- ref.ID
	<-ctx.Done()
	r.ended <- ref.ID
	return Stream{}, ctx.Err()
}

func TestTheLookupAheadEndsWhenItsTrackIsNotNextAnyMore(t *testing.T) {
	for name, leave := range map[string]func(ctx context.Context, p *Player) error{
		"stop":         func(ctx context.Context, p *Player) error { return p.Stop(ctx) },
		"clear":        func(ctx context.Context, p *Player) error { return p.Clear(ctx, false) },
		"clear around": func(ctx context.Context, p *Player) error { return p.Clear(ctx, true) },
		"remove":       func(ctx context.Context, p *Player) error { return p.Remove(ctx, 1) },
		"move":         func(ctx context.Context, p *Player) error { return p.Move(ctx, 1, 2) },
		"play next":    func(ctx context.Context, p *Player) error { return p.Enqueue(ctx, tracks("c"), true) },
		"jump":         func(ctx context.Context, p *Player) error { return p.Jump(ctx, 2) },
		"another queue": func(ctx context.Context, p *Player) error {
			return p.Play(ctx, tracks("c"), 0, Origin{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				res := aheadResolver{pathResolver{"a": filepath.Join(dir, "a.wav"), "c": filepath.Join(dir, "c.wav")}, make(chan string, 4), make(chan string, 4)}
				writeWAV(t, res.pathResolver["a"], 30)
				writeWAV(t, res.pathResolver["c"], 30)
				p, ctx := startBuiltinPlayer(t, res)
				require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
				select {
				case <-res.began:
				case <-time.After(5 * time.Second):
					t.Fatal("b was never looked up")
				}
				require.NoError(t, leave(ctx, p))
				select {
				case <-res.ended:
				case <-time.After(5 * time.Second):
					t.Fatal("the lookup went on")
				}
			})
		})
	}
}

// gateResolver answers for the ids in held once release is closed, and a
// lookup whose caller left reports its id on left.
type gateResolver struct {
	pathResolver
	held    map[string]bool
	release chan struct{}
	left    chan string
}

func newGate(files pathResolver, held ...string) gateResolver {
	r := gateResolver{files, map[string]bool{}, make(chan struct{}), make(chan string, 8)}
	for _, id := range held {
		r.held[id] = true
	}
	return r
}

func (r gateResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if r.held[ref.ID] {
		select {
		case <-r.release:
		case <-ctx.Done():
			r.left <- ref.ID
			return Stream{}, ctx.Err()
		}
	}
	return r.pathResolver.Stream(ctx, ref)
}

// wavs writes a file of seconds length for every id.
func wavs(t testing.TB, seconds float64, ids ...string) pathResolver {
	t.Helper()
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range ids {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], seconds)
	}
	return res
}

// within is what arrives on c, and fails the test if nothing does.
func within[T any](t testing.TB, c <-chan T, what string) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(testenv.Wait):
		require.FailNow(t, what)
	}
	return v
}

func TestAPlayIsShownBeforeItsStreamResolves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		res := newGate(wavs(s, 30, "old", "new", "newer"), "new", "newer")
		ev := &events{}
		p, ctx := startBuiltinPlayer(s.T, res, func(p *Player) { p.cfg.Publish = ev.publish })
		require.NoError(s, p.Play(ctx, tracks("old"), 0, Origin{Kind: "album", ID: "old"}))
		require.Eventually(s, func() bool { st, _ := p.Status(ctx); return st.Position > 0.2 }, testenv.Wait, 10*time.Millisecond)

		s.Step("a new play names its queue and track at once, and the old sound stops")
		taken, first := make(chan struct{}), make(chan error, 1)
		go func() {
			first <- p.Play(WithApplied(ctx, func() { close(taken) }), tracks("new"), 0, Origin{Kind: "album", ID: "new"})
		}()
		within(s, taken, "the play never took effect")
		q, st := ev.last()
		assert.Equal(s, "new", q.Origin.ID, "the queue event names the new origin")
		require.Len(s, q.Items, 1)
		assert.Equal(s, "new", q.Items[0].Track.ID)
		require.NotNil(s, st.Track)
		assert.Equal(s, "new", st.Track.ID)
		assert.True(s, st.Loading)
		assert.Zero(s, st.Position)
		now, err := p.Status(ctx)
		require.NoError(s, err)
		assert.Zero(s, now.Position, "the old track no longer plays")

		s.Step("a second start ends the first's lookup, which answers without an error")
		second := make(chan error, 1)
		go func() { second <- p.Play(ctx, tracks("newer"), 0, Origin{Kind: "album", ID: "newer"}) }()
		assert.Equal(s, "new", within(s, res.left, "the first lookup went on"))
		assert.NoError(s, within(s, first, "the first play never answered"))
		synctest.Wait()
		now, err = p.Status(ctx)
		require.NoError(s, err)
		assert.True(s, now.Loading, "the late first lookup leaves the second one pending")

		s.Step("only the second one plays once it resolves")
		close(res.release)
		require.NoError(s, within(s, second, "the second play never answered"))
		require.Eventually(s, func() bool {
			_, st := ev.last()
			return st.Track != nil && st.Track.ID == "newer" && !st.Loading
		}, testenv.Wait, 10*time.Millisecond)
		q, _ = ev.last()
		assert.Equal(s, "newer", q.Origin.ID)
	})
}

// pending is the entry being looked up, and whether it is loaded to play.
func pending(ctx context.Context, p *Player) (id string, play bool) {
	_ = p.do(ctx, func(context.Context) error {
		if p.loading != nil {
			id, play = p.queue.Items()[p.queue.Index()].Track.ID, p.loading.play
		}
		return nil
	})
	return id, play
}

func TestATrackStillLoadingTakesEveryControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		res := newGate(wavs(s, 20, "a", "b", "c"), "a", "b", "c")
		p, ctx := startBuiltinPlayer(s.T, res)
		go func() { _ = p.Play(ctx, tracks("a", "b", "c"), 0, Origin{Kind: "album", ID: "x"}) }()
		require.Eventually(s, func() bool { st, _ := p.Status(ctx); return st.Loading }, testenv.Wait, time.Millisecond)
		lands := func(want string, skip func() error) {
			s.Helper()
			go func() { _ = skip() }()
			var play bool
			require.Eventually(s, func() bool {
				var id string
				id, play = pending(ctx, p)
				return id == want
			}, testenv.Wait, time.Millisecond, "the start didn't go on with %s", want)
			assert.True(s, play, "%s is loaded to play", want)
		}

		s.Step("next ends the lookup and the track skipped to is still to play")
		lands("b", func() error { return p.Next(ctx) })
		assert.Equal(s, "a", within(s, res.left, "the lookup of a track nobody waits for went on"))

		s.Step("so is the one previous goes back to")
		lands("a", func() error { return p.Previous(ctx) })

		s.Step("and the one that takes a removed entry's place")
		lands("b", func() error { return p.Remove(ctx, 0) })

		s.Step("pause and toggle are taken while it loads, and hold once it has")
		state := func() State {
			st, err := p.Status(ctx)
			require.NoError(s, err)
			return st.State
		}
		assert.Equal(s, StatePlaying, state(), "a loading track shows as playing")
		require.NoError(s, p.Pause(ctx))
		assert.Equal(s, StatePaused, state())
		require.NoError(s, p.Toggle(ctx))
		assert.Equal(s, StatePlaying, state())
		require.NoError(s, p.Toggle(ctx))
		assert.Equal(s, StatePaused, state())
		close(res.release)
		require.Eventually(s, func() bool { st, _ := p.Status(ctx); return !st.Loading }, testenv.Wait, time.Millisecond)
		assert.Equal(s, StatePaused, state())
	})
}

// refusingResolver fails every lookup with err once release, if set, is closed.
type refusingResolver struct {
	mu      sync.Mutex
	err     error
	release chan struct{}
	asked   []string
}

func (r *refusingResolver) next(err error) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err, r.release = err, make(chan struct{})
	return r.release
}

func (r *refusingResolver) lookups() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func (r *refusingResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	r.mu.Lock()
	r.asked = append(r.asked, ref.ID)
	err, release := r.err, r.release
	r.mu.Unlock()
	<-release
	return Stream{}, err
}

func TestAStreamTheServiceRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		res := &refusingResolver{}
		release := res.next(source.ErrBotCheck)
		ev := &events{}
		errs := make(chan map[string]string, 8)
		p, ctx := startBuiltinPlayer(s.T, res, func(p *Player) {
			p.cfg.Publish = func(topic string, data any) {
				ev.publish(topic, data)
				if topic == TopicError {
					errs <- data.(map[string]string)
				}
			}
		})

		s.Step("the play answers with the error and shows its track stopped, not skipping on")
		played := make(chan error, 1)
		go func() { played <- p.Play(ctx, tracks("x", "y", "z"), 0, Origin{Kind: "album", ID: "x"}) }()
		require.Eventually(s, func() bool { q, st := ev.last(); return q.Origin.ID == "x" && st.Loading }, testenv.Wait, 5*time.Millisecond)
		close(release)
		require.ErrorIs(s, within(s, played, "the play never answered"), source.ErrBotCheck)
		_, st := ev.last()
		assert.False(s, st.Loading)
		assert.Equal(s, StateStopped, st.State)
		require.NotNil(s, st.Track)
		assert.Equal(s, "x", st.Track.ID)
		assert.Equal(s, []string{"x"}, res.lookups())

		s.Step("a play answered before the lookup ends publishes the failure with its code")
		for len(errs) > 0 {
			<-errs
		}
		release = res.next(source.ErrBotCheck)
		require.NoError(s, p.do(ctx, func(context.Context) error { p.replyAfter = 50 * time.Millisecond; return nil }))
		require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{}))
		now, err := p.Status(ctx)
		require.NoError(s, err)
		assert.True(s, now.Loading)
		close(release)
		assert.Equal(s, source.ErrBotCheck.Code, within(s, errs, "the failure was never published")["code"])

		s.Step("so does one whose caller has left")
		release = res.next(fmt.Errorf("stream: %w", source.ErrNeedsYtDlp))
		require.NoError(s, p.do(ctx, func(context.Context) error { p.replyAfter = time.Minute; return nil }))
		playCtx, leave := context.WithCancel(ctx)
		go func() { time.Sleep(50 * time.Millisecond); leave() }()
		require.Error(s, p.Play(playCtx, tracks("b"), 0, Origin{}))
		close(release)
		e := within(s, errs, "no error reached the UI")
		assert.Equal(s, "needsYtDlp", e["code"])
		assert.Contains(s, e["message"], "yt-dlp")
	})
}

// lookupResolver notes which tracks it is told are due and how urgently b was
// asked for; with picky set it has b only for a caller that needs it soon.
type lookupResolver struct {
	pathResolver
	picky bool
	// copies plays every song from a copy, named with "-copy".
	copies bool
	mu     sync.Mutex
	due    [][]string
	asked  []source.Urgency
}

func (r *lookupResolver) StreamsDue(refs []source.Ref) {
	ids := []string{}
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	r.mu.Lock()
	r.due = append(r.due, ids)
	r.mu.Unlock()
}

func (r *lookupResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if ref.ID == "b" {
		u := source.UrgencyOf(ctx)
		r.mu.Lock()
		r.asked = append(r.asked, u)
		r.mu.Unlock()
		if r.picky && u < source.Due {
			return Stream{}, source.ErrBotCheck
		}
	}
	st, err := r.pathResolver.Stream(ctx, ref)
	if r.copies {
		st.Copy = &source.Track{Library: "other", ID: ref.ID + "-copy", Duration: 70}
	}
	return st, err
}

func TestTheNextTrackIsLookedUpWhenDue(t *testing.T) {
	for name, tt := range map[string]struct {
		seconds float64
		picky   bool
		copies  bool
		due     [][]string
		asked   []source.Urgency
	}{
		"a long track names only itself":    {seconds: 70, due: [][]string{{"a"}}},
		"the last minute names the next":    {seconds: 30, due: [][]string{{"a"}, {"a", "b"}}},
		"a song from a copy names the copy": {seconds: 70, copies: true, due: [][]string{{"a"}, {"a-copy"}}},
		"and so does the next one":          {seconds: 30, copies: true, due: [][]string{{"a"}, {"a-copy"}, {"a-copy", "b-copy"}}},
		"a refused next one is asked again": {seconds: 5, picky: true, asked: []source.Urgency{source.Queued, source.Due}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				files := wavs(t, tt.seconds, "a")
				files["b"] = wavs(t, 5, "b")["b"]
				res := &lookupResolver{pathResolver: files, picky: tt.picky, copies: tt.copies}
				p, ctx := startBuiltinPlayer(t, res)
				list := tracks("a", "b")
				list[0].Duration = tt.seconds
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				require.Eventually(t, func() bool {
					var lined bool
					_ = p.do(ctx, func(context.Context) error { lined = p.nextEntry != 0; return nil })
					st, _ := p.Status(ctx)
					res.mu.Lock()
					defer res.mu.Unlock()
					named := len(tt.due) == 0 || len(res.due) > 0 && slices.Equal(res.due[len(res.due)-1], tt.due[len(tt.due)-1])
					return st.Position > 0.3 && named && (lined || !tt.picky)
				}, testenv.Wait, 10*time.Millisecond, "b must line up while a plays")
				res.mu.Lock()
				defer res.mu.Unlock()
				if tt.due != nil {
					// The next song may be named once by itself before its copy is known.
					due := slices.DeleteFunc(res.due, func(ids []string) bool { return tt.copies && slices.Contains(ids, "b") })
					assert.Equal(t, tt.due, due)
				}
				if tt.asked != nil {
					assert.Equal(t, tt.asked, res.asked)
				}
			})
		})
	}
}

// events records what a player publishes, in order.
type events struct {
	mu   sync.Mutex
	list []any
}

func (e *events) publish(topic string, data any) {
	if topic != TopicQueue && topic != TopicStatus {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, data)
}

func (e *events) last() (q QueueSnapshot, s Status) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range e.list {
		switch v := d.(type) {
		case QueueSnapshot:
			q = v
		case Status:
			s = v
		}
	}
	return q, s
}
