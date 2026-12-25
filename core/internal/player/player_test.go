package player

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player/engine"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// writeWAV writes a silent 16-bit mono WAV of the given length.
func writeWAV(t testing.TB, path string, seconds float64) {
	t.Helper()
	const rate = 8000
	n := int(seconds * rate)
	data := make([]byte, 44+2*n)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+2*n))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(2*n))
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

type pathResolver map[string]string

func (r pathResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	return Stream{URL: r[ref.ID]}, nil
}

type recorder struct {
	mu     sync.Mutex
	status []Status
}

func (r *recorder) publish(topic string, data any) {
	if topic != TopicStatus {
		return
	}
	r.mu.Lock()
	r.status = append(r.status, data.(Status))
	r.mu.Unlock()
}

func (r *recorder) saw(pred func(Status) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.status {
		if pred(s) {
			return true
		}
	}
	return false
}

// useNull makes the built-in player play to Null outputs; it returns the
// one opened last.
func useNull(t *testing.T) func() *engine.Null {
	var mu sync.Mutex
	var last *engine.Null
	old := builtinOutput
	builtinOutput = func(context.Context) (engine.Output, error) {
		mu.Lock()
		defer mu.Unlock()
		last = engine.NewNull(false)
		return last, nil
	}
	t.Cleanup(func() { builtinOutput = old })
	return func() *engine.Null {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
}

// Runs both backends, mpv with its null audio output and the built-in one
// with a Null output: the daemon's queue must follow the backend's own move
// to the prefetched next track, and a crashed backend must come back on
// the same track.
func TestPlayerFollowsTheBackend(t *testing.T) {
	t.Run("mpv", func(t *testing.T) {
		t.Parallel()
		bin, err := exec.LookPath("mpv")
		if err != nil {
			t.Skip("mpv not installed")
		}
		followTheBackend(t, Config{Binary: bin, ExtraArgs: []string{"--ao=null"}}, func(proc *process) {
			require.NoError(t, proc.signal(os.Kill))
		})
	})
	t.Run("builtin", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			last := useNull(t)
			followTheBackend(t, Config{Backend: BackendBuiltin}, func(*process) { last().Lose() })
		})
	})
}

func followTheBackend(t *testing.T, cfg Config, crash func(*process)) {
	dir := t.TempDir()
	res := pathResolver{}
	var queue []source.Track
	for _, id := range []string{"a", "b", "c"} {
		p := filepath.Join(dir, id+".wav")
		writeWAV(t, p, 0.4)
		res[id] = p
		queue = append(queue, source.Track{Library: "l", ID: id, Title: id})
	}
	long := filepath.Join(dir, "long.wav")
	writeWAV(t, long, 30)
	res["long"] = long

	rec := &recorder{}
	cfg.Socket, cfg.Resolver, cfg.Publish = filepath.Join(dir, "mpv.sock"), res, rec.publish
	p := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, queue, 0, Origin{Kind: "adhoc"}))
	require.Eventually(t, func() bool {
		return rec.saw(func(s Status) bool { return s.State == StatePlaying && s.Index == 2 })
	}, testenv.Wait, 20*time.Millisecond, "queue never reached the third track")
	require.Eventually(t, func() bool {
		st, err := p.Status(ctx)
		return err == nil && st.State == StateStopped
	}, testenv.Wait, 20*time.Millisecond, "playback did not stop at the end of the queue")
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, st.Index)

	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "long", Title: "long"}}, 0, Origin{Kind: "track"}))
	require.NoError(t, p.Seek(ctx, 12, false))
	var proc *process
	require.NoError(t, p.do(ctx, func(context.Context) error { proc = p.proc; return nil }))
	// The status shows a seek's target at once; wait for the backend to land it.
	require.Eventually(t, func() bool {
		var landed bool
		_ = p.do(ctx, func(context.Context) error {
			landed = p.loaded && p.pendingSeek < 0 && p.sentSeek < 0 && p.pos >= 12
			return nil
		})
		return landed
	}, testenv.Wait, 20*time.Millisecond)
	crash(proc)

	require.Eventually(t, func() bool {
		var restarted bool
		_ = p.do(ctx, func(context.Context) error { restarted = p.proc != nil && p.proc != proc && p.loaded; return nil })
		return restarted
	}, testenv.Wait, 20*time.Millisecond, "mpv was not restarted")
	st, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePlaying, st.State)
	assert.Equal(t, "long", st.Track.ID)
	assert.GreaterOrEqual(t, st.Position, 12.0, "position was not restored")

	require.NoError(t, p.Stop(ctx))
	st, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StateStopped, st.State)
	assert.GreaterOrEqual(t, st.Position, 12.0, "stop keeps the position")
	require.NoError(t, p.Resume(ctx))
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.State == StatePlaying && st.Position >= 12
	}, testenv.Wait, 20*time.Millisecond, "resume after stop did not continue from the position")

	feed := &fakeFeed{batches: [][]source.Track{queue, {{Library: "l", ID: "long", Title: "long"}}, queue}}
	require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}, StartPlaying))
	require.Eventually(t, func() bool {
		q, _ := p.Queue(ctx)
		return len(q.Items) == 7
	}, testenv.Wait, 20*time.Millisecond, "a feed queue running low was not topped up")
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	assert.False(t, q.Origin.Modified, "refills are not edits")
}

