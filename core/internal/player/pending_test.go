package player

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// waitingResolver answers once its track is released or its caller has left.
type waitingResolver struct {
	pathResolver
	release chan struct{}
	left    chan string
}

func (r waitingResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	select {
	case <-r.release:
		return r.pathResolver.Stream(ctx, ref)
	case <-ctx.Done():
		r.left <- ref.ID
		return Stream{}, ctx.Err()
	}
}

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

func TestPauseAndToggleWorkWhileATrackResolves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "a.wav")
		writeWAV(t, file, 5)
		res := waitingResolver{pathResolver{"a": file}, make(chan struct{}), make(chan string, 4)}
		p, ctx := startBuiltinPlayer(t, res)
		taken, played := make(chan struct{}), make(chan error, 1)
		go func() {
			played <- p.Play(WithApplied(ctx, func() { close(taken) }), tracks("a"), 0, Origin{})
		}()
		select {
		case <-taken:
		case <-time.After(5 * time.Second):
			t.Fatal("the play never took effect")
		}
		state := func() State {
			st, err := p.Status(ctx)
			require.NoError(t, err)
			return st.State
		}
		assert.Equal(t, StatePlaying, state())
		require.NoError(t, p.Pause(ctx))
		assert.Equal(t, StatePaused, state())
		require.NoError(t, p.Toggle(ctx))
		assert.Equal(t, StatePlaying, state())
		require.NoError(t, p.Toggle(ctx))
		assert.Equal(t, StatePaused, state())
		close(res.release)
		require.NoError(t, <-played)
		assert.Equal(t, StatePaused, state())
	})
}

func TestSkippingOnEndsTheLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := waitingResolver{pathResolver{}, make(chan struct{}), make(chan string, 4)}
		p, ctx := startBuiltinPlayer(t, res)
		go func() { _ = p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}) }()
		require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Loading }, testenv.Wait, time.Millisecond)
		go func() { _ = p.Next(ctx) }()
		select {
		case id := <-res.left:
			assert.Equal(t, "a", id)
		case <-time.After(5 * time.Second):
			t.Fatal("the lookup of a track nobody waits for went on")
		}
	})
}

// A play whose stream takes long is answered before its client gives up, and
// the failure that follows still reaches the user.
func TestASlowPlayIsAnsweredAndItsFailurePublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := failingResolver{release: make(chan struct{})}
		codes := make(chan string, 4)
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) {
			p.replyAfter = 50 * time.Millisecond
			p.cfg.Publish = func(topic string, data any) {
				if m, ok := data.(map[string]string); ok && topic == TopicError {
					codes <- m["code"]
				}
			}
		})
		require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.True(t, st.Loading)
		close(res.release)
		select {
		case code := <-codes:
			assert.Equal(t, source.ErrBotCheck.Code, code)
		case <-time.After(5 * time.Second):
			t.Fatal("the failure was never published")
		}
	})
}

type failingResolver struct{ release chan struct{} }

func (r failingResolver) Stream(context.Context, source.Ref) (Stream, error) {
	<-r.release
	return Stream{}, source.ErrBotCheck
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

func TestTheNextTrackIsDueInTheLastMinuteOnly(t *testing.T) {
	for name, tt := range map[string]struct {
		seconds float64
		want    [][]string
	}{"long track": {70, [][]string{{"a"}}}, "last minute": {30, [][]string{{"a"}, {"a", "b"}}}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
				writeWAV(t, files["a"], tt.seconds)
				writeWAV(t, files["b"], 5)
				var mu sync.Mutex
				var due [][]string
				p, ctx := startBuiltinPlayer(t, dueResolver{files, &mu, &due})
				list := tracks("a", "b")
				list[0].Duration = tt.seconds
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Position > 0.3 }, testenv.Wait, 10*time.Millisecond)
				mu.Lock()
				defer mu.Unlock()
				assert.Equal(t, tt.want, due)
			})
		})
	}
}

// pickyResolver has b only for a caller that needs it soon.
type pickyResolver struct {
	pathResolver
	mu    *sync.Mutex
	asked *[]source.Urgency
}

func (r pickyResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	u := source.UrgencyOf(ctx)
	if ref.ID == "b" {
		r.mu.Lock()
		*r.asked = append(*r.asked, u)
		r.mu.Unlock()
		if u < source.Due {
			return Stream{}, source.ErrBotCheck
		}
	}
	return r.pathResolver.Stream(ctx, ref)
}

func TestTheNextTrackIsAskedForAgainBeforeItIsDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
		writeWAV(t, files["a"], 5)
		writeWAV(t, files["b"], 5)
		var mu sync.Mutex
		var asked []source.Urgency
		p, ctx := startBuiltinPlayer(t, pickyResolver{files, &mu, &asked})
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
		var lined bool
		require.Eventually(t, func() bool {
			_ = p.do(ctx, func(context.Context) error { lined = p.nextEntry != 0; return nil })
			return lined
		}, testenv.Wait, 10*time.Millisecond, "b must line up while a plays")
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []source.Urgency{source.Queued, source.Due}, asked)
	})
}

type refusingResolver struct {
	mu    sync.Mutex
	asked []string
}

func (r *refusingResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, ref.ID)
	return Stream{}, source.ErrBotCheck
}

func TestARefusedTrackStopsInsteadOfSkippingOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &refusingResolver{}
		p, ctx := startBuiltinPlayer(t, r)
		require.ErrorIs(t, p.Play(ctx, tracks("a", "b", "c", "d"), 0, Origin{}), source.ErrBotCheck)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StateStopped, st.State)
		assert.Equal(t, 0, st.Index)
		r.mu.Lock()
		defer r.mu.Unlock()
		assert.Equal(t, []string{"a"}, r.asked)
	})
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

func TestACastNamesItsDueTracksLikeLocalPlayback(t *testing.T) {
	var mu sync.Mutex
	var due [][]string
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Resolver: dueResolver{pathResolver{}, &mu, &due}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	list := tracks("a", "b", "c")
	for i := range list {
		list[i].Duration = 200
	}
	r := &fakeRemote{}
	require.NoError(t, p.SetRemote(ctx, r, false))
	require.NoError(t, p.Play(ctx, list, 0, Origin{}))
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	uid := func(i int) uint64 { return q.Items[i].UID }
	r.take()
	require.NoError(t, p.RemoteUpdate(ctx, uid(0), 100, false, -1))
	assert.Empty(t, r.take(), "not yet")
	require.NoError(t, p.RemoteUpdate(ctx, uid(0), 145, false, -1))
	require.NoError(t, p.RemoteUpdate(ctx, uid(0), 146, false, -1))
	assert.Equal(t, []string{fmt.Sprintf("due %d", uid(1))}, r.take(), "once")
	require.NoError(t, p.RemoteUpdate(ctx, uid(1), 0, false, -1))
	require.NoError(t, p.SetRemote(ctx, nil, false))
	mu.Lock()
	defer mu.Unlock()
	for len(due) > 0 && len(due[0]) == 0 {
		due = due[1:] // nothing plays yet
	}
	assert.Equal(t, [][]string{{"a"}, {"a", "b"}, {"b"}, {}}, due)
}
