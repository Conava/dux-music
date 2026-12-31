package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/cmplx"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// an AutoEQ parametric correction as it comes, shelves and narrow peaks
var headphones = settings.Correction{Preamp: -6.1, Filters: []settings.Filter{
	{Type: settings.LowShelf, Freq: 105, Gain: 6.3, Q: 0.7},
	{Type: settings.Peak, Freq: 123, Gain: -2.6, Q: 0.66},
	{Type: settings.Peak, Freq: 1845, Gain: 3.6, Q: 1.57},
	{Type: settings.Peak, Freq: 3170, Gain: -3.1, Q: 2.71},
	{Type: settings.Peak, Freq: 5570, Gain: 5.4, Q: 4.2},
	{Type: settings.HighShelf, Freq: 10000, Gain: -2.9, Q: 0.7},
	{Type: settings.Peak, Freq: 8700, Gain: 4.8, Q: 10},
}}

// measure runs the difference equations PipeWire runs over an impulse and
// returns the loudest frequency of what comes out, in dB, the multiplier
// ahead of them included.
func measure(s settings.Sound, rate float64) float64 {
	signal := make([]float64, 1<<13)
	signal[0] = preamp(s)
	filters := []settings.Filter{}
	if s.Correction != nil {
		filters = append(filters, s.Correction.Filters...)
	}
	for i, g := range s.Bands {
		filters = append(filters, settings.Filter{Type: settings.Peak, Freq: float64(settings.EQBands[i]), Gain: g, Q: eqQ})
	}
	for _, f := range filters {
		c := coefficients(f, rate)
		var x1, x2 float64
		for i, x := range signal {
			y := c.b0*x + x1
			x1 = c.b1*x - c.a1*y + x2
			x2 = c.b2*x - c.a2*y
			signal[i] = y
		}
	}
	loudest := 0.0
	for f := 10.0; f < rate/2; f *= 1.003 {
		turn := cmplx.Exp(complex(0, -2*math.Pi*f/rate))
		sum, z := complex(0, 0), complex(1, 0)
		for _, v := range signal {
			sum += complex(v, 0) * z
			z *= turn
		}
		loudest = max(loudest, cmplx.Abs(sum))
	}
	return 20 * math.Log10(loudest)
}

func TestNoSoundGetsLouderThanTheSource(t *testing.T) {
	for name, s := range map[string]settings.Sound{
		"flat":                        {},
		"one boosted band":            {Bands: [10]float64{0, 0, 0, 0, 0, 6}},
		"neighbours that add up":      {Bands: settings.Presets["bass"]},
		"every band at the top":       {Bands: [10]float64{12, 12, 12, 12, 12, 12, 12, 12, 12, 12}},
		"a correction":                {Correction: &headphones},
		"a correction and bass boost": {Correction: &headphones, Bands: settings.Presets["bass"]},
		"a file that asks for more volume": {Correction: &settings.Correction{Preamp: 20, Filters: []settings.Filter{
			{Type: settings.Peak, Freq: 1000, Gain: 1, Q: 1}}}},
		"a shelf that overshoots": {Correction: &settings.Correction{Filters: []settings.Filter{
			{Type: settings.LowShelf, Freq: 200, Gain: 12, Q: 10}}}},
		"filters stacked on one spot": {Correction: &settings.Correction{Filters: []settings.Filter{
			{Type: settings.Peak, Freq: 997, Gain: 20, Q: 10}, {Type: settings.Peak, Freq: 997, Gain: 20, Q: 10}}}},
	} {
		for _, rate := range []float64{44100, 48000} {
			assert.LessOrEqual(t, measure(s, rate), 0.05, "%s at %v", name, rate)
		}
	}
}

func TestTheCutIsNoLargerThanNeeded(t *testing.T) {
	assert.InDelta(t, 1, preamp(settings.Sound{}), 1e-9)
	assert.InDelta(t, 1, preamp(settings.Sound{Bands: [10]float64{-6, -6}}), 1e-9, "cuts need no headroom")
	assert.InDelta(t, -6, 20*math.Log10(preamp(settings.Sound{Bands: [10]float64{0, 0, 0, 0, 0, 6}})), 0.05)
	assert.Greater(t, measure(settings.Sound{Bands: settings.Presets["bass"]}, 48000), -0.05)
	// a file's own preamp is kept when it asks for more headroom
	assert.InDelta(t, -6.1, 20*math.Log10(preamp(settings.Sound{Correction: &settings.Correction{Preamp: -6.1,
		Filters: []settings.Filter{{Type: settings.Peak, Freq: 1000, Gain: 2, Q: 1}}}})), 1e-9)
}