type fakeFeed struct {
	mu      sync.Mutex
	batches [][]source.Track
}

func (f *fakeFeed) Next(context.Context, int) ([]source.Track, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.batches) == 0 {
		return nil, nil
	}
	b := f.batches[0]
	f.batches = f.batches[1:]
	return b, nil
}

// mpv runs a seek after its command has been answered and reports the old
// position until then; a crash in between must restart at the seek target.
func TestPositionWaitsForTheSeekToLand(t *testing.T) {
	type event struct {
		name string
		data string
		seek float64
		rel  float64
		// lost makes the seek in flight older than seekLost.
		lost bool
	}
	tests := []struct {
		name   string
		loaded bool
		events []event
		want   float64
	}{
		{name: "seek before load, file start reported", events: []event{{name: "file-loaded"}, {name: "time-pos", data: "0.049"}}, want: 12},
		{name: "seek before load, landed", events: []event{{name: "file-loaded"}, {name: "time-pos", data: "0.049"}, {name: "seek"}, {name: "time-pos", data: "12.05"}}, want: 12.05},
		{name: "seek while playing, old position reported", loaded: true, events: []event{{seek: 20}, {name: "time-pos", data: "12.1"}}, want: 20},
		{name: "seek while playing, landed", loaded: true, events: []event{{seek: 20}, {name: "seek"}, {name: "time-pos", data: "20.05"}}, want: 20.05},
		{name: "late event of an earlier seek keeps the later target", loaded: true, events: []event{{seek: 20}, {seek: 30}, {name: "seek"}, {name: "time-pos", data: "20.1"}}, want: 30},
		{name: "last seek event releases the target", loaded: true, events: []event{{seek: 20}, {seek: 30}, {name: "seek"}, {name: "seek"}, {name: "time-pos", data: "30.05"}}, want: 30.05},
		{name: "a seek asked for while one runs goes out after it", loaded: true, events: []event{{seek: 20}, {seek: 25}, {name: "seek"}, {name: "time-pos", data: "20.1"}}, want: 25},
		{name: "that seek lands with its own event", loaded: true, events: []event{{seek: 20}, {seek: 25}, {name: "seek"}, {name: "seek"}, {name: "time-pos", data: "25.05"}}, want: 25.05},
		{name: "relative seeks add up", loaded: true, events: []event{{rel: 5}, {rel: 5}, {name: "seek"}, {name: "time-pos", data: "17.1"}}, want: 22},
		{name: "relative seeks land at the sum", loaded: true, events: []event{{rel: 5}, {rel: 5}, {name: "seek"}, {name: "seek"}, {name: "time-pos", data: "22.05"}}, want: 22.05},
		{name: "a near seek doesn't land on the old position", loaded: true, events: []event{{seek: 12.5}, {name: "time-pos", data: "12.1"}, {seek: 30}, {name: "seek"}, {name: "time-pos", data: "12.6"}}, want: 30},
		{name: "a failed seek gives the position back", loaded: true, events: []event{{seek: 20}, {name: "seek"}, {name: "time-pos", data: "12.3"}}, want: 12.3},
		{name: "a lost seek event gives the position back", loaded: true, events: []event{{seek: 20}, {lost: true}, {name: "time-pos", data: "12.6"}}, want: 12.6},
		{name: "a lost seek event drops the waiting one too", loaded: true, events: []event{{seek: 20}, {seek: 30}, {lost: true}, {name: "time-pos", data: "12.6"}}, want: 12.6},
		{name: "after a lost seek event the next one still lands", loaded: true, events: []event{{seek: 20}, {lost: true}, {seek: 30}, {name: "seek"}, {name: "time-pos", data: "30.05"}}, want: 30.05},
		{name: "unseekable stream drops the seek", events: []event{{name: "file-loaded"}, {name: "seekable", data: "false"}, {name: "time-pos", data: "3"}}, want: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
			useStalling(p, 0)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			run(t, ctx, p)
			require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 30}}, 0, Origin{Kind: "track"}))
			if tt.loaded {
				require.NoError(t, p.do(ctx, func(context.Context) error {
					p.handle(message{Event: "file-loaded"})
					p.onProperty("time-pos", []byte("12"))
					return nil
				}))
			} else {
				require.NoError(t, p.Seek(ctx, 12, false))
			}
			for _, ev := range tt.events {
				if ev.seek > 0 {
					require.NoError(t, p.Seek(ctx, ev.seek, false))
					continue
				}
				if ev.rel != 0 {
					require.NoError(t, p.Seek(ctx, ev.rel, true))
					continue
				}
				if ev.lost {
					require.NoError(t, p.do(ctx, func(context.Context) error {
						p.sentAt = p.sentAt.Add(-seekLost)
						return nil
					}))
					continue
				}
				require.NoError(t, p.do(ctx, func(context.Context) error {
					if ev.data == "" {
						p.handle(message{Event: ev.name})
					} else {
						p.onProperty(ev.name, []byte(ev.data))
					}
					return nil
				}))
			}
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.InDelta(t, tt.want, st.Position, 0.001)
		})
	}
}

