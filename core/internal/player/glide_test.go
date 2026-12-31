package player

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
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

// guessResolver knows no gain, only an estimate, and measures when told to.
type guessResolver struct {
	pathResolver
	guess float64

	mu   sync.Mutex
	done map[string]func(float64)
}

func (r *guessResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	st, err := r.pathResolver.Stream(ctx, ref)
	g := r.guess
	st.GuessDB = &g
	return st, err
}

func (r *guessResolver) Probe(_ context.Context, ref source.Ref, done func(float64)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done[ref.ID] = done
}

func (r *guessResolver) measured(t *testing.T, id string, gain float64) {
	t.Helper()
	var done func(float64)
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		done = r.done[id]
		return done != nil
	}, testenv.Wait, 5*time.Millisecond, "%s was not probed", id)
	done(gain)
}

// glideRig plays on a fake mpv that logs the commands it gets.
type glideRig struct {
	p   *Player
	res *guessResolver
	ctx context.Context
	log string
}

func newGlideRig(t *testing.T, step time.Duration) *glideRig {
	t.Helper()
	old := glideEvery
	glideEvery = step
	t.Cleanup(func() { glideEvery = old })
	dir := t.TempDir()
	r := &glideRig{log: filepath.Join(dir, "mpv.log")}
	r.res = &guessResolver{pathResolver: pathResolver{"a": "/a", "b": "/b"}, guess: -10, done: map[string]func(float64){}}
	r.p = New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: r.res})
	useFake(r.p, playingMPV(r.log))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	r.ctx = run(t, ctx, r.p)
	return r
}

func (r *glideRig) commands() [][]any {
	data, _ := os.ReadFile(r.log)
	var out [][]any
	for _, line := range strings.Split(string(data), "\n") {
		var c []any
		if json.Unmarshal([]byte(line), &c) == nil && len(c) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// sets are the gains given to a file that is already open, in order.
func (r *glideRig) sets() []float64 {
	var out []float64
	for _, c := range r.commands() {
		if len(c) == 3 && c[0] == "set_property" && c[1] == "file-local-options/replaygain-fallback" {
			out = append(out, c[2].(float64))
		}
	}
	return out
}

// loads are the fallback gains the files of url were opened with; nil is none.
func (r *glideRig) loads(url string) []*float64 {
	var out []*float64
	for _, c := range r.commands() {
		if c[0] != "loadfile" || c[1] != url {
			continue
		}
		var gain *float64
		if len(c) > 4 {
			for _, o := range strings.Split(c[4].(string), ",") {
				if v, ok := strings.CutPrefix(o, "replaygain-fallback="); ok {
					g, _ := strconv.ParseFloat(v, 64)
					gain = &g
				}
			}
		}
		out = append(out, gain)
	}
	return out
}

func (r *glideRig) play(t *testing.T, ids ...string) {
	t.Helper()
	require.NoError(t, r.p.Play(r.ctx, tracks(ids...), 0, Origin{Kind: "adhoc"}))
	require.Eventually(t, func() bool {
		var ok bool
		_ = r.p.do(r.ctx, func(context.Context) error { ok = r.p.loaded && !r.p.paused; return nil })
		return ok
	}, testenv.Wait, 5*time.Millisecond)
}

func (r *glideRig) gliding() (on bool) {
	_ = r.p.do(r.ctx, func(context.Context) error { on = r.p.glide != nil || r.p.glideTick != nil; return nil })
	return on
}

func (r *glideRig) waitSets(t *testing.T, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return len(r.sets()) >= n }, testenv.Wait, time.Millisecond)
}

func (r *glideRig) settled(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return !r.gliding() }, testenv.Wait, 5*time.Millisecond)
}

