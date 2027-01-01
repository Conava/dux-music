package engine

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// ratedOutput is a Null that notes the rate of every stream and, like a sound
// server, refuses one above maxRate.
type ratedOutput struct {
	*Null
	mu    sync.Mutex
	rates []int
}

func (o *ratedOutput) Open(f format, sink string, props map[string]string, wait, paused bool) (Stream, error) {
	if !f.valid() {
		return nil, errUnsupportedFm
	}
	o.mu.Lock()
	o.rates = append(o.rates, f.rate)
	o.mu.Unlock()
	return o.Null.Open(f, sink, props, wait, paused)
}

func (o *ratedOutput) opened() []int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]int(nil), o.rates...)
}

// A file plays through at every speed: the server gets the file's rate times
// the speed, and a rate it would refuse is thinned out first.
func TestPlayingAtASpeed(t *testing.T) {
	for _, tt := range []struct {
		name          string
		rate          int
		speed         float64
		wantRate      int
		wantFramesOut int
	}{
		{"half", 8000, 0.5, 4000, 8000},
		{"double", 8000, 2, 16000, 8000},
		{"double at the server's limit", 192000, 2, 384000, 192000},
		{"double above it", 352800, 2, 352800, 176400},
		{"one and a half above it", 384000, 1.5, 288000, 192000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.wav")
			writeWAV(t, path, tt.rate, 1, 1, 0.5)
			out := &ratedOutput{Null: NewNull(true)}
			c := newClientOn(t, out)
			require.Equal(t, "success", c.cmd("set_property", "speed", tt.speed))
			require.Equal(t, "success", c.cmd("loadfile", path, "replace"))
			// Timed from the loaded file: opening the first one in a process is slow.
			c.waitFor(func(e map[string]any) bool { return e["event"] == "file-loaded" })
			start := time.Now()
			end := c.waitFor(ended(1))
			assert.Equal(t, "eof", end["reason"], "%v", end["file_error"])
			assert.InDelta(t, 1/tt.speed, time.Since(start).Seconds(), 0.3)
			assert.Equal(t, []int{tt.wantRate}, out.opened())
			frames, _ := out.Frames()
			require.Len(t, frames, tt.wantFramesOut)
			assert.InDelta(t, 0.5, frames[len(frames)-1], 0.01)
		})
	}
}

// A new speed reopens the stream where it was heard, playing or paused, and
// the position stays in the file's own seconds.
func TestTheSpeedChangesWhilePlaying(t *testing.T) {
	s := testenv.NewSteps(t)
	path := filepath.Join(t.TempDir(), "long.wav")
	writeWAV(t, path, 8000, 1, 20, 0.5)
	out := &ratedOutput{Null: NewNull(false)}
	c := newClientOn(t, out)
	ok := func(args ...any) { require.Equal(s, "success", c.cmd(args...), "%v", args) }
	pos := func() float64 {
		v, _ := c.prop("time-pos").(float64)
		return v
	}
	reaches := func(at float64) {
		require.Eventually(s, func() bool { return pos() >= at }, testenv.Wait, 5*time.Millisecond)
	}
	// advance is how far the position moves per second.
	advance := func() float64 {
		from, start := pos(), time.Now()
		time.Sleep(time.Second)
		return (pos() - from) / time.Since(start).Seconds()
	}

	s.Step("speeding up keeps the position")
	ok("loadfile", path, "replace")
	reaches(0.5)
	before := pos()
	ok("set_property", "speed", 2)
	require.Eventually(s, func() bool { return len(out.opened()) == 2 }, testenv.Wait, 5*time.Millisecond)
	assert.InDelta(s, before, pos(), 0.5)
	assert.InDelta(s, 2, advance(), 0.5)

	s.Step("a change while paused stays put")
	ok("set_property", "pause", true)
	time.Sleep(100 * time.Millisecond)
	before = pos()
	ok("set_property", "speed", 0.5)
	time.Sleep(300 * time.Millisecond)
	assert.InDelta(s, before, pos(), 0.1)
	ok("set_property", "pause", false)
	assert.InDelta(s, 0.5, advance(), 0.3)
	assert.Equal(s, []int{8000, 16000, 4000}, out.opened())

	s.Step("a seek and the end of a track hold at that speed")
	ok("set_property", "speed", 2)
	ok("seek", 15, "absolute")
	reaches(15.5)
	assert.Less(s, pos(), 17.0)
	ok("set_property", "file-local-options/end", 18)
	c.waitFor(ended(1))
	assert.Equal(s, []string{"start 1", "end 1 eof"}, c.files())
}

// Gapless and looping go on in one stream at another speed too.
func TestGaplessAndLoopAtASpeed(t *testing.T) {
	s := testenv.NewSteps(t)
	path := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, path, 8000, 1, 1, 0.5)
	out := &ratedOutput{Null: NewNull(true)}
	c := newClientOn(t, out)
	ok := func(args ...any) { require.Equal(s, "success", c.cmd(args...), "%v", args) }

	s.Step("two files join")
	ok("set_property", "speed", 2)
	ok("loadfile", path, "replace")
	ok("loadfile", path, "append")
	c.waitFor(ended(2))
	frames, _ := out.Frames()
	assert.Len(s, frames, 16000)
	assert.Equal(s, []int{16000}, out.opened())

	s.Step("a looped file goes round")
	ok("set_property", "loop-file", "inf")
	ok("loadfile", path, "replace")
	require.Eventually(s, func() bool {
		frames, _ := out.Frames()
		return len(frames) > 16000+2*8000
	}, testenv.Wait, 10*time.Millisecond)
	assert.Equal(s, []int{16000, 16000}, out.opened())
}

// Thinning averages neighbouring frames and keeps the channels apart.
func TestAThinnedStreamKeepsItsChannels(t *testing.T) {
	out := NewNull(true)
	st, err := openAt(out, format{rate: maxRate, channels: 2}, 2, "", nil, false)
	require.NoError(t, err)
	n, err := st.Write(t.Context(), []float32{0.125, -0.5, 0.375, -0.25, 0.5, -1, 0.75, -0.75, 1, -1})
	require.NoError(t, err)
	assert.Equal(t, 8, n, "a frame without its pair waits")
	frames, _ := out.Frames()
	assert.Equal(t, []float32{0.25, -0.375, 0.625, -0.875}, frames)
	written, _, err := st.Position()
	require.NoError(t, err)
	assert.EqualValues(t, 4, written, "counted in the frames given")
}