// A play counts once half the track has been heard; a seek past the middle
// is not listening.
func TestPlayCountsAtHalfTheTrack(t *testing.T) {
	tests := []struct {
		name  string
		steps []float64
		want  int
	}{
		{name: "listened to the middle", steps: []float64{1, 2, 3, 50, 51}, want: 0},
		{name: "listened past the middle", steps: stepsTo(52), want: 1},
		{name: "seek to the end", steps: []float64{1, 2, 90, 91, 92}, want: 0},
		{name: "repeat one counts again", steps: append(stepsTo(60), append([]float64{0.5}, stepsTo(60)...)...), want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			played := 0
			p := New(Config{Publish: func(topic string, _ any) {
				if topic == TopicPlayed {
					played++
				}
			}})
			p.queue.Replace([]source.Track{{Library: "l", ID: "x", Duration: 100}}, 0, Origin{})
			p.dur = 100
			p.resetPlay(0)
			for _, pos := range tt.steps {
				p.countPlay(pos)
			}
			assert.Equal(t, tt.want, played)
		})
	}
}

func stepsTo(end float64) []float64 {
	var out []float64
	for pos := 1.0; pos <= end; pos++ {
		out = append(out, pos)
	}
	return out
}

// Stopping after a queue entry follows the entry through edits, on mpv and
// on the built-in player.
func TestSleepAfterEntry(t *testing.T) {
	mpv, mpvErr := exec.LookPath("mpv")
	tests := []struct {
		name string
		edit func(ctx context.Context, p *Player) error
		want string // the track stopped on; "" plays to the end of the queue
	}{
		{"untouched", nil, "c"},
		{"moved later", func(ctx context.Context, p *Player) error { return p.Move(ctx, 2, 3) }, "c"},
		{"moved earlier", func(ctx context.Context, p *Player) error { return p.Move(ctx, 2, 1) }, "c"},
		{"removed", func(ctx context.Context, p *Player) error { return p.Remove(ctx, 2) }, ""},
	}
	for _, backend := range []string{"mpv", "builtin"} {
		for _, tt := range tests {
			check := func(t *testing.T) {
				bin := mpv
				switch {
				case backend == "builtin":
					useNull(t)
					bin = filepath.Join(t.TempDir(), "no-mpv")
				case mpvErr != nil:
					t.Skip("mpv not installed")
				}
				dir := t.TempDir()
				res := pathResolver{}
				for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
					res[id] = filepath.Join(dir, id+".wav")
					writeWAV(t, res[id], 0.4)
				}
				p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: DefaultOptions()})
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				run(t, ctx, p)

				require.NoError(t, p.Play(ctx, tracks("a", "b", "c", "d", "e", "f"), 0, Origin{Kind: "adhoc"}))
				require.NoError(t, p.SetSleepAfter(ctx, 2))
				if tt.edit != nil {
					require.NoError(t, tt.edit(ctx, p))
				}
				require.Eventually(t, func() bool {
					st, _ := p.Status(ctx)
					return st.State == StateStopped
				}, testenv.Wait, 20*time.Millisecond, "playback did not stop")
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, SleepOff, st.Sleep.Mode)
				if tt.want == "" {
					assert.Equal(t, st.Length-1, st.Index, "nothing stopped it before the end")
					return
				}
				q, err := p.Queue(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, q.Items[st.Index-1].Track.ID, "stopped right after the entry, with the next lined up")
			}
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				if backend == "builtin" {
					synctest.Test(t, check)
					return
				}
				t.Parallel()
				check(t)
			})
		}
	}
}