// A measured gain is approached from the estimate in small even steps.
func TestGlideFromTheEstimate(t *testing.T) {
	for name, gain := range map[string]float64{"louder": -7.25, "quieter": -12.5} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newGlideRig(t, time.Millisecond)
				r.play(t, "a")
				assert.Equal(t, []*float64{new(-10.0)}, r.loads("/a"), "it starts at the estimate")
				assert.Empty(t, r.sets())

				r.res.measured(t, "a", gain)
				r.settled(t)
				sets := r.sets()
				require.NotEmpty(t, sets)
				assert.InDelta(t, gain, sets[len(sets)-1], 1e-9)
				assert.Len(t, sets, int(math.Ceil(math.Abs(gain+10)/glideStep-1e-9)))
				prev := -10.0
				for _, g := range sets {
					assert.LessOrEqual(t, math.Abs(g-prev), glideStep+1e-9)
					assert.LessOrEqual(t, math.Abs(gain-g), math.Abs(gain-prev), "it only approaches")
					prev = g
				}
			})
		})
	}
}

// What ends a glide: the track that stays gets its gain at once, one that
// goes is left alone, and either way nothing keeps running.
func TestGlideEnds(t *testing.T) {
	const gain = -4.0
	for _, tt := range []struct {
		name string
		do   func(r *glideRig) error
		// want is the last gain written; nil is wherever the glide had got to.
		want *float64
	}{
		{"pause", func(r *glideRig) error { return r.p.Pause(r.ctx) }, new(gain)},
		{"seek", func(r *glideRig) error { return r.p.Seek(r.ctx, 10, false) }, new(gain)},
		{"stop", func(r *glideRig) error { return r.p.Stop(r.ctx) }, nil},
		{"another track", func(r *glideRig) error { return r.p.Next(r.ctx) }, nil},
		{"casting", func(r *glideRig) error { return r.p.SetRemote(r.ctx, &silentRemote{}, false) }, nil},
		{"replaygain off", func(r *glideRig) error {
			o := DefaultOptions()
			o.ReplayGain = "no"
			return r.p.Configure(r.ctx, o)
		}, new(0.0)},
		{"replaygain changed", func(r *glideRig) error {
			o := DefaultOptions()
			o.ReplayGain = "album"
			return r.p.Configure(r.ctx, o)
		}, new(gain)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newGlideRig(t, 20*time.Millisecond)
				r.play(t, "a", "b")
				r.res.measured(t, "a", gain)
				r.waitSets(t, 2)
				require.NoError(t, tt.do(r))
				r.settled(t)
				sets := r.sets()
				last := sets[len(sets)-1]
				if tt.want != nil {
					assert.InDelta(t, *tt.want, last, 1e-9)
				} else {
					assert.Less(t, last, gain, "stopped short")
					time.Sleep(60 * time.Millisecond)
					assert.Len(t, r.sets(), len(sets))
				}
			})
		})
	}
}

type silentRemote struct{}

func (*silentRemote) Load([]Item, int, float64, bool) {}
func (*silentRemote) SetPaused(bool)                  {}
func (*silentRemote) Seek(float64)                    {}
func (*silentRemote) SetVolume(float64)               {}
func (*silentRemote) SetLoop(bool)                    {}
func (*silentRemote) NextDue(uint64)                  {}
func (*silentRemote) Stop()                           {}

// Which fallback a file is opened with: a known gain, else the estimate, and
// none at all while ReplayGain is off, as mpv would apply it all the same.
func TestLoadGain(t *testing.T) {
	known, guess, server, album := -5.0, -10.0, -3.0, -6.0
	for _, tt := range []struct {
		name       string
		rg         *source.ReplayGain
		st         Stream
		replayGain string
		want       *float64
	}{
		{"known", nil, Stream{GainDB: &known, GuessDB: &guess}, "track", &known},
		{"the server's", &source.ReplayGain{Track: &server}, Stream{GuessDB: &guess}, "track", &server},
		{"estimate", nil, Stream{GuessDB: &guess}, "track", &guess},
		{"track mode takes the track gain", &source.ReplayGain{Track: &server, Album: &album}, Stream{GainDB: &known}, "track", &server},
		{"album mode takes the album gain", &source.ReplayGain{Track: &server, Album: &album}, Stream{GainDB: &known}, "album", &album},
		{"album mode without one takes the track's", &source.ReplayGain{Track: &server}, Stream{GainDB: &known}, "album", &server},
		{"nothing", nil, Stream{}, "track", nil},
		{"off", nil, Stream{GainDB: &known, GuessDB: &guess}, "no", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := DefaultOptions()
			o.ReplayGain = tt.replayGain
			p := New(Config{Options: o})
			assert.Equal(t, tt.want, p.loadGain(source.Track{ReplayGain: tt.rg}, tt.st))
		})
	}
	t.Run("nothing known is probed", probesUnknownGain)
}

