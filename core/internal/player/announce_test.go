package player

import (
	"context"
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

// gateResolver holds back the streams of the ids in held until it is released.
type gateResolver struct {
	pathResolver
	held    map[string]bool
	release chan struct{}
}

func (r gateResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if r.held[ref.ID] {
		select {
		case <-r.release:
		case <-ctx.Done():
			return Stream{}, ctx.Err()
		}
	}
	return r.pathResolver.Stream(ctx, ref)
}

// A play whose stream is still being looked up announces the new queue, its
// origin and the loading track at once, and the old sound has stopped.
func TestAPlayAnnouncesItsQueueBeforeTheStreamResolves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		old, next := filepath.Join(dir, "old.wav"), filepath.Join(dir, "new.wav")
		writeWAV(t, old, 30)
		writeWAV(t, next, 5)
		res := gateResolver{pathResolver{"old": old, "new": next}, map[string]bool{"new": true}, make(chan struct{})}
		ev := &events{}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Publish = ev.publish })
		require.NoError(t, p.Play(ctx, tracks("old"), 0, Origin{Kind: "album", ID: "old"}))
		require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Position > 0.2 }, testenv.Wait, 10*time.Millisecond)

		taken, played := make(chan struct{}), make(chan error, 1)
		go func() {
			played <- p.Play(WithApplied(ctx, func() { close(taken) }), tracks("new"), 0, Origin{Kind: "album", ID: "new"})
		}()
		select {
		case <-taken:
		case <-time.After(5 * time.Second):
			t.Fatal("the play never took effect")
		}
		q, s := ev.last()
		assert.Equal(t, "new", q.Origin.ID, "the queue event names the new origin while it loads")
		require.Len(t, q.Items, 1)
		assert.Equal(t, "new", q.Items[0].Track.ID)
		require.NotNil(t, s.Track)
		assert.Equal(t, "new", s.Track.ID)
		assert.True(t, s.Loading)
		assert.Equal(t, 0.0, s.Position)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, 0.0, st.Position, "the old track no longer plays")

		close(res.release)
		require.NoError(t, <-played)
	})
}

// The first of two quick starts is dropped and its late stream changes nothing.
func TestASecondStartWinsOverALoadingFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a.wav"), filepath.Join(dir, "b.wav")
		writeWAV(t, a, 5)
		writeWAV(t, b, 5)
		res := waitingResolver{pathResolver{"a": a, "b": b}, make(chan struct{}), make(chan string, 4)}
		ev := &events{}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Publish = ev.publish })
		first := make(chan error, 1)
		taken := make(chan struct{})
		go func() {
			first <- p.Play(WithApplied(ctx, func() { close(taken) }), tracks("a"), 0, Origin{Kind: "album", ID: "a"})
		}()
		<-taken
		go func() { _ = p.Play(ctx, tracks("b"), 0, Origin{Kind: "album", ID: "b"}) }()
		require.Eventually(t, func() bool { q, _ := ev.last(); return q.Origin.ID == "b" }, testenv.Wait, 5*time.Millisecond)
		select {
		case id := <-res.left:
			assert.Equal(t, "a", id, "the first lookup is dropped")
		case <-time.After(5 * time.Second):
			t.Fatal("the first lookup went on")
		}
		assert.NoError(t, <-first)
		close(res.release)
		require.Eventually(t, func() bool { _, s := ev.last(); return s.Track != nil && s.Track.ID == "b" && !s.Loading }, testenv.Wait, 10*time.Millisecond)
		q, _ := ev.last()
		assert.Equal(t, "b", q.Origin.ID)
	})
}