// With repeat one a stop rule stops on the track it repeated, which resume
// plays again.
func TestAStopRuleWithRepeatOne(t *testing.T) {
	mpv, mpvErr := exec.LookPath("mpv")
	rules := []struct {
		name string
		ids  []string
		set  func(ctx context.Context, p *Player) error
	}{
		{"end of track", []string{"a", "b"}, func(ctx context.Context, p *Player) error { return p.SetSleep(ctx, SleepEndOfTrack, 0) }},
		{"after entry", []string{"a", "b"}, func(ctx context.Context, p *Player) error { return p.SetSleepAfter(ctx, 0) }},
		{"last entry", []string{"a"}, func(ctx context.Context, p *Player) error { return p.SetSleepAfter(ctx, 0) }},
	}
	for _, backend := range []string{"mpv", "builtin"} {
		for _, tt := range rules {
			check := func(t *testing.T) {
				bin := mpv
				switch {
				case backend == "builtin":
					useNull(t)
					bin = filepath.Join(t.TempDir(), "no-mpv")
				case mpvErr != nil:
					t.Skip("mpv not installed")
				}
				dir := t.TempDir()
				res := pathResolver{}
				for _, id := range tt.ids {
					res[id] = filepath.Join(dir, id+".wav")
					writeWAV(t, res[id], 0.6)
				}
				p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: DefaultOptions()})
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				run(t, ctx, p)

				require.NoError(t, p.SetRepeat(ctx, RepeatOne))
				require.NoError(t, p.Play(ctx, tracks(tt.ids...), 0, Origin{Kind: "adhoc"}))
				require.NoError(t, tt.set(ctx, p))
				require.Eventually(t, func() bool {
					st, _ := p.Status(ctx)
					return st.State == StateStopped
				}, testenv.Wait, 20*time.Millisecond, "playback did not stop")
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, 0, st.Index)
				assert.Equal(t, SleepOff, st.Sleep.Mode)
				assert.False(t, st.Ended, "resume plays this track, not the queue over")

				require.NoError(t, p.Resume(ctx))
				st, err = p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StatePlaying, st.State)
				assert.Equal(t, "a", st.Track.ID)
			}
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				if backend == "builtin" {
					synctest.Test(t, check)
					return
				}
				t.Parallel()
				check(t)
			})
		}
	}
}

