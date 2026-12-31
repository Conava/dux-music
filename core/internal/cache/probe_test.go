package cache

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Server tracks without ReplayGain values that aren't cached: the first play
// has no gain, and a probe of the stream's start gives each its gain for the
// rest of the track and later plays. A probe of a track the prefetch downloads
// waits for it instead of fetching the track a second time.
func TestProbesGiveUncachedServerTracksTheirGain(t *testing.T) {
	meter := loudness.Find(false)
	if !meter.Available() {
		t.Skip("ffmpeg not installed")
	}
	s := testenv.NewSteps(t)
	e, ctx := pf(t)
	e.c.cfg.Meter = meter
	dir := t.TempDir()
	audio := map[string]string{}
	for id, vol := range map[string]string{"loud": "18dB", "quiet": "6dB", "b": "12dB", "c": "12dB"} {
		audio[id] = filepath.Join(dir, id+".flac")
		gen := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "sine=f=440:r=8000:d=20",
			"-af", "volume="+vol, audio[id])
		require.NoError(s, gen.Run())
	}
	e.cat.set(func(c *catalog) {
		c.audio = audio
		c.hold["b"] = make(chan struct{})
		c.broken["c"] = 1
	})
	e.c.SetPrefetch(ctx, false)

	s.Step("a later play has the probed gain, the quiet track raised by what it lacks")
	gains := map[string]float64{}
	for _, id := range []string{"loud", "quiet"} {
		ref := e.ref(id)
		st, err := e.m.Stream(ctx, ref)
		require.NoError(s, err)
		assert.Nil(s, st.GainDB, "nothing is known before the probe")
		done := make(chan float64, 1)
		e.m.Probe(ctx, ref, func(g float64) { done <- g })
		select {
		case <-done:
		case <-time.After(testenv.Wait):
			s.Fatal("the probe did not finish")
		}
		st, err = e.m.Stream(ctx, ref)
		require.NoError(s, err)
		require.NotNil(s, st.GainDB)
		gains[id] = *st.GainDB
	}
	assert.InDelta(s, 12, gains["quiet"]-gains["loud"], 1)

	s.Step("a copy from before silence was skipped is measured once that is wanted")
	late := filepath.Join(dir, "late.flac")
	require.NoError(s, exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
		"sine=f=440:r=8000:d=5", "-af", "adelay=2000", late).Run())
	e.cat.set(func(c *catalog) { c.audio["late"] = late })
	copied := func(id string) float64 {
		st, ok := e.c.Cached(ctx, e.ref(id))
		require.True(s, ok)
		return st.Silence.Start
	}
	e.limitTo(1 << 30)
	// One with ReplayGain values is only measured for its silence; "junk" is no audio.
	gain := -3.0
	for _, id := range []string{"late", "junk"} {
		tr := e.song(id)
		tr.ReplayGain = &source.ReplayGain{Track: &gain}
		require.NoError(s, e.c.fetch(ctx, job{track: tr}))
	}
	meter.SetWanted(true, false)
	e.c.Start()
	assert.Zero(s, copied("late"))
	meter.SetWanted(true, true)
	require.Eventually(s, func() bool { return copied("late") > 1 }, testenv.Wait, 10*time.Millisecond)
	assert.InDelta(s, 2, copied("late"), 0.2)
	require.Eventually(s, func() bool {
		var n int
		require.NoError(s, e.c.db.QueryRow("SELECT count(*) FROM entries WHERE silence_start IS NULL").Scan(&n))
		return n == 0
	}, testenv.Wait, 10*time.Millisecond, "a file that can't be measured isn't tried again")

	s.Step("a probe during the download waits for it")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "b"))
	require.Eventually(s, func() bool { return e.hits("b") == 1 }, testenv.Wait, 5*time.Millisecond)
	got := make(chan float64, 1)
	go func() {
		g, err := e.c.Probe(ctx, source.Ref{Library: e.lib, ID: "b"})
		assert.NoError(s, err)
		got <- g
	}()
	time.Sleep(50 * time.Millisecond)
	e.cat.set(func(c *catalog) { close(c.hold["b"]) })
	select {
	case <-got:
	case <-ctx.Done():
		s.Fatal("the probe did not finish")
	}
	assert.Equal(s, 1, e.hits("b"))

	s.Step("after a failed download the probe fetches the track itself")
	e.at(ctx, player.StatePlaying, 0, queueOf(e.lib, player.RepeatOff, "a", "c"))
	require.Eventually(s, func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		b := e.c.pre.buf[source.Ref{Library: e.lib, ID: "c"}]
		return b != nil && b.failed
	}, testenv.Wait, 5*time.Millisecond)
	_, err := e.c.Probe(ctx, source.Ref{Library: e.lib, ID: "c"})
	require.NoError(s, err)
	assert.Equal(s, 2, e.hits("c"))
}
