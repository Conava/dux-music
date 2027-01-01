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

type fakeRemote struct {
	mu  sync.Mutex
	log []string
	// loaded is the track ids of the last Load; final its flag.
	loaded []string
	final  bool
	index  int
}

func (r *fakeRemote) add(s string) {
	r.mu.Lock()
	r.log = append(r.log, s)
	r.mu.Unlock()
}

func (r *fakeRemote) Load(items []Item, index int, start float64, final bool) {
	r.mu.Lock()
	r.loaded, r.final, r.index = nil, final, index
	for _, it := range items {
		r.loaded = append(r.loaded, it.Track.ID)
	}
	r.mu.Unlock()
	r.add(fmt.Sprintf("load %s at %.0f", items[index].Track.ID, start))
}
func (r *fakeRemote) SetPaused(p bool)    { r.add(fmt.Sprintf("paused %t", p)) }
func (r *fakeRemote) Seek(pos float64)    { r.add(fmt.Sprintf("seek %.0f", pos)) }
func (r *fakeRemote) SetVolume(v float64) { r.add(fmt.Sprintf("volume %.0f", v)) }
func (r *fakeRemote) Stop()               { r.add("stop") }

// SetLoop records only turning it on; every load sends the current value.
func (r *fakeRemote) SetLoop(on bool) {
	if on {
		r.add("loop")
	}
}

// NextDue records only naming one; every change of track takes it back.
func (r *fakeRemote) NextDue(uid uint64) {
	if uid != 0 {
		r.add(fmt.Sprintf("due %d", uid))
	}
}

func (r *fakeRemote) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.log
	r.log = nil
	return out
}

// Runs real mpv (null output). A crossfade hands the queue to a second mpv
// before the first track ends; the old one goes away after the fade, and a
// skip during the fade ends it at once. Tracks of one album stay gapless.
func TestCrossfade(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range []string{"a", "b", "c"} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], 3)
	}
	fading := func(p *Player) (in, out bool) {
		_ = p.do(context.Background(), func(context.Context) error {
			in, out = p.xf != nil && p.xf.in != nil, p.xf != nil && p.xf.out != nil
			return nil
		})
		return in, out
	}
	for _, tc := range []struct {
		name    string
		albums  [3]string
		skip    bool
		wantXF  bool
		wantEnd int
	}{
		{name: "different albums fade", albums: [3]string{"x", "y", "z"}, wantXF: true, wantEnd: 2},
		{name: "one album stays gapless", albums: [3]string{"x", "x", "x"}, wantEnd: 2},
		{name: "skip ends the fade", albums: [3]string{"x", "y", "z"}, skip: true, wantXF: true, wantEnd: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := DefaultOptions()
			opts.Crossfade = 1
			p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: opts})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run(t, ctx, p)
			var q []source.Track
			for i, id := range []string{"a", "b", "c"} {
				q = append(q, source.Track{Library: "l", ID: id, Title: id, Album: tc.albums[i], Duration: 3})
			}
			require.NoError(t, p.Play(ctx, q, 0, Origin{Kind: "adhoc"}))

			sawFade := false
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, out := fading(p); out {
					sawFade = true
					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, StatePlaying, st.State)
					assert.Equal(t, 1, st.Index, "the next track is current from the fade's start")
					break
				}
				st, _ := p.Status(ctx)
				if st.Index == 1 && st.Position > 1.5 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			assert.Equal(t, tc.wantXF, sawFade)
			if tc.skip {
				require.NoError(t, p.Next(ctx))
				in, out := fading(p)
				assert.False(t, in || out, "a skip ends the fade")
			}
			require.Eventually(t, func() bool {
				st, _ := p.Status(ctx)
				return st.State == StateStopped
			}, testenv.Wait, 20*time.Millisecond, "the queue did not play out")
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.wantEnd, st.Index)
			in, out := fading(p)
			assert.False(t, in || out, "no second mpv is left over")
		})
	}
}

func (r *fakeRemote) queue() (ids []string, final bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.loaded...), r.final
}