// A measured gain arrives for a track that is lined up or open anew.
func TestAMeasuredGainReachesTheTrack(t *testing.T) {
	t.Run("lined up as the next, as a whole", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newGlideRig(t, time.Millisecond)
			r.play(t, "a", "b")
			require.Eventually(t, func() bool { return len(r.loads("/b")) == 1 }, testenv.Wait, 5*time.Millisecond)
			r.res.measured(t, "b", -4)
			require.Eventually(t, func() bool { return len(r.loads("/b")) == 2 }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, []*float64{new(-10.0), new(-4.0)}, r.loads("/b"))
			assert.Empty(t, r.sets())
		})
	})
	t.Run("in a crossfade's second mpv, which is replaced", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newGlideRig(t, time.Millisecond)
			o := DefaultOptions()
			o.Crossfade = 2
			require.NoError(t, r.p.Configure(r.ctx, o))
			r.play(t, "a", "b")
			require.NoError(t, r.p.Seek(r.ctx, 55, false))
			lined := func() bool {
				var ok bool
				_ = r.p.do(r.ctx, func(context.Context) error { ok = r.p.xf != nil && r.p.xf.in != nil; return nil })
				return ok
			}
			require.Eventually(t, lined, 10*time.Second, 5*time.Millisecond)
			r.res.measured(t, "b", -4)
			require.Eventually(t, func() bool {
				st, _ := r.p.Status(r.ctx)
				return st.Track != nil && st.Track.ID == "b"
			}, testenv.Wait, 20*time.Millisecond)
			loads := r.loads("/b")
			assert.Equal(t, new(-4.0), loads[len(loads)-1])
			var gain float64
			require.NoError(t, r.p.do(r.ctx, func(context.Context) error { gain = r.p.gain; return nil }))
			assert.Equal(t, -4.0, gain)
		})
	})
	t.Run("across a restart in mid-glide", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newGlideRig(t, 20*time.Millisecond)
			r.play(t, "a")
			r.res.measured(t, "a", -4)
			r.waitSets(t, 2)
			require.NoError(t, r.p.do(r.ctx, func(context.Context) error { return r.p.proc.signal(os.Kill) }))
			require.Eventually(t, func() bool { return len(r.loads("/a")) == 2 }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, []*float64{new(-10.0), new(-4.0)}, r.loads("/a"))
			r.settled(t)
		})
	})
}

// mpv can move on to the next file before its event is read, so a step of the
// old track's glide may land on the new one: its own gain is written again.
func TestReplayGainOnTheOpenFile(t *testing.T) {
	t.Run("switched on mid-track starts at the estimate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newGlideRig(t, time.Millisecond)
			o := DefaultOptions()
			o.ReplayGain = "no"
			require.NoError(t, r.p.Configure(r.ctx, o))
			r.play(t, "a")
			assert.Equal(t, []*float64{nil}, r.loads("/a"))
			require.NoError(t, r.p.Configure(r.ctx, DefaultOptions()))
			assert.Equal(t, []float64{-10}, r.sets())
			r.res.measured(t, "a", -9.8)
			r.settled(t)
			assert.InDelta(t, -9.8, r.sets()[len(r.sets())-1], 1e-9)
		})
	})
	t.Run("a gapless change writes the new track's gain again", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newGlideRig(t, 20*time.Millisecond)
			r.play(t, "a", "b")
			require.Eventually(t, func() bool { return len(r.loads("/b")) == 1 }, testenv.Wait, 5*time.Millisecond)
			r.res.measured(t, "a", -4)
			r.waitSets(t, 2)
			require.NoError(t, r.p.do(r.ctx, func(context.Context) error { r.p.onStartFile(r.p.nextEntry); return nil }))
			r.settled(t)
			sets := r.sets()
			assert.Equal(t, -10.0, sets[len(sets)-1])
		})
	})
}
