package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// backend stands in for the player: it copies what it plays, unless err is
// set; copies counts the attempts and gate, when set, holds one up.
type backend struct {
	mu     sync.Mutex
	err    error
	copies int
	gate   chan struct{}
	seen   []string
}

func (b *backend) copyLoaded(_ context.Context, ref source.Ref, base string) (string, error) {
	b.mu.Lock()
	b.copies++
	err, gate := b.err, b.gate
	b.mu.Unlock()
	if gate != nil {
		<-gate
	}
	path := base + ".mp3"
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte("copy of "+ref.ID), 0o600)
}

func (b *backend) publish(topic string, data any) {
	if topic == TopicBuffered {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.seen = append(b.seen, data.(source.Track).ID)
	}
}

func (b *backend) events() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string{}, b.seen...)
}

// playing runs all downloads next to a player that streams.
func playing(t *testing.T, rules ...Rule) (*env, context.Context, *backend) {
	t.Helper()
	e, ctx := pf(t)
	b := &backend{}
	e.c.cfg.CopyLoaded, e.c.cfg.Publish = b.copyLoaded, b.publish
	e.c.poll = 10 * time.Millisecond
	e.setRules(t, rules...)
	e.c.SetPrefetch(ctx, false)
	e.c.Spawn(func() { e.c.run(e.c.ctx) })
	return e, ctx, b
}

// timed is queueOf with tracks of a known length.
func timed(lib string, ids ...string) player.QueueSnapshot {
	q := queueOf(lib, player.RepeatOff, ids...)
	for i := range q.Items {
		q.Items[i].Track.Duration = 100
	}
	return q
}

// start plays the queue's track at index, as the daemon reports it.
func (e *env) start(ctx context.Context, index int, q player.QueueSnapshot) {
	e.at(ctx, player.StatePlaying, index, q)
	e.c.Played(ctx, q.Items[index].Track)
}

// The playing track's copy comes from the player, tells the same as a
// prefetched one and stays or goes by the same rules, with no download.
func TestThePlayingTrackIsCopiedFromThePlayer(t *testing.T) {
	for _, tt := range []struct {
		name    string
		rules   []Rule
		metered bool
		want    []string
	}{
		{name: "played rule", rules: []Rule{played(Limit{Songs: 10})}, want: []string{"a"}},
		{name: "another rule", rules: []Rule{album("A9")}, want: []string{"a"}},
		{name: "no rule", want: []string{}},
		{name: "metered", rules: []Rule{played(Limit{Songs: 10})}, metered: true, want: []string{"a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx, b := playing(t, tt.rules...)
			e.cat.set(func(c *catalog) { c.albums["A9"] = []string{"a"} })
			if tt.metered {
				e.c.setMetered(true)
			}
			q := timed(e.lib, "a")
			e.start(ctx, 0, q)
			if len(tt.rules) > 0 && !tt.rules[0].dynamic() {
				e.c.Sync(ctx, e.lib, all)
			}
			time.Sleep(50 * time.Millisecond)
			assert.Zero(t, e.hits("a"), "the rule waits for the player's copy")

			e.c.Loaded(ctx, player.Loaded{Track: q.Items[0].Track, Whole: true})
			e.buffer(t, "a")
			assert.Equal(t, []string{"a"}, b.events())
			file, ok := e.m.AudioFile(ctx, e.ref("a"))
			require.True(t, ok)
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Equal(t, "copy of a", string(data))

			e.at(ctx, player.StateStopped, 0, q)
			e.buffer(t)
			e.entries(t, tt.want...)
			assert.Zero(t, e.hits("a"))
			assert.Equal(t, 1, b.copies)
		})
	}
}

// A rule's download that comes up while the copy leaves the buffer waits for the
// cache to take that copy.
func TestARuleTakesTheCopyThatLeavesTheBuffer(t *testing.T) {
	e, ctx := pf(t)
	e.cat.set(func(c *catalog) { c.albums["A9"] = []string{"b"} })
	e.setRules(t, album("A9"))
	e.c.SetPrefetch(ctx, false)
	q := queueOf(e.lib, player.RepeatOff, "a", "b")
	e.at(ctx, player.StatePlaying, 0, q)
	e.buffer(t, "b")
	e.c.Sync(ctx, e.lib, all)

	// Keeps the cache from storing the copy.
	e.c.exMu.Lock()
	e.at(ctx, player.StateStopped, 0, q)
	e.c.Spawn(func() { e.c.run(e.c.ctx) })
	time.Sleep(100 * time.Millisecond)
	e.c.exMu.Unlock()
	e.entries(t, "b")
	e.buffer(t)
	require.Eventually(t, func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		return len(e.c.queue) == 0 && e.c.current == nil && len(e.c.pre.leaving) == 0
	}, testenv.Wait, 5*time.Millisecond)
	assert.Equal(t, 1, e.hits("b"), "only the prefetch downloads it")
}

