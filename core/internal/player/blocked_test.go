package player

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// blockList is what the player asks before it lets a track come up by itself.
type blockList struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (b *blockList) blocked(it Item) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ids[it.Track.ID]
}

func (b *blockList) set(t *testing.T, ctx context.Context, p *Player, id string, on bool) {
	t.Helper()
	b.mu.Lock()
	b.ids[id] = on
	b.mu.Unlock()
	var added source.Ref
	if on {
		added = source.Ref{Library: "l", ID: id}
	}
	require.NoError(t, p.BlocksChanged(ctx, added))
}

func startBlocking(t *testing.T, seconds float64, blocked ...string) (*Player, *blockList, context.Context) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, file, seconds)
	res := pathResolver{}
	for _, id := range []string{"a", "b", "c", "d"} {
		res[id] = file
	}
	list := &blockList{ids: map[string]bool{}}
	for _, id := range blocked {
		list.ids[id] = true
	}
	p, ctx := startBuiltinPlayer(t, res, func(p *Player) { p.queue.blocked = list.blocked })
	return p, list, ctx
}

// plays waits until the queue's current track is id and playing.
func plays(t *testing.T, ctx context.Context, p *Player, id string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		st, err := p.Status(ctx)
		require.NoError(c, err)
		require.NotNil(c, st.Track)
		assert.Equal(c, id, st.Track.ID)
		assert.Equal(c, StatePlaying, st.State)
		assert.False(c, st.Loading)
	}, testenv.Wait, 5*time.Millisecond, "playing %s", id)
}

func TestAQueuePassesOverABlockedSongUntilItIsClicked(t *testing.T) {
	s := testenv.NewSteps(t)
	p, list, ctx := startBlocking(t, 60, "b")
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c", "d"), 0, Origin{}))

	s.Step("next passes it, and so does previous")
	require.NoError(s, p.Next(ctx))
	plays(t, ctx, p, "c")
	require.NoError(s, p.Previous(ctx))
	plays(t, ctx, p, "a")

	s.Step("a click on it plays it, also after stop")
	require.NoError(s, p.Jump(ctx, 1))
	plays(t, ctx, p, "b")
	require.NoError(s, p.Stop(ctx))
	require.NoError(s, p.Resume(ctx))
	plays(t, ctx, p, "b")

	s.Step("a click on its row in a list plays it too")
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
	plays(t, ctx, p, "b")

	s.Step("playing the list from the top passes it when it comes first")
	require.NoError(s, p.Play(ctx, tracks("b", "c"), FromTop, Origin{}))
	plays(t, ctx, p, "c")

	s.Step("blocking the playing song moves on")
	require.NoError(s, p.Play(ctx, tracks("a", "c", "d"), 0, Origin{}))
	plays(t, ctx, p, "a")
	list.set(t, ctx, p, "a", true)
	plays(t, ctx, p, "c")

	s.Step("unblocked, it comes up again")
	list.set(t, ctx, p, "a", false)
	require.NoError(s, p.Previous(ctx))
	plays(t, ctx, p, "a")

	s.Step("blocking a paused song moves on and stays paused")
	require.NoError(s, p.Pause(ctx))
	list.set(t, ctx, p, "a", true)
	st, err := p.Status(ctx)
	require.NoError(s, err)
	assert.Equal(s, "c", st.Track.ID)
	assert.Equal(s, StatePaused, st.State)
}

func TestWithOnlyBlockedSongsLeftPlaybackEnds(t *testing.T) {
	for name, repeat := range map[string]string{"once through": RepeatOff, "repeating": RepeatAll} {
		t.Run(name, func(t *testing.T) {
			p, list, ctx := startBlocking(t, 60, "b", "c")
			require.NoError(t, p.SetRepeat(ctx, repeat))
			assert.ErrorIs(t, p.Play(ctx, tracks("b", "c"), FromTop, Origin{}), errNoneCanPlay)

			require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
			plays(t, ctx, p, "a")
			list.set(t, ctx, p, "a", true)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, StateStopped, st.State)
		})
	}
}

func TestRepeatOneKeepsAClickedBlockedSong(t *testing.T) {
	p, _, ctx := startBlocking(t, 0.2, "b")
	require.NoError(t, p.SetRepeat(ctx, RepeatOne))
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{}))
	plays(t, ctx, p, "b")
	time.Sleep(500 * time.Millisecond) // past its end more than once
	plays(t, ctx, p, "b")
}