// The receiver ran out at the stop rule: stopped with the next track lined
// up, the rule cleared, the receiver told to stop. Anything else leaves the
// cast alone.
func TestCastRunsOutAtTheStopRule(t *testing.T) {
	for _, tt := range []struct {
		name string
		// rule: "after 1" is set; clear: it is cleared before the run-out;
		// wrongUID reports the entry before the current one.
		rule, clear, wrongUID, elsewhere bool
		wantCast                         bool
		wantIndex                        int
		wantRule                         string
		wantStops                        int
	}{
		{"rule due", true, false, false, false, false, 2, SleepOff, 1},
		{"no rule", false, false, false, false, true, 1, SleepOff, 0},
		{"rule cleared first", true, true, false, false, true, 1, SleepOff, 0},
		{"not the current entry", true, false, true, false, true, 1, SleepAfterEntry, 0},
		{"ended elsewhere", true, false, false, true, false, 1, SleepAfterEntry, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv")})
			run(t, ctx, p)
			r := &fakeRemote{}
			require.NoError(t, p.SetRemote(ctx, r, false))
			require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
			if tt.rule {
				require.NoError(t, p.SetSleepAfter(ctx, 1))
			}
			q, err := p.Queue(ctx)
			require.NoError(t, err)
			require.NoError(t, p.RemoteUpdate(ctx, q.Items[1].UID, 0, false, -1))
			if tt.clear {
				require.NoError(t, p.SetSleep(ctx, SleepOff, 0))
			}
			r.take()

			switch {
			case tt.elsewhere:
				require.NoError(t, p.SetRemote(ctx, nil, false))
			case tt.wrongUID:
				require.NoError(t, p.RemoteRanOut(ctx, q.Items[0].UID))
			default:
				require.NoError(t, p.RemoteRanOut(ctx, q.Items[1].UID))
			}
			st, err := p.Status(ctx)
			require.NoError(t, err)
			if tt.wantCast {
				assert.Equal(t, StatePlaying, st.State)
			} else {
				assert.Equal(t, StateStopped, st.State)
			}
			assert.Equal(t, tt.wantIndex, st.Index)
			assert.Equal(t, tt.wantRule, st.Sleep.Mode)
			stops := 0
			for _, l := range r.take() {
				if l == "stop" {
					stops++
				}
			}
			assert.Equal(t, tt.wantStops, stops)
		})
	}
}

// While a remote plays, every transport command reaches it and none needs
// mpv (there is none here).
func TestARemoteTakesOverPlayback(t *testing.T) {
	s := testenv.NewSteps(t)
	var mu sync.Mutex
	played := 0
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Publish: func(topic string, _ any) {
		if topic == TopicPlayed {
			mu.Lock()
			played++
			mu.Unlock()
		}
	}})
	plays := func() int {
		mu.Lock()
		defer mu.Unlock()
		return played
	}
	ctx := run(t, context.Background(), p)
	r := &fakeRemote{}
	require.NoError(s, p.SetRemote(ctx, r, false))
	status := func() Status {
		s.Helper()
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st
	}

	s.Step("every transport command reaches it")
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{}))
	require.NoError(s, p.Pause(ctx))
	require.NoError(s, p.Toggle(ctx))
	require.NoError(s, p.Seek(ctx, 30, false))
	require.NoError(s, p.Seek(ctx, -10, true))
	require.NoError(s, p.SetVolume(ctx, 40, false))
	require.NoError(s, p.Next(ctx))
	assert.Equal(s, []string{"load a at 0", "paused false", "paused true", "paused false", "seek 30", "seek 20", "volume 40", "load b at 0"}, r.take())

	s.Step("what it reports is followed, and taking playback back keeps its spot")
	q, err := p.Queue(ctx)
	require.NoError(s, err)
	require.NoError(s, p.RemoteUpdate(ctx, q.Items[2].UID, 42, true, 55))
	st := status()
	assert.Equal(s, 2, st.Index)
	assert.Equal(s, StatePaused, st.State)
	assert.Equal(s, 42.0, st.Position)
	assert.True(s, st.Casting)
	require.NoError(s, p.SetRemote(ctx, nil, false))
	st = status()
	assert.False(s, st.Casting)
	assert.Equal(s, StateStopped, st.State)
	assert.Equal(s, 42.0, st.Position, "resume continues where the remote was")
	assert.Equal(s, 2, st.Index)

	s.Step("repeat all loops the remote's queue")
	require.NoError(s, p.SetRemote(ctx, r, false))
	require.NoError(s, p.SetRepeat(ctx, RepeatAll))
	require.NoError(s, p.Stop(ctx))
	assert.Equal(s, []string{"load c at 42", "loop", "load c at -1", "stop"}, r.take())

	s.Step("a listen on it counts once, also when it is handed over half way")
	// The stop ended the cast.
	require.NoError(s, p.SetRemote(ctx, &fakeRemote{}, false))
	require.NoError(s, p.Play(ctx, []source.Track{{Library: "l", ID: "x", Duration: 600}}, 0, Origin{}))
	q, err = p.Queue(ctx)
	require.NoError(s, err)
	uid := q.Items[0].UID
	for pos := 1.0; pos <= 600; pos++ {
		if pos == 250 {
			require.NoError(s, p.SetRemote(ctx, &fakeRemote{}, false))
		}
		require.NoError(s, p.RemoteUpdate(ctx, uid, pos, false, -1))
	}
	assert.Equal(s, 1, plays())

	s.Step("a queue started paused over a playing one never unpauses it")
	r = &fakeRemote{}
	require.NoError(s, p.SetRemote(ctx, r, false))
	require.NoError(s, p.Play(ctx, tracks("x", "y"), 0, Origin{}))
	require.Equal(s, StatePlaying, status().State)
	r.take()
	require.NoError(s, p.PlayShuffled(ctx, tracks("a", "b", "c"), Origin{}, StartPaused))
	assert.Equal(s, StatePaused, status().State)
	after := r.take()
	require.NotEmpty(s, after)
	assert.Equal(s, "paused true", after[0], "paused before the new queue loads")
	assert.NotContains(s, after, "paused false")
}