// Without a copy from the player the track is downloaded once, after the next
// one, and never on a metered connection or without a known length. A download
// already made ends once the player has the track.
func TestThePlayingTrackIsDownloadedOnceInstead(t *testing.T) {
	partly := func(tr source.Track) player.Loaded { return player.Loaded{Track: tr} }
	whole := func(tr source.Track) player.Loaded { return player.Loaded{Track: tr, Whole: true} }
	for _, tt := range []struct {
		name    string
		rules   []Rule
		loaded  func(source.Track) player.Loaded
		err     error
		metered bool
		endless bool
		want    int
	}{
		{name: "partly loaded, no rule", loaded: partly, want: 1},
		{name: "partly loaded, played rule", rules: []Rule{played(Limit{Songs: 10})}, loaded: partly, want: 1},
		{name: "the copy fails", rules: []Rule{played(Limit{Songs: 10})}, loaded: whole, err: errors.New("disk full"), want: 1},
		{name: "metered", rules: []Rule{played(Limit{Songs: 10})}, loaded: partly, metered: true},
		{name: "unknown length", loaded: partly, endless: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx, b := playing(t, tt.rules...)
			b.err = tt.err
			if tt.metered {
				e.c.setMetered(true)
			}
			q := timed(e.lib, "a", "b")
			if tt.endless {
				q.Items[0].Track.Duration = 0
			}
			e.start(ctx, 0, q)
			for range 3 {
				e.c.Loaded(ctx, tt.loaded(q.Items[0].Track))
				e.at(ctx, player.StatePlaying, 0, q)
			}
			if tt.want > 0 {
				e.buffer(t, "a", "b")
				assert.ElementsMatch(t, []string{"b", "a"}, b.events())
			}
			time.Sleep(100 * time.Millisecond)
			assert.Equal(t, tt.want, e.hits("a"))
		})
	}
	t.Run("the player's copy replaces the download", func(t *testing.T) {
		e, ctx, _ := playing(t)
		hold := make(chan struct{})
		t.Cleanup(func() { close(hold) })
		e.cat.set(func(c *catalog) { c.hold["a"] = hold })
		q := timed(e.lib, "a")
		e.start(ctx, 0, q)
		e.c.Loaded(ctx, player.Loaded{Track: q.Items[0].Track})
		require.Eventually(t, func() bool { return e.hits("a") == 1 }, testenv.Wait, 5*time.Millisecond)
		e.c.Loaded(ctx, player.Loaded{Track: q.Items[0].Track, Whole: true})
		e.buffer(t, "a")
		// One download runs at a time, so the next track's needs that one to end.
		e.at(ctx, player.StatePlaying, 0, timed(e.lib, "a", "b"))
		e.buffer(t, "a", "b")
	})
}

// Tracks skipped before they loaded leave nothing behind, and what the rule
// wants of them is fetched as it was before.
func TestSkippingWhileTheCopyIsMade(t *testing.T) {
	for _, tt := range []struct {
		name  string
		rules []Rule
		want  []string
	}{
		{"no rule", nil, []string{}},
		{"played rule", []Rule{played(Limit{Songs: 10})}, []string{"a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, ctx, b := playing(t, tt.rules...)
			b.gate = make(chan struct{})
			q := timed(e.lib, "a", "b")
			e.start(ctx, 0, q)
			e.c.Loaded(ctx, player.Loaded{Track: q.Items[0].Track, Whole: true})
			require.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.copies == 1 }, testenv.Wait, 5*time.Millisecond)
			e.at(ctx, player.StatePlaying, 1, q)
			e.c.Loaded(ctx, player.Loaded{Track: q.Items[0].Track, Whole: true})
			time.Sleep(50 * time.Millisecond)
			assert.Zero(t, e.hits("a"), "the copy under way is waited for")
			close(b.gate)
			require.Eventually(t, func() bool {
				files, _ := filepath.Glob(filepath.Join(e.c.cfg.Dir, prefetchDir, fileName(e.ref("a"))+"*"))
				return len(files) == 0
			}, testenv.Wait, 5*time.Millisecond)
			has := func() bool { ok, _ := e.c.Has(ctx, e.ref("a")); return ok }
			if len(tt.want) > 0 {
				assert.Eventually(t, has, testenv.Wait, 5*time.Millisecond)
			}
			assert.Equal(t, len(tt.want) > 0, has())
			assert.Zero(t, e.hits("a"))
		})
	}
	t.Run("before it loaded", func(t *testing.T) {
		e, ctx, _ := playing(t, played(Limit{Songs: 10}))
		q := timed(e.lib, "a", "b")
		e.start(ctx, 0, q)
		e.at(ctx, player.StatePlaying, 1, q)
		require.Eventually(t, func() bool { ok, _ := e.c.Has(ctx, e.ref("a")); return ok }, testenv.Wait, 5*time.Millisecond)
		assert.Equal(t, 1, e.hits("a"))
	})
}

// A copy cut off by a crash is removed at the next start.
func TestACrashedCopyIsSweptUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tracks")
	left := filepath.Join(dir, prefetchDir, "abc-1.part.mp3")
	setup(t, dir, nil, func(*env) {
		require.NoError(t, os.MkdirAll(filepath.Dir(left), 0o700))
		require.NoError(t, os.WriteFile(left, []byte("half"), 0o600))
	})
	assert.NoFileExists(t, left)
}
