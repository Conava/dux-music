package player

import (
	"context"
	"encoding/binary"
	"fmt"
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
func writeWAV(t *testing.T, path string, seconds float64) {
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
	require.NoError(t, p.PlayFeed(ctx, feed, Origin{Kind: "tracks"}))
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

func TestVolumeDropsWhenBoostIsTurnedOff(t *testing.T) {
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv")})
	p.volume = 120
	p.opts.VolumeMax = 100
	p.applyOptions(context.Background())
	assert.Equal(t, 100.0, p.status().Volume)
}

func TestFallbackGainPrefersServerValuesForTheMode(t *testing.T) {
	g := func(v float64) *float64 { return &v }
	measured := g(4)
	tests := []struct {
		name string
		mode string
		rg   *source.ReplayGain
		want *float64
	}{
		{name: "track mode uses track gain", mode: "track", rg: &source.ReplayGain{Track: g(-7), Album: g(-5)}, want: g(-7)},
		{name: "album mode uses album gain", mode: "album", rg: &source.ReplayGain{Track: g(-7), Album: g(-5)}, want: g(-5)},
		{name: "album mode without album gain", mode: "album", rg: &source.ReplayGain{Track: g(-7)}, want: g(-7)},
		{name: "no server values: measured", mode: "track", want: measured},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(Config{})
			p.opts.ReplayGain = tt.mode
			assert.Equal(t, tt.want, p.fallbackGain(source.Track{ReplayGain: tt.rg}, measured))
		})
	}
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

func TestSeekBeforeLoadSurvivesStop(t *testing.T) {
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv")})
	p.active, p.loaded = true, false
	require.NoError(t, p.seek(context.Background(), 9, false))
	p.onProperty("time-pos", []byte("0"))
	p.stop(context.Background())
	assert.Equal(t, 9.0, p.status().Position)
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

// Real mpv: the sleep timer's end of track stops before the next track
// (which resume then plays), and clearing with keepCurrent keeps playing.
func TestSleepAtEndOfTrackAndClearKeepingCurrent(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for id, secs := range map[string]float64{"a": 0.6, "b": 0.6, "c": 0.6, "long": 30} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], secs)
	}
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 0, Origin{Kind: "adhoc"}))
	require.NoError(t, p.SetSleep(ctx, SleepEndOfTrack, 0))
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.State == StateStopped
	}, testenv.Wait, 20*time.Millisecond, "playback did not stop at the end of the track")
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Index, "the next track is lined up for resume")
	assert.Equal(t, SleepOff, st.Sleep.Mode)

	require.NoError(t, p.Play(ctx, tracks("long", "a", "b"), 0, Origin{Kind: "adhoc"}))
	require.NoError(t, p.Clear(ctx, true))
	st, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePlaying, st.State)
	assert.Equal(t, 1, st.Length)
	assert.Equal(t, "long", st.Track.ID)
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

// Real mpv: with auto-continue on, the last track of the queue gets more
// tracks behind it and playback goes on.
func TestAutoContinueExtendsTheQueue(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{}
	for _, id := range []string{"a", "b"} {
		res[id] = filepath.Join(dir, id+".wav")
		writeWAV(t, res[id], 0.6)
	}
	opts := DefaultOptions()
	opts.AutoContinue = ContinueRandom
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res,
		Options: opts, Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
			return tracks("b"), nil
		}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{Kind: "track"}))
	require.Eventually(t, func() bool {
		st, _ := p.Status(ctx)
		return st.Track != nil && st.Track.ID == "b"
	}, testenv.Wait, 20*time.Millisecond, "the queue did not continue")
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

// A stop rule that can't fire is refused, and the message numbers the entry
// as the user sees it.
func TestSleepAfterRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useNull(t)
		dir := t.TempDir()
		res := pathResolver{}
		for _, id := range []string{"a", "b", "c"} {
			res[id] = filepath.Join(dir, id+".wav")
			writeWAV(t, res[id], 0.4)
		}
		p := New(Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Options: DefaultOptions()})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		run(t, ctx, p)
		require.NoError(t, p.Play(ctx, tracks("a", "b", "c"), 1, Origin{Kind: "adhoc"}))

		assert.ErrorContains(t, p.SetSleepAfter(ctx, 4), "queue entry 5 doesn't exist")
		assert.ErrorContains(t, p.SetSleepAfter(ctx, 0), "queue entry 1 is behind the current track")
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, SleepOff, st.Sleep.Mode)
		assert.NoError(t, p.SetSleepAfter(ctx, 2))
	})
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