// The chain carries the correction ahead of the bands in both copies, and one
// change stays within a line pw-cli takes.
func TestTheChainWithACorrection(t *testing.T) {
	conf := eqConf("spk", false, tuningOf(settings.Sound{Correction: &headphones}))
	for _, c := range eqChains {
		for _, want := range []string{
			fmt.Sprintf(`label = bq_lowshelf name = %sc0 control = { "Freq" = 105.0000 "Q" = 0.7000 "Gain" = 6.3000 }`, c),
			fmt.Sprintf(`label = bq_highshelf name = %sc5`, c),
			fmt.Sprintf(`{ output = "%spre:Out" input = "%sc0:In" }`, c, c),
			fmt.Sprintf(`{ output = "%sc6:Out" input = "%s0:In" }`, c, c),
		} {
			assert.Contains(t, conf, want)
		}
	}
	full := settings.Correction{Filters: make([]settings.Filter, settings.MaxFilters)}
	for i := range full.Filters {
		full.Filters[i] = settings.Filter{Type: settings.Peak, Freq: 22000, Gain: -30, Q: 10}
	}
	bands := [10]float64{-12, -12, -12, -12, -12, -12, -12, -12, -12, -12}
	params := chainParams(1, tuningOf(settings.Sound{Bands: bands, Correction: &full}))
	assert.Contains(t, params, `"bc31:Freq" 22000.0000 "bc31:Q" 10.0000 "bc31:Gain" -30.0000`)
	assert.Less(t, len(params), 4000)
}

// sinks fakes PipeWire well enough for the equalizer to start; what it would
// play is read from the chain's config. started counts the chains. A node shows
// once its chain's process runs, so a chain that is up has been counted.
func sinks(t *testing.T) (run string, started func() int) {
	sleep, err := exec.LookPath("sleep")
	require.NoError(t, err)
	bin := t.TempDir()
	log := filepath.Join(bin, "started")
	run = t.TempDir()
	for name, script := range map[string]string{
		"pipewire": "#!/bin/sh\necho >>" + log + "\necho $$ >\"$2.up\"\nexec " + sleep + " 600\n",
		"pw-play":  "#!/bin/sh\nexit 1\n",
		"pw-cli": "#!/bin/sh\nif [ \"$1\" = info ]; then\n" +
			"conf=eq; [ \"$2\" = " + combineNode + " ] && conf=multi\n" +
			"read -r pid 2>/dev/null <" + run + "/$conf.conf.up && kill -0 \"$pid\" 2>/dev/null && echo 'id: 7'\n" +
			"exit 0; fi\n" +
			"echo \">> remote 0 is named 'pipewire-0'\"\nwhile read -r l; do :; done\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700))
	}
	t.Setenv("PATH", bin)
	return run, func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "\n")
	}
}

type heard struct {
	sink       string
	band       float64
	correction int
}