type probeResolver struct {
	pathResolver
	mu    sync.Mutex
	asked int
}

func (r *probeResolver) Probe(_ context.Context, _ source.Ref, done func(gain float64)) {
	r.mu.Lock()
	r.asked++
	r.mu.Unlock()
	go done(-9)
}

// Which gain a track plays with: the server's ReplayGain value, else the
// measured one, else one probed from its stream; nothing while ReplayGain
// is off.
func TestGainForATrack(t *testing.T) {
	server, measured := -3.0, -5.0
	tests := []struct {
		name       string
		rg         *source.ReplayGain
		measured   *float64
		replayGain string
		want       *float64
		wantProbe  bool
	}{
		{name: "server value", rg: &source.ReplayGain{Track: &server}, replayGain: "track", want: &server},
		{name: "measured", measured: &measured, replayGain: "track", want: &measured},
		{name: "nothing known is probed", replayGain: "track", want: new(-9.0), wantProbe: true},
		{name: "off probes nothing", replayGain: "no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &probeResolver{}
			opts := DefaultOptions()
			opts.ReplayGain = tt.replayGain
			p := New(Config{Resolver: res, Options: opts})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run(t, ctx, p)
			var it Item
			require.NoError(t, p.do(ctx, func(context.Context) error {
				p.queue.Replace([]source.Track{{Library: "l", ID: "a", ReplayGain: tt.rg}}, 0, Origin{Kind: "adhoc"})
				it, _ = p.queue.Current()
				p.keepStream(it, Stream{GainDB: tt.measured})
				return nil
			}))
			gain := func() (g *float64) {
				_ = p.do(ctx, func(context.Context) error { g = p.fallbackGain(it.Track, p.streams[it.UID].GainDB); return nil })
				return g
			}
			if tt.want != nil {
				require.Eventually(t, func() bool { return gain() != nil }, testenv.Wait, 5*time.Millisecond)
				assert.Equal(t, *tt.want, *gain())
			} else {
				time.Sleep(20 * time.Millisecond)
				assert.Nil(t, gain())
			}
			res.mu.Lock()
			defer res.mu.Unlock()
			assert.Equal(t, tt.wantProbe, res.asked > 0)
		})
	}
}