// A refused start leaves the failed track shown as stopped, and the play
// command answers with the error, rather than the track that played before.
func TestAFailedStartShowsTheFailedTrackStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := failingResolver{release: make(chan struct{})}
		ev := &events{}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Publish = ev.publish })
		played := make(chan error, 1)
		go func() { played <- p.Play(ctx, tracks("x"), 0, Origin{Kind: "album", ID: "x"}) }()
		require.Eventually(t, func() bool { q, s := ev.last(); return q.Origin.ID == "x" && s.Loading }, testenv.Wait, 5*time.Millisecond)
		close(res.release)
		select {
		case err := <-played:
			require.ErrorIs(t, err, source.ErrBotCheck)
		case <-time.After(5 * time.Second):
			t.Fatal("the play never answered")
		}
		_, s := ev.last()
		assert.False(t, s.Loading)
		assert.Equal(t, StateStopped, s.State)
		require.NotNil(t, s.Track)
		assert.Equal(t, "x", s.Track.ID)
	})
}

// Next and Previous while a track is still being looked up keep the start going: the track they land on is
// loaded to play, not left paused as a plain skip leaves it.
func TestSkippingWhileATrackLoadsKeepsThePendingPlay(t *testing.T) {
	for name, skip := range map[string]func(*Player, context.Context) error{
		"next":     (*Player).Next,
		"previous": (*Player).Previous,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav"), "c": filepath.Join(dir, "c.wav")}
				for _, f := range files {
					writeWAV(t, f, 20)
				}
				res := gateResolver{files, map[string]bool{"b": true, "a": true, "c": true}, make(chan struct{})}
				p, ctx := startBuiltinPlayer(t, res)
				go func() { _ = p.Play(ctx, tracks("a", "b", "c"), 1, Origin{Kind: "album", ID: "x"}) }()
				require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Loading }, testenv.Wait, time.Millisecond)
				go func() { _ = skip(p, ctx) }()
				var play bool
				require.Eventually(t, func() bool {
					var landed string
					_ = p.do(ctx, func(context.Context) error {
						if p.loading != nil {
							landed, play = p.queue.Items()[p.queue.Index()].Track.ID, p.loading.play
						}
						return nil
					})
					return landed != "" && landed != "b"
				}, testenv.Wait, time.Millisecond)
				assert.True(t, play, "the track skipped to is loaded to play")
			})
		})
	}
}

// The queue event of a track change goes out once, also when the next track
// never lined up and loads at the end of the one before.
func TestAnAutomaticNextTrackAnnouncesTheQueueOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
		writeWAV(t, files["a"], 0.6)
		writeWAV(t, files["b"], 5)
		res := gateResolver{files, map[string]bool{"b": true}, make(chan struct{})}
		ev := &events{}
		p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.cfg.Publish = ev.publish })
		require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{Kind: "album", ID: "x"}))
		require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Loading && st.Index == 1 }, testenv.Wait, 5*time.Millisecond)
		ev.mu.Lock()
		defer ev.mu.Unlock()
		atB := 0
		for _, d := range ev.list {
			if q, ok := d.(QueueSnapshot); ok && q.Index == 1 {
				atB++
			}
		}
		assert.Equal(t, 1, atB)
		close(res.release)
	})
}

// Removing the entry that is loading keeps the pending play for the one that takes its place.
func TestRemovingTheLoadingEntryKeepsThePendingPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		files := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
		for _, f := range files {
			writeWAV(t, f, 20)
		}
		res := gateResolver{files, map[string]bool{"a": true, "b": true}, make(chan struct{})}
		p, ctx := startBuiltinPlayer(t, res)
		go func() { _ = p.Play(ctx, tracks("a", "b"), 0, Origin{Kind: "album", ID: "x"}) }()
		require.Eventually(t, func() bool { st, _ := p.Status(ctx); return st.Loading }, testenv.Wait, time.Millisecond)
		go func() { _ = p.Remove(ctx, 0) }()
		var play bool
		require.Eventually(t, func() bool {
			var landed string
			_ = p.do(ctx, func(context.Context) error {
				if p.loading != nil && p.queue.Len() == 1 {
					landed, play = p.queue.Items()[0].Track.ID, p.loading.play
				}
				return nil
			})
			return landed == "b"
		}, testenv.Wait, time.Millisecond)
		assert.True(t, play)
	})
}