// A stop rule ahead cuts the queue the receiver gets after its entry, so it
// ends there by itself.
func TestACastQueueFollowsTheStopRule(t *testing.T) {
	s := testenv.NewSteps(t)
	p, ctx := castPlayer(s.T, Config{})
	r := &fakeRemote{}
	require.NoError(s, p.SetRemote(ctx, r, false))
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c", "d"), 0, Origin{}))
	gets := func(final bool, ids ...string) {
		s.Helper()
		got, f := r.queue()
		assert.Equal(s, ids, got)
		assert.Equal(s, final, f, "final")
	}

	s.Step("it ends after the rule's entry, or the current track for end of track")
	require.NoError(s, p.SetSleepAfter(ctx, 2))
	gets(true, "a", "b", "c")
	require.NoError(s, p.SetSleep(ctx, SleepEndOfTrack, 0))
	gets(true, "a")

	s.Step("clearing the rule, or its entry leaving the queue, gives the rest back")
	require.NoError(s, p.SetSleep(ctx, SleepOff, 0))
	gets(false, "a", "b", "c", "d")
	require.NoError(s, p.SetSleepAfter(ctx, 1))
	require.NoError(s, p.Remove(ctx, 1))
	gets(false, "a", "c", "d")

	s.Step("with repeat all a rule behind wraps the queue round to it")
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c", "d"), 0, Origin{}))
	require.NoError(s, p.SetRepeat(ctx, RepeatAll))
	require.NoError(s, p.SetSleepAfter(ctx, 1))
	require.NoError(s, p.Jump(ctx, 2))
	gets(true, "c", "d", "a", "b")
	assert.Equal(s, 0, r.index)
}

func TestAStopRuleThatCannotFire(t *testing.T) {
	s := testenv.NewSteps(t)
	p, ctx := castPlayer(s.T, Config{})
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c", "d"), 1, Origin{}))
	mode := func() string {
		s.Helper()
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st.Sleep.Mode
	}

	s.Step("one outside the queue or behind is refused, numbered as the user sees it")
	assert.ErrorContains(s, p.SetSleepAfter(ctx, 4), "queue entry 5 doesn't exist")
	assert.ErrorContains(s, p.SetSleepAfter(ctx, 0), "queue entry 1 is behind the current track")
	assert.Equal(s, SleepOff, mode())
	assert.NoError(s, p.SetSleepAfter(ctx, 2))

	s.Step("one passed by a jump is cleared")
	require.NoError(s, p.Jump(ctx, 3))
	assert.Equal(s, SleepOff, mode())

	s.Step("unless repeat all comes back to it")
	require.NoError(s, p.Jump(ctx, 0))
	require.NoError(s, p.SetRepeat(ctx, RepeatAll))
	require.NoError(s, p.SetSleepAfter(ctx, 1))
	require.NoError(s, p.Jump(ctx, 3))
	assert.Equal(s, SleepAfterEntry, mode())
}

// A receiver plays at 1 whatever speed is saved, and that is what the position
// is counted at. The saved speed is back once playback is.
func TestACastReportsSpeedOne(t *testing.T) {
	s := testenv.NewSteps(t)
	var mu sync.Mutex
	var reported []float64
	opts := DefaultOptions()
	opts.Speed = 1.5
	p := New(Config{Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), Options: opts, Publish: func(topic string, d any) {
		if topic == TopicPosition {
			mu.Lock()
			reported = append(reported, d.(Position).Speed)
			mu.Unlock()
		}
	}})
	// A fake mpv, so the saved speed applies here.
	useStalling(p, 0)
	ctx := run(t, context.Background(), p)
	require.NoError(s, p.SetRemote(ctx, &fakeRemote{}, false))
	speed := func() float64 {
		s.Helper()
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st.Speed
	}

	s.Step("status and position report 1 while casting")
	require.NoError(s, p.Play(ctx, tracks("a"), 0, Origin{}))
	q, err := p.Queue(ctx)
	require.NoError(s, err)
	require.NoError(s, p.RemoteUpdate(ctx, q.Items[0].UID, 10, false, -1))
	assert.Equal(s, 1.0, speed())
	mu.Lock()
	assert.Equal(s, []float64{1}, reported)
	mu.Unlock()

	s.Step("a speed set meanwhile is saved, not reported")
	opts.Speed = 2
	require.NoError(s, p.Configure(ctx, opts))
	assert.Equal(s, 1.0, speed())

	s.Step("it applies when playback comes back")
	require.NoError(s, p.SetRemote(ctx, nil, false))
	assert.Equal(s, 2.0, speed())
}