// mpv moves into the lined-up next track while the user removes or moves it:
// the queue follows to what it now says is next and mpv is told to play that.
func TestDroppedNextAfterGaplessMoveOn(t *testing.T) {
	tests := []struct {
		name string
		ids  []string
		edit func(ctx context.Context, p *Player) error
		want string // the track playing afterwards; empty: playback ended
	}{
		{"remove", []string{"a", "b", "c", "d"}, func(ctx context.Context, p *Player) error { return p.Remove(ctx, 1) }, "c"},
		{"move", []string{"a", "b", "c", "d"}, func(ctx context.Context, p *Player) error { return p.Move(ctx, 1, 3) }, "c"},
		{"nothing next", []string{"a", "b"}, func(ctx context.Context, p *Player) error { return p.Remove(ctx, 1) }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			res := pathResolver{}
			for _, id := range tt.ids {
				res[id] = filepath.Join(dir, id+".wav")
			}
			p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: res})
			useStalling(p, 0)
			ctx := run(t, context.Background(), p)
			require.NoError(t, p.Play(ctx, tracks(tt.ids...), 0, Origin{Kind: "adhoc"}))

			var dropped int64
			require.Eventually(t, func() bool {
				_ = p.do(ctx, func(context.Context) error { dropped = p.nextEntry; return nil })
				return dropped != 0
			}, testenv.Wait, 10*time.Millisecond, "the next track was never lined up")
			require.NoError(t, p.do(ctx, func(context.Context) error {
				p.onEndFile(message{Event: "end-file", EntryID: p.curEntry, Reason: "eof"})
				return nil
			}))
			require.NoError(t, tt.edit(ctx, p))
			require.NoError(t, p.do(ctx, func(context.Context) error { p.onStartFile(dropped); return nil }))

			if tt.want == "" {
				require.Eventually(t, func() bool {
					st, err := p.Status(ctx)
					return err == nil && st.Ended && st.State == StateStopped
				}, testenv.Wait, 10*time.Millisecond, "playback did not end")
				return
			}
			require.Eventually(t, func() bool {
				var cur int64
				_ = p.do(ctx, func(context.Context) error { cur = p.curEntry; return nil })
				st, err := p.Status(ctx)
				return err == nil && st.Track != nil && st.Track.ID == tt.want && cur > dropped
			}, testenv.Wait, 10*time.Millisecond, "the queue did not move on to the track after the dropped one")
		})
	}
}

// loopFile is what mpv has set for loop-file.
func loopFile(t testing.TB, ctx context.Context, p *Player) string {
	t.Helper()
	var loop string
	require.NoError(t, p.do(ctx, func(ctx context.Context) error {
		data, err := p.cmd(ctx, "get_property_string", "loop-file")
		loop = string(data)
		return err
	}))
	return loop
}

func TestRealMPVStopRulesAndRepeatOne(t *testing.T) {
	t.Parallel()
	bin := realMPV(t)
	s := testenv.NewSteps(t)
	res := wavs(s, 0.6, "a", "b", "c")
	res["long"] = wavs(s, 30, "long")["long"]
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res})
	ctx := run(s.T, context.Background(), p)
	stops := func() Status {
		s.Helper()
		require.Eventually(s, func() bool {
			st, _ := p.Status(ctx)
			return st.State == StateStopped
		}, testenv.Wait, 20*time.Millisecond, "playback did not stop at the end of the track")
		st, err := p.Status(ctx)
		require.NoError(s, err)
		return st
	}

	s.Step("end of track stops before the next one, which resume then plays")
	require.NoError(s, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{Kind: "adhoc"}))
	require.NoError(s, p.SetSleep(ctx, SleepEndOfTrack, 0))
	st := stops()
	assert.Equal(s, 1, st.Index, "the next track is lined up for resume")
	assert.Equal(s, SleepOff, st.Sleep.Mode)

	s.Step("clearing but keeping the current track keeps playing")
	require.NoError(s, p.Play(ctx, tracks("long", "a", "b"), 0, Origin{Kind: "adhoc"}))
	require.NoError(s, p.Clear(ctx, true))
	now, err := p.Status(ctx)
	require.NoError(s, err)
	assert.Equal(s, StatePlaying, now.State)
	assert.Equal(s, 1, now.Length)
	assert.Equal(s, "long", now.Track.ID)

	s.Step("repeat one loops the file again once a stop rule ended its track")
	require.NoError(s, p.SetRepeat(ctx, RepeatOne))
	require.NoError(s, p.Play(ctx, tracks("a", "b"), 0, Origin{Kind: "adhoc"}))
	require.NoError(s, p.SetSleep(ctx, SleepEndOfTrack, 0))
	stops()
	assert.Equal(s, `"inf"`, loopFile(s, ctx, p))

	s.Step("and after the queue drops the current track's stop rule")
	require.NoError(s, p.Play(ctx, tracks("long", "b"), 0, Origin{Kind: "adhoc"}))
	require.NoError(s, p.SetSleepAfter(ctx, 0))
	require.NoError(s, p.Clear(ctx, false))
	assert.Equal(s, `"inf"`, loopFile(s, ctx, p))
}