func TestEachOutputKeepsItsSound(t *testing.T) {
	dir, started := sinks(t)
	st := testenv.NewSteps(t)
	const headset, back = "bluez_output.AA_BB_CC_DD_EE_FF.1", "bluez_output.AA_BB_CC_DD_EE_FF.2"
	sound := func(band float64) settings.Sound { return settings.Sound{Preset: "custom", Bands: [10]float64{band}} }
	eq := settings.Equalizer{Enabled: true, Sound: sound(1), Outputs: map[string]settings.Sound{}}
	p := &fakePlayer{}
	var published State
	states := make(chan State, 100)
	s := New(p, t.TempDir(), dir, eq, fakeCast{}, func(st State) { states <- st })
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { s.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })

	list := func(names ...string) {
		var ds []string
		for _, n := range names {
			ds = append(ds, `{"name":"pipewire/`+n+`","description":"`+n+` name"}`)
		}
		s.OnDeviceList(json.RawMessage("[" + strings.Join(ds, ",") + "]"))
	}
	target := regexp.MustCompile(`target\.object = "([^"]+)"`)
	band := regexp.MustCompile(`name = a0 control = \{ "Freq" = 31\.0 "Q" = [\d.]+ "Gain" = ([-\d.]+)`)
	now := func() heard {
		data, err := os.ReadFile(filepath.Join(dir, "eq.conf"))
		if err != nil {
			return heard{}
		}
		var h heard
		if m := target.FindStringSubmatch(string(data)); m != nil {
			h.sink = m[1]
		}
		if m := band.FindStringSubmatch(string(data)); m != nil {
			h.band, _ = strconv.ParseFloat(m[1], 64)
		}
		h.correction = len(regexp.MustCompile(`name = ac\d+ `).FindAllString(string(data), -1))
		return h
	}
	hears := func(want heard) {
		st.Helper()
		assert.Eventually(st, func() bool { return now() == want }, testenv.Wait, 5*time.Millisecond, "want %v", want)
		assert.Equal(st, want, now())
	}
	on := func(key, name string) {
		st.Helper()
		testenv.Poll(func() bool {
			for len(states) > 0 {
				published = <-states
			}
			return published.EQOutput == key && published.EQOutputName == name
		})
		assert.Equal(st, []string{key, name}, []string{published.EQOutput, published.EQOutputName})
	}

	st.Step("one sound for every output")
	list("speaker", headset)
	require.NoError(st, s.Select(ctx, []string{"speaker"}))
	hears(heard{sink: "speaker", band: 1})
	on("speaker", "speaker name")

	st.Step("with preset per output, each output has its own and the rest the shared one")
	eq.PerOutput = true
	withCorrection := sound(3)
	withCorrection.Correction = &headphones
	eq.Outputs = map[string]settings.Sound{"bluez:AA_BB_CC_DD_EE_FF": withCorrection, "multi": sound(5), "hdmi": sound(4)}
	s.OnEqualizer(eq)
	hears(heard{sink: "speaker", band: 1})
	require.NoError(st, s.Select(ctx, []string{headset}))
	hears(heard{sink: headset, band: 3, correction: 7})
	on("bluez:AA_BB_CC_DD_EE_FF", headset+" name")

	st.Step("removing the correction takes a new chain, other values don't")
	chains := started()
	eq.Outputs = map[string]settings.Sound{"bluez:AA_BB_CC_DD_EE_FF": sound(3), "multi": sound(5), "hdmi": sound(4)}
	s.OnEqualizer(eq)
	hears(heard{sink: headset, band: 3})
	assert.Eventually(st, func() bool { return started() == chains+1 }, testenv.Wait, 5*time.Millisecond)
	eq.Outputs = map[string]settings.Sound{"bluez:AA_BB_CC_DD_EE_FF": sound(2), "multi": sound(5), "hdmi": sound(4)}
	s.OnEqualizer(eq)
	hears(heard{sink: headset, band: 2})
	assert.Equal(st, chains+1, started())
	eq.Outputs = map[string]settings.Sound{"bluez:AA_BB_CC_DD_EE_FF": sound(3), "multi": sound(5), "hdmi": sound(4)}
	s.OnEqualizer(eq)
	hears(heard{sink: headset, band: 3})

	st.Step("a headset back under another profile keeps its sound")
	list("speaker")
	list("speaker", back)
	hears(heard{sink: back, band: 3})

	st.Step("several outputs share one sound")
	require.NoError(st, s.Select(ctx, []string{"speaker", back}))
	hears(heard{sink: combineNode, band: 5})
	on(multiKey, "")

	st.Step("the system default takes the sound of the sink it stands for, also when that changes")
	s.defaults.set("speaker")
	require.NoError(st, s.Select(ctx, []string{Default}))
	hears(heard{band: 1})
	s.defaults.set("hdmi")
	hears(heard{band: 4})
	on("hdmi", "")
	s.defaults.set("speaker")
	hears(heard{band: 1})

	st.Step("while casting, a change leaves the local chain on the local sound")
	require.NoError(st, s.Select(ctx, []string{back}))
	hears(heard{sink: back, band: 3})
	require.NoError(st, s.Select(ctx, []string{"cast:tv"}))
	eq.Sound = sound(6)
	s.OnEqualizer(eq)
	require.Eventually(st, func() bool { return len(s.eqCh) == 0 }, testenv.Wait, time.Millisecond)
	// the loop is done with the change once it takes another operation
	require.NoError(st, s.do(ctx, func(context.Context) error { return nil }))
	assert.Equal(st, heard{sink: back, band: 3}, now())
	eq.Sound = sound(1)
	s.OnEqualizer(eq)

	st.Step("a chosen output that is gone takes the sound of the one playback falls back to")
	require.NoError(st, s.Select(ctx, []string{back}))
	require.NoError(st, s.SetPauseOnDisconnect(ctx, false))
	hears(heard{sink: back, band: 3})
	list("speaker")
	hears(heard{sink: back, band: 1})
	on("speaker", "speaker name")
	s.defaults.set("hdmi")
	hears(heard{sink: back, band: 4})
	s.defaults.set("speaker")
	hears(heard{sink: back, band: 1})
	list("speaker", back)
	hears(heard{sink: back, band: 3})

	st.Step("and keeps its own while playback waits for it")
	require.NoError(st, s.SetPauseOnDisconnect(ctx, true))
	list("speaker")
	on("bluez:AA_BB_CC_DD_EE_FF", back+" name")
	hears(heard{sink: back, band: 3})

	st.Step("turned off, nothing is in the path")
	eq.Enabled = false
	s.OnEqualizer(eq)
	require.Eventually(st, func() bool { return p.last() == "pipewire/"+back }, testenv.Wait, 5*time.Millisecond)
}
