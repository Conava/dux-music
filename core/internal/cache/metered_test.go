package cache

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// metered runs the downloads on a metered connection; the returned func
// reports a change of it.
func metered(t *testing.T) (*env, func(bool)) {
	t.Helper()
	e := setup(t, "", nil, nil)
	var change atomic.Value
	e.c.cfg.WatchMetered = func(_ context.Context, f func(bool)) bool {
		change.Store(f)
		return true
	}
	e.c.Spawn(func() { e.c.run(e.c.ctx) })
	return e, func(m bool) { change.Load().(func(bool))(m) }
}

func (e *env) waits(t *testing.T) string {
	t.Helper()
	st, err := e.c.Status(context.Background())
	require.NoError(t, err)
	return st.Waiting
}

func (e *env) has(t *testing.T, id string) func() bool {
	return func() bool { return assert.ObjectsAreEqual([]string{id}, cached(t, e.c)) }
}

// What a rule wants waits for a connection that isn't metered, or for the
// setting that allows it.
func TestRuleDownloadsWaitOnMetered(t *testing.T) {
	for _, tt := range []struct {
		name string
		rule Rule
		on   func(e *env, change func(bool))
	}{
		{"played, connection changes", played(Limit{Songs: 5}), func(_ *env, change func(bool)) { change(false) }},
		{"played, setting turned on", played(Limit{Songs: 5}), func(e *env, _ func(bool)) { e.c.SetPrefetch(context.Background(), true) }},
		{"album, connection changes", album("al"), func(_ *env, change func(bool)) { change(false) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e, change := metered(t)
			e.cat.albums = map[string][]string{"al": {"a"}}
			e.setRules(t, tt.rule)
			if tt.rule.dynamic() {
				e.c.Played(ctx, source.Track{Library: e.lib, ID: "a"})
			} else {
				e.c.Sync(ctx, e.lib, all)
			}
			require.Eventually(t, func() bool { return e.waits(t) == "metered" }, testenv.Wait, 5*time.Millisecond)
			time.Sleep(100 * time.Millisecond)
			assert.Zero(t, e.hits("a"))
			if !tt.rule.dynamic() {
				st, err := e.c.State(ctx, nil, []source.Ref{e.ref("a")})
				require.NoError(t, err)
				assert.Equal(t, transfer.Track{Ref: e.ref("a"), State: transfer.Pending, Code: "metered", By: []string{KindAlbum}}, st.Tracks[0])
			}
			tt.on(e, change)
			assert.Eventually(t, e.has(t, "a"), testenv.Wait, 5*time.Millisecond)
			assert.Empty(t, e.waits(t))
		})
	}
}

// A rule's download under way stops when the connection turns metered, and
// starts over once it may. A track kept by hand downloads anyway, also one a
// rule had queued.
func TestRuleDownloadStopsWhenTheConnectionTurnsMetered(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e, change := metered(t)
	release := make(chan struct{})
	e.cat.hold = map[string]chan struct{}{"a": release}
	e.cat.albums = map[string][]string{"al": {"b"}}
	e.setRules(t, played(Limit{Songs: 5}))
	e.c.Played(ctx, source.Track{Library: e.lib, ID: "a"})
	require.Eventually(s, func() bool { return e.waits(s.T) == "metered" }, testenv.Wait, 5*time.Millisecond)

	s.Step("turning metered stops the download under way")
	change(false)
	require.Eventually(s, func() bool { return e.hits("a") == 1 }, testenv.Wait, 5*time.Millisecond)
	change(true)
	require.Eventually(s, func() bool { return e.waits(s.T) == "metered" }, testenv.Wait, 5*time.Millisecond)
	close(release)
	time.Sleep(100 * time.Millisecond)
	assert.Empty(s, cached(s.T, e.c))

	s.Step("it starts over once it may")
	change(false)
	assert.Eventually(s, e.has(s.T, "a"), testenv.Wait, 5*time.Millisecond)

	s.Step("a queued track kept by hand downloads on a metered connection")
	change(true)
	e.setRules(s.T, played(Limit{Songs: 5}), album("al"))
	e.c.Sync(ctx, e.lib, all)
	require.Eventually(s, func() bool { return e.waits(s.T) == "metered" }, testenv.Wait, 5*time.Millisecond)
	assert.Zero(s, e.hits("b"))
	require.NoError(s, keep(e, true, "b"))
	assert.Eventually(s, func() bool { return len(cached(s.T, e.c)) == 2 }, testenv.Wait, 5*time.Millisecond)

	s.Step("clearing stops the download under way and empties the queue")
	change(false)
	e.cat.set(func(c *catalog) { c.hold["x"] = make(chan struct{}) })
	e.c.Played(ctx, source.Track{Library: e.lib, ID: "x"})
	e.c.Played(ctx, source.Track{Library: e.lib, ID: "y"})
	require.Eventually(s, func() bool { return e.hits("x") == 1 }, testenv.Wait, 5*time.Millisecond)
	require.NoError(s, e.c.Clear(ctx, e.lib))
	require.Eventually(s, func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		return e.c.current == nil && len(e.c.queue) == 0
	}, testenv.Wait, 5*time.Millisecond)
	assert.Empty(s, cached(s.T, e.c))
	assert.Zero(s, e.hits("y"))
}