func TestAStopRuleOnABlockedEntryStopsBeforeIt(t *testing.T) {
	p, list, ctx := startBlocking(t, 0.3)
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	require.NoError(t, p.SetSleepAfter(ctx, 1))
	list.set(t, ctx, p, "b", true)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		st, err := p.Status(ctx)
		require.NoError(c, err)
		assert.Equal(c, StateStopped, st.State)
		assert.Equal(c, "c", st.Track.ID, "lined up after the stop")
	}, testenv.Wait, 5*time.Millisecond)
}

func TestPlayingAListFromTheTopFindsTheFirstSongThatMayPlay(t *testing.T) {
	// More blocked ones than resolve before a start.
	var ids []string
	for i := range 3 * refsHead {
		ids = append(ids, fmt.Sprintf("x%d", i))
	}
	p, _, ctx := startBlocking(t, 60, ids...)
	var refs []source.Ref
	for _, id := range append(ids, "a", "b") {
		refs = append(refs, source.Ref{Library: "l", ID: id})
	}
	resolve := func(_ context.Context, refs []source.Ref) ([]source.Track, int) {
		var names []string
		for _, r := range refs {
			names = append(names, r.ID)
		}
		return tracks(names...), 0
	}
	require.NoError(t, p.PlayRefs(ctx, refs, FromTop, Origin{}, false, resolve))
	plays(t, ctx, p, "a")
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		q, err := p.Queue(ctx)
		require.NoError(c, err)
		assert.Len(c, q.Items, len(refs))
	}, testenv.Wait, 5*time.Millisecond, "the whole list is queued")
}

// A block while the next song is being faded in, and one while it already is.
func TestABlockDuringACrossfade(t *testing.T) {
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range []string{"a", "b", "c"} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], 6)
	}
	for name, fadingOut := range map[string]bool{"before it is heard": false, "once it is heard": true} {
		t.Run(name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.Crossfade = 2
			list := &blockList{ids: map[string]bool{}}
			p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: opts, Blocked: list.blocked})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run(t, ctx, p)
			var q []source.Track
			for _, id := range []string{"a", "b", "c"} {
				q = append(q, source.Track{Library: "l", ID: id, Title: id, Album: id, Duration: 6})
			}
			require.NoError(t, p.Play(ctx, q, 0, Origin{}))
			fade := func() (in, out bool) {
				_ = p.do(ctx, func(context.Context) error {
					in, out = p.xf != nil && p.xf.in != nil, p.xf != nil && p.xf.out != nil
					return nil
				})
				return in, out
			}
			require.Eventually(t, func() bool {
				in, out := fade()
				return out || !fadingOut && in
			}, testenv.Wait, 5*time.Millisecond, "no fade started")

			list.set(t, ctx, p, "b", true)
			// The queue goes on to the last song, never back to the blocked one.
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				st, err := p.Status(ctx)
				require.NoError(c, err)
				require.NotNil(c, st.Track)
				if !fadingOut {
					assert.NotEqual(t, "b", st.Track.ID, "the blocked song played")
				}
				assert.Equal(c, "c", st.Track.ID)
				assert.Equal(c, StatePlaying, st.State)
			}, testenv.Wait, 10*time.Millisecond)
			require.Eventually(t, func() bool {
				in, out := fade()
				return !in && !out
			}, testenv.Wait, 10*time.Millisecond, "a second mpv is left over")
		})
	}
}

// A receiver plays on through what it was handed, so blocked entries aren't.
func TestAReceiverIsNotHandedBlockedEntries(t *testing.T) {
	p, list, ctx := startBlocking(t, 60, "c")
	r := &fakeRemote{}
	require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "d"), 0, Origin{}))
	handed := func() []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.loaded
	}
	require.NoError(t, p.SetRemote(ctx, r, false))
	assert.Equal(t, []string{"a", "b", "d"}, handed())
	list.set(t, ctx, p, "b", true)
	assert.Equal(t, []string{"a", "d"}, handed())

	// The clicked one is handed over although it is blocked.
	require.NoError(t, p.Jump(ctx, 2))
	assert.Equal(t, []string{"a", "c", "d"}, handed())
}