// A continue is seeded by every track of the session, not only the last;
// a new play starts a new session.
func TestContinueSeedsAreTheSession(t *testing.T) {
	var mu sync.Mutex
	var seeds [][]string
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	p, ctx := castPlayer(t, Config{Options: opts,
		Continue: func(_ context.Context, _ string, s []source.Track, _ map[source.Ref]bool) ([]source.Track, error) {
			mu.Lock()
			defer mu.Unlock()
			var got []string
			for _, t := range s {
				got = append(got, t.ID)
			}
			seeds = append(seeds, got)
			return tracks(fmt.Sprintf("c%d", len(seeds))), nil
		}})
	calls := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(seeds)
	}
	require.NoError(t, p.Play(ctx, tracks("a", "b"), 1, Origin{}))
	require.Eventually(t, func() bool { return queued(ctx, p) == 3 }, testenv.Wait, 5*time.Millisecond)
	require.NoError(t, p.Next(ctx))
	require.Eventually(t, func() bool { return calls() == 2 }, testenv.Wait, 5*time.Millisecond)
	require.NoError(t, p.Play(ctx, tracks("x"), 0, Origin{}))
	require.Eventually(t, func() bool { return calls() == 3 }, testenv.Wait, 5*time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, [][]string{{"a", "b"}, {"a", "b", "c1"}, {"x"}}, seeds)
}

// While shuffled, the newest seeds are the tracks played last, not the list's
// last tracks.
func TestContinueSeedsFollowPlayOrder(t *testing.T) {
	var mu sync.Mutex
	var seeds []string
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	p, ctx := castPlayer(t, Config{Options: opts,
		Continue: func(_ context.Context, _ string, s []source.Track, _ map[source.Ref]bool) ([]source.Track, error) {
			mu.Lock()
			defer mu.Unlock()
			seeds = nil
			for _, t := range s {
				seeds = append(seeds, t.ID)
			}
			return nil, nil
		}})
	require.NoError(t, p.PlayShuffled(ctx, tracks("a", "b", "c", "d", "e", "f", "g", "h"), Origin{}))
	var played []string
	for {
		st, err := p.Status(ctx)
		require.NoError(t, err)
		require.NotNil(t, st.Track)
		played = append(played, st.Track.ID)
		if len(played) == 8 {
			break
		}
		require.NoError(t, p.Next(ctx))
	}
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seeds) == 8
	}, testenv.Wait, 5*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, played, seeds)
}

// refusedResolver fails once release is closed.
type refusedResolver struct {
	err     error
	release chan struct{}
}

func (r refusedResolver) Stream(context.Context, source.Ref) (Stream, error) {
	<-r.release
	return Stream{}, r.err
}

// A stream the service refuses reaches the UI with the error's code, so it
// can word the hint itself.
func TestStreamFailureCarriesItsCode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useNull(t)
		dir := t.TempDir()
		errs := make(chan map[string]string, 8)
		release := make(chan struct{})
		p := New(Config{
			Binary:   filepath.Join(dir, "no-mpv"),
			Socket:   filepath.Join(dir, "mpv.sock"),
			Resolver: refusedResolver{fmt.Errorf("stream: %w", source.ErrNeedsYtDlp), release},
			Options:  DefaultOptions(),
			Publish: func(topic string, data any) {
				if topic == TopicError {
					errs <- data.(map[string]string)
				}
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		run(t, ctx, p)

		// The caller leaves before the resolver answers, so nobody hears the
		// failure but the UI's error topic.
		playCtx, leave := context.WithCancel(ctx)
		require.Error(t, func() error {
			go func() { time.Sleep(50 * time.Millisecond); leave() }()
			return p.Play(playCtx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "adhoc"})
		}())
		close(release)
		select {
		case e := <-errs:
			assert.Equal(t, "needsYtDlp", e["code"])
			assert.Contains(t, e["message"], "yt-dlp")
		case <-time.After(10 * time.Second):
			t.Fatal("no error reached the UI")
		}
	})
}
