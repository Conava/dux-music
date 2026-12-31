package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// The combine must create streams only for our output filters. A rule that
// also matched its own streams fed back until the child ran out of fds.
func TestCombineRuleMatchesOnlyOutputFilters(t *testing.T) {
	m := regexp.MustCompile(`matches = \[ \{ media\.class = "Audio/Sink/Internal" node\.name = "~(.*)" \} \]`).FindStringSubmatch(combineConf)
	require.NotNil(t, m, "the rule must constrain the media class and the node name")
	re := regexp.MustCompile(strings.ReplaceAll(m[1], `\\`, `\`))
	for name, want := range map[string]bool{
		outPrefix + token("alsa_output.pci-0000_0e_00.4.iec958-stereo"): true,
		outPrefix + token("bluez_output.AA_BB.1"):                       true,
		outPrefix + token("x") + ".play":                                false,
		"output.dmusic_multi_" + outPrefix + token("x"):                 false,
		combineNode:      false,
		eqNode:           false,
		eqNode + ".play": false,
	} {
		assert.Equal(t, want, re.MatchString(name), name)
	}
}

func TestLocalDevices(t *testing.T) {
	raw := json.RawMessage(`[
		{"name":"auto","description":"Autoselect device"},
		{"name":"pipewire","description":"Default (pipewire)"},
		{"name":"pipewire/alsa_output.usb-Elgato_Wave_3.analog-stereo","description":"Elgato Wave 3"},
		{"name":"pipewire/alsa_output.pci-0000_0c_00.1.hdmi-stereo","description":"Navi 31 HDMI/DP Audio"},
		{"name":"pipewire/bluez_output.AA_BB_CC.1","description":"WH-1000XM4"},
		{"name":"pipewire/alsa_output.pci-0000_0e_00.4.analog-stereo","description":"Headphones"},
		{"name":"pipewire/dmusic_multi","description":"Dux Music (several outputs)"},
		{"name":"pipewire/evil\"name","description":"x"},
		{"name":"pulse/alsa_output.usb-Elgato_Wave_3.analog-stereo","description":"Elgato Wave 3"},
		{"name":"alsa/sysdefault","description":"Default Audio Device"}
	]`)
	assert.Equal(t, []Device{
		{ID: "alsa_output.usb-Elgato_Wave_3.analog-stereo", Name: "Elgato Wave 3", Kind: "usb", Available: true},
		{ID: "alsa_output.pci-0000_0c_00.1.hdmi-stereo", Name: "Navi 31 HDMI/DP Audio", Kind: "hdmi", Available: true},
		{ID: "bluez_output.AA_BB_CC.1", Name: "WH-1000XM4", Kind: "bluetooth", Available: true},
		{ID: "alsa_output.pci-0000_0e_00.4.analog-stereo", Name: "Headphones", Kind: "headset", Available: true},
	}, localDevices(raw))
}

type fakePlayer struct {
	mu      sync.Mutex
	outputs []string
	env     []string
	pauses  int
	builtin bool
	asked   int
	err     error
}

// fail makes every change of output fail from now on.
func (f *fakePlayer) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

const speakerList = `[{"name":"pipewire/speaker","description":"Speaker"}]`

func (f *fakePlayer) AudioDevices(context.Context) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return json.RawMessage(speakerList), nil
}

func (f *fakePlayer) SetAudioOutput(_ context.Context, device string, env []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outputs, f.env = append(f.outputs, device), env
	return f.err
}

func (f *fakePlayer) Builtin() bool { return f.builtin }

func (f *fakePlayer) PauseDisconnected(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pauses++
	return nil
}

func (f *fakePlayer) paused() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pauses
}

func (f *fakePlayer) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.outputs) == 0 {
		return ""
	}
	return f.outputs[len(f.outputs)-1]
}

func run(t testing.TB, dir string) (*Service, *fakePlayer) {
	p := &fakePlayer{}
	s := New(p, dir, t.TempDir(), settings.Equalizer{}, fakeCast{new(atomic.Bool)}, func(State) {})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Run(ctx)
	// Run publishes the first state only after the output is set.
	require.Eventually(t, func() bool { return p.last() != "" && len(s.State().Devices) > 0 }, testenv.Wait, 5*time.Millisecond)
	s.List(ctx)
	return s, p
}

// Asking for the outputs starts mpv, so a daemon start doesn't: the first list
// does, unless playback reported them before.
func TestOutputsAreAskedForWhenFirstListed(t *testing.T) {
	for _, played := range []bool{false, true} {
		p := &fakePlayer{}
		s := New(p, t.TempDir(), t.TempDir(), settings.Equalizer{}, fakeCast{}, func(State) {})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go s.Run(ctx)
		require.Eventually(t, func() bool { return p.last() != "" }, testenv.Wait, 5*time.Millisecond)
		asked := func() int {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.asked
		}
		require.Zero(t, asked(), "at start")

		isSpeaker := func(d Device) bool { return d.ID == "speaker" }
		if played {
			s.OnDeviceList(json.RawMessage(speakerList))
			require.Eventually(t, func() bool { return slices.ContainsFunc(s.State().Devices, isSpeaker) }, testenv.Wait, 5*time.Millisecond)
		}
		assert.True(t, slices.ContainsFunc(s.List(ctx).Devices, isSpeaker), "played %t", played)
		s.List(ctx)
		assert.Equal(t, map[bool]int{false: 1, true: 0}[played], asked(), "played %t", played)
	}
}

// An old file's saved choice and reset switch are ignored: every start plays
// on the system default, and the next save drops both keys but keeps the ones
// a newer version wrote.
func TestStartsOnDefaultOutput(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, fileName),
		[]byte(`{"selected":["bluez_output.AA_BB_CC_DD_EE_FF.1"],"resetOnStart":false,"delays":{"speaker":40},"futureKey":{"a":1}}`), 0o600))
	s, p := run(t, dir)
	assert.Equal(t, "auto", p.last())
	assert.Equal(t, []string{Default}, s.State().Selected)

	require.NoError(t, s.Select(context.Background(), []string{"speaker"}))
	require.NoError(t, s.SetDelay(context.Background(), "speaker", 50))
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	require.NoError(t, err)
	var onDisk map[string]any
	require.NoError(t, json.Unmarshal(data, &onDisk))
	assert.Equal(t, map[string]any{
		"pauseOnDisconnect": true,
		"delays":            map[string]any{"speaker": 50.0},
		"onDisconnect":      map[string]any{},
		"futureKey":         map[string]any{"a": 1.0},
	}, onDisk)

	_, p = run(t, dir)
	assert.Equal(t, "auto", p.last(), "a choice made in an earlier session isn't restored")

	// A file from before the global choice pauses, whatever per-device mode
	// it kept; a damaged one falls back to the defaults.
	for _, file := range []string{`{"selected":["speaker"],"onDisconnect":{"speaker":"continue"}}`, `{"pauseOnDisconnect":`} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fileName), []byte(file), 0o600))
		s, p = run(t, dir)
		require.NoError(t, s.Select(context.Background(), []string{"speaker"}))
		assert.True(t, s.State().PauseOnDisconnect, file)
		assert.NotNil(t, p.env, "mpv waits for the output")
	}
}

func TestBuiltinPlayerSkipsInternalSinks(t *testing.T) {
	p := &fakePlayer{builtin: true}
	s := New(p, t.TempDir(), t.TempDir(), settings.Equalizer{Enabled: true}, fakeCast{}, func(State) {})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Run(ctx)
	require.Eventually(t, func() bool { return p.last() != "" }, testenv.Wait, 5*time.Millisecond)

	assert.Equal(t, "auto", p.last())
	require.Eventually(t, func() bool { return s.State().Equalizer == "needsMpv" }, testenv.Wait, 5*time.Millisecond)
	assert.ErrorIs(t, s.Select(ctx, []string{"speaker", "headset"}), errNeedsMPV)
}

func TestDefaultSinkLine(t *testing.T) {
	for line, want := range map[string]string{
		`update: id:0 key:'default.audio.sink' value:'{"name":"alsa_output.usb"}' type:'Spa:String:JSON'`:               "alsa_output.usb",
		`update: id:0 key:'default.configured.audio.sink' value:'{ "name": "alsa_output.usb" }' type:'Spa:String:JSON'`: "",
		`update: id:0 key:'default.audio.source' value:'{"name":"alsa_input"}' type:'Spa:String:JSON'`:                  "",
		`Found "default" metadata 39`: "",
	} {
		assert.Equal(t, want, defaultSinkIn(line), line)
	}
}

func TestDeviceKey(t *testing.T) {
	for node, want := range map[string]string{
		"bluez_output.AA_BB_CC_DD_EE_FF.1":         "bluez:AA_BB_CC_DD_EE_FF",
		"bluez_output.aa_bb_cc_dd_ee_ff.a2dp-sink": "bluez:AA_BB_CC_DD_EE_FF",
		"bluez_output.AA_BB_CC_DD_EE_FF":           "bluez:AA_BB_CC_DD_EE_FF",
		"alsa_output.pci-0000_0e_00.4.iec958":      "alsa_output.pci-0000_0e_00.4.iec958",
	} {
		assert.Equal(t, want, deviceKey(node), node)
	}
}

// A Bluetooth speaker's delay comes back with it, whatever profile suffix
// its node has next time, and across restarts.
func TestDelayFollowsBluetoothDevice(t *testing.T) {
	dir := t.TempDir()
	s, _ := run(t, dir)
	require.NoError(t, s.SetDelay(context.Background(), "bluez_output.AA_BB_CC_DD_EE_FF.1", 120))
	s, _ = run(t, dir)
	assert.Equal(t, map[string]int{"bluez_output.AA_BB_CC_DD_EE_FF.2": 120, "speaker": 0},
		s.prefs.delays([]string{"bluez_output.AA_BB_CC_DD_EE_FF.2", "speaker"}))
}

type fakeCast struct{ casting *atomic.Bool }

func (fakeCast) Devices() []Device {
	return []Device{{ID: "cast:tv", Name: "TV", Kind: "cast", Available: true}}
}
func (fakeCast) Select(context.Context, string) error { return nil }
func (c fakeCast) Casting() bool                      { return c.casting != nil && c.casting.Load() }

// The equalizer's stream follows the default output unless it has a target,
// and waits for a vanished target only when asked to.
func TestEQConfTarget(t *testing.T) {
	for _, tc := range []struct {
		sink       string
		wait       bool
		want, deny []string
	}{
		{sink: "", want: []string{"state.restore-target = false"}, deny: []string{"target.object", "dont-fallback", "dont-move"}},
		{sink: "spk", want: []string{`target.object = "spk"`}, deny: []string{"dont-fallback"}},
		{sink: combineNode, wait: true, want: []string{`target.object = "dmusic_multi"`, "node.dont-fallback = true node.linger = true"}},
	} {
		play := eqConf(tc.sink, tc.wait, tuning{pre: 1})
		play = play[strings.Index(play, "playback.props"):]
		for _, w := range tc.want {
			assert.Contains(t, play, w, tc.sink)
		}
		for _, d := range tc.deny {
			assert.NotContains(t, play, d, tc.sink)
		}
	}
}

// Without PipeWire's tools there is one output at a time, and an equalizer
// that is on says why it isn't in the path, as does a cast.
func TestWithoutPipeWireTools(t *testing.T) {
	p := &fakePlayer{}
	s := New(p, t.TempDir(), t.TempDir(), settings.Equalizer{Enabled: true}, fakeCast{}, func(State) {})
	s.canMulti = false
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Run(ctx)
	require.Eventually(t, func() bool { return s.State().Equalizer == "unavailable" }, testenv.Wait, 5*time.Millisecond)
	assert.Equal(t, []Reason{eqNoPipeWire}, s.State().Errors, "the UI shows why")
	assert.Equal(t, "auto", p.last(), "without PipeWire mpv plays straight to the output")
	assert.ErrorIs(t, s.Select(ctx, []string{"speaker", "headset"}), errNoPipeWire)
	require.NoError(t, s.Select(ctx, []string{"cast:tv"}))
	assert.Equal(t, "casting", s.State().Equalizer)
	s.OnEqualizer(settings.Equalizer{})
	require.Eventually(t, func() bool { return s.State().Equalizer == "off" }, testenv.Wait, 5*time.Millisecond)
}

// With PipeWire's tools installed but no PipeWire running, an equalizer
// that is on says so at once, and the error goes once it is off.
func TestEQWithoutPipeWireServer(t *testing.T) {
	bin := t.TempDir()
	for name, script := range map[string]string{
		"pw-cli":   "#!/bin/sh\necho 'Error: \"failed to connect: Host is down\"'\nexit 255\n",
		"pipewire": "#!/bin/sh\nexit 1\n",
		"pw-play":  "#!/bin/sh\nexit 1\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700))
	}
	t.Setenv("PATH", bin)
	s, _ := run(t, t.TempDir())
	require.True(t, s.canMulti)
	s.OnEqualizer(settings.Equalizer{Enabled: true})
	require.Eventually(t, func() bool { return s.State().Equalizer == "unavailable" }, testenv.Wait, 5*time.Millisecond)
	assert.Equal(t, []Reason{eqNoServer}, s.State().Errors)
	s.OnEqualizer(settings.Equalizer{})
	require.Eventually(t, func() bool { return s.State().Equalizer == "off" }, testenv.Wait, 5*time.Millisecond)
	assert.Empty(t, s.State().Error)
}

// One change runs one pw-cli: the bands, then every crossfade step, in
// order. A bands line that pw-cli ran before it knew the node goes again;
// its connect-time errors don't count.
func TestEQApplyOneProcess(t *testing.T) {
	for _, failFirst := range []bool{false, true} {
		bin := t.TempDir()
		logFile := filepath.Join(bin, "log")
		script := strings.NewReplacer("LOG", logFile, "FAIL", strconv.FormatBool(failFirst)).Replace(`#!/bin/sh
echo "start $*" >> "LOG"
if [ "$1" = info ]; then echo "id: 42"; exit 0; fi
echo 'Error: "unsupported type PipeWire:Interface:SecurityContext"'
echo ">> remote 0 is named 'pipewire-0'"
fail=FAIL
while read -r l; do
  echo "$l" >> "LOG"
  if [ "$fail" = true ]; then echo "Error: \"set-param: unknown global '42'\""; fail=false; fi
done
`)
		require.NoError(t, os.WriteFile(filepath.Join(bin, "pw-cli"), []byte(script), 0o700))
		t.Setenv("PATH", bin)

		e := &eqChild{sink: "spk", quit: make(chan struct{})}
		id := ""
		bands := chainParams(1, tune6)
		require.NoError(t, e.apply(&id, bands, fadeParams(0)), "failFirst=%v", failFirst)

		lookup, set := "start info "+eqNode, "set-param 42 Props "
		want := []string{lookup, "start ", set + bands}
		if failFirst {
			want = append(want, lookup, set+bands)
		}
		for k := 1; k <= eqFadeSteps; k++ {
			want = append(want, set+mixParams(0, k))
		}
		want = append(want, "quit")
		data, err := os.ReadFile(logFile)
		require.NoError(t, err)
		assert.Equal(t, want, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), "failFirst=%v", failFirst)
	}
}

// A crossfade that stops partway must not count as done: the next change
// still goes to copy b. Quitting stops a running change at once.
func TestEQApplyInterrupted(t *testing.T) {
	sleepBin, err := exec.LookPath("sleep")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, session string
		quit          bool
	}{
		{name: "pw-cli exits mid-fade", session: `n=0
while read -r l; do echo "$l" >> "LOG"; n=$((n+1)); [ $n -ge 4 ] && exit 0; done`},
		{name: "quit mid-fade", quit: true, session: "exec " + sleepBin + " 30"},
	} {
		bin := t.TempDir()
		logFile := filepath.Join(bin, "log")
		script := strings.ReplaceAll(`#!/bin/sh
if [ "$1" = info ]; then echo "id: 42"; exit 0; fi
echo ">> remote 0 is named 'pipewire-0'"
`+tc.session+"\n", "LOG", logFile)
		require.NoError(t, os.WriteFile(filepath.Join(bin, "pw-cli"), []byte(script), 0o700))
		t.Setenv("PATH", bin)
		e := &eqChild{sink: "spk", quit: make(chan struct{})}

		if tc.quit {
			id := ""
			returned := make(chan error, 1)
			go func() { returned <- e.apply(&id, chainParams(1, tune6), fadeParams(0)) }()
			time.Sleep(eqSettle + 3*eqStepEvery)
			close(e.quit)
			select {
			case err := <-returned:
				assert.Error(t, err)
			case <-time.After(testenv.Wait):
				t.Fatal("apply kept running after quit")
			}
			continue
		}

		want, done := make(chan tuning, 1), make(chan struct{})
		go func() {
			defer close(done)
			id := ""
			tune(want, e.quit, func(bands string, fade []string) error { return e.apply(&id, bands, fade) }, func() uint64 { return 1 })
		}()
		bandsLines := func() []string {
			data, _ := os.ReadFile(logFile)
			return regexp.MustCompile(`(?m)^set-param 42 Props \{ params = \[ "(a|b)pre`).FindAllString(string(data), -1)
		}
		want <- tune6
		require.Eventually(t, func() bool { return len(bandsLines()) == 1 }, testenv.Wait, 5*time.Millisecond)
		want <- tuneOf(2)
		require.Eventually(t, func() bool { return len(bandsLines()) == 2 }, testenv.Wait, 5*time.Millisecond)
		close(e.quit)
		<-done
		for _, l := range bandsLines() {
			assert.Contains(t, l, `"bpre`, "%s: a half-done crossfade left copy a heard", tc.name)
		}
	}
}

func TestChoosingAnOutput(t *testing.T) {
	st := testenv.NewSteps(t)
	s, p := run(st.T, t.TempDir())
	ctx := context.Background()
	selected := func(id ...string) {
		st.Helper()
		require.Eventually(st, func() bool { return slices.Equal(s.State().Selected, id) }, testenv.Wait, 5*time.Millisecond, "%v", id)
	}
	forget := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.outputs = nil
	}

	st.Step("an empty, unsafe or mixed choice is refused and changes nothing")
	for _, sel := range [][]string{nil, {`bad"name`}, {Default, "speaker"}} {
		assert.Error(st, s.Select(ctx, sel), "%v", sel)
	}
	assert.Equal(st, []string{Default}, s.State().Selected)
	assert.Equal(st, "auto", p.last())

	st.Step("a chosen output that isn't there stays listed")
	require.NoError(st, s.Select(ctx, []string{"bluez_output.gone"}))
	gone := Device{ID: "bluez_output.gone", Name: "bluez_output.gone", Kind: "bluetooth", OnDisconnect: DisconnectPause}
	assert.Eventually(st, func() bool { return slices.Contains(s.State().Devices, gone) }, testenv.Wait, 5*time.Millisecond)

	st.Step("when a cast ends, the output chosen before it plays again")
	require.NoError(st, s.Select(ctx, []string{"speaker"}))
	require.NoError(st, s.Select(ctx, []string{"cast:tv"}))
	selected("cast:tv")
	forget()
	casting := s.extra.(fakeCast).casting
	casting.Store(true)
	s.ExtraEnded() // of a cast before this one
	require.Eventually(st, func() bool { return len(s.ended) == 0 }, testenv.Wait, time.Millisecond)
	require.NoError(st, s.SetDelay(ctx, "speaker", 0))
	assert.Equal(st, []string{"cast:tv"}, s.State().Selected)
	casting.Store(false)
	s.ExtraEnded()
	selected("speaker")
	assert.Equal(st, "pipewire/speaker", p.last())

	st.Step("a Bluetooth output back under another suffix is played on again")
	const old, back = "bluez_output.AA_BB_CC_DD_EE_FF.1", "bluez_output.AA_BB_CC_DD_EE_FF.2"
	require.NoError(st, s.Select(ctx, []string{old}))
	assert.Equal(st, "pipewire/"+old, p.last())
	s.OnDeviceList(json.RawMessage(`[{"name":"pipewire/` + back + `","description":"Speaker"}]`))
	selected(back)
	assert.Equal(st, "pipewire/"+back, p.last())
	devices := s.State().Devices
	assert.True(st, slices.ContainsFunc(devices, func(d Device) bool { return d.ID == back && d.Available }))
	assert.False(st, slices.ContainsFunc(devices, func(d Device) bool { return d.ID == old }),
		"the old name isn't listed as a missing device")

	st.Step("and stays the choice through a new backend")
	forget()
	s.OnBackend()
	require.Eventually(st, func() bool { return p.last() == "pipewire/"+back }, testenv.Wait, 5*time.Millisecond)
	selected(back)
}

func TestALostOutputPauses(t *testing.T) {
	const both = `[{"name":"pipewire/speaker","description":"Speaker"},{"name":"pipewire/headset","description":"Headset"}]`
	for _, tc := range []struct {
		name    string
		on      string
		enabled bool
		pauses  int
	}{
		{name: "the default left", on: "headset", enabled: true, pauses: 1},
		{name: "another output left", on: "speaker", enabled: true},
		{name: "the default left, turned off", on: "headset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := run(t, t.TempDir())
			require.NoError(t, s.SetPauseOnDisconnect(context.Background(), tc.enabled))
			s.defaults.set(tc.on)
			s.OnDeviceList(json.RawMessage(both))
			// The list is latest-wins: the next one must not replace it before the loop has seen the headset.
			require.Eventually(t, func() bool {
				return slices.ContainsFunc(s.State().Devices, func(d Device) bool { return d.ID == "headset" })
			}, testenv.Wait, 5*time.Millisecond)
			s.OnDeviceList(json.RawMessage(speakerList))
			if tc.pauses > 0 {
				require.Eventually(t, func() bool { return p.paused() > 0 }, testenv.Wait, 5*time.Millisecond)
			} else {
				time.Sleep(50 * time.Millisecond)
			}
			assert.Equal(t, tc.pauses, p.paused())
		})
	}
	for _, pause := range []bool{true, false} {
		t.Run(fmt.Sprintf("the chosen one left, pause %t", pause), func(t *testing.T) {
			s, p := run(t, t.TempDir())
			ctx := context.Background()
			require.NoError(t, s.SetOnDisconnect(ctx, "speaker", DisconnectContinue))
			require.NoError(t, s.SetPauseOnDisconnect(ctx, pause))
			require.NoError(t, s.Select(ctx, []string{"speaker"}))
			assert.Equal(t, pause, p.env != nil, "mpv waits instead of falling back")

			s.OnDeviceList(json.RawMessage(`[]`))
			require.Eventually(t, func() bool { return !s.State().Devices[1].Available }, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, map[bool]int{true: 1}[pause], p.paused())
			assert.Equal(t, pause, s.State().PauseOnDisconnect)
		})
	}
	t.Run("several outputs choose per output, pause by default", func(t *testing.T) {
		p := prefs{PauseOnDisconnect: false, OnDisconnect: map[string]string{"b": DisconnectContinue}}
		assert.True(t, p.pauses("a", []string{"a", "b"}))
		assert.False(t, p.pauses("b", []string{"a", "b"}))
		assert.False(t, p.pauses("a", []string{"a"}))
	})
}

// A change goes to the muted copy of the bands first, never the heard one
// (PipeWire's biquads click when retuned), then the mixer crossfades to it.
func TestEQChangesGoToTheMutedCopy(t *testing.T) {
	st := testenv.NewSteps(t)
	want, quit := make(chan tuning), make(chan struct{})
	var gen atomic.Uint64
	gen.Store(1)
	var mu sync.Mutex
	var writes, bandWrites []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		tune(want, quit, func(bands string, fade []string) error {
			mu.Lock()
			writes = append(append(writes, bands), fade...)
			bandWrites = append(bandWrites, bands)
			mu.Unlock()
			return nil
		}, gen.Load)
	}()
	want <- tune6
	want <- tuneOf(-3)
	want <- tuneOf(0)
	// A restart before the third change is written would count for that one.
	require.Eventually(st, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(bandWrites) == 3
	}, testenv.Wait, time.Millisecond)
	gen.Add(1)
	want <- tuneOf(2)
	close(quit)
	<-done

	st.Step("no write touches the copy that is heard")
	mix := regexp.MustCompile(`"mix:Gain 1" ([0-9.]+) "mix:Gain 2" ([0-9.]+)`)
	heard := 0
	mu.Lock()
	defer mu.Unlock()
	require.Len(st, bandWrites, 4)
	restarted := slices.Index(writes, bandWrites[3])
	for i, w := range writes {
		if i == restarted {
			heard = 0
		}
		if m := mix.FindStringSubmatch(w); m != nil {
			a, _ := strconv.ParseFloat(m[1], 64)
			b, _ := strconv.ParseFloat(m[2], 64)
			assert.InDelta(st, 1, a+b, 1e-9, w)
			if a == 0 || b == 0 {
				heard = map[bool]int{true: 0, false: 1}[b == 0]
			}
			continue
		}
		assert.NotContains(st, w, `"`+eqChains[heard], "a write to the heard copy clicks: %s", w)
	}

	st.Step("each change fades over in steps, with boosts cut ahead of the bands")
	require.GreaterOrEqual(st, len(writes), 2*(1+eqFadeSteps))
	assert.Equal(st, chainParams(1, tune6), writes[0])
	assert.Equal(st, mixParams(0, eqFadeSteps), writes[eqFadeSteps])

	st.Step("after a restart, which comes up heard on a, the change goes to b")
	assert.Equal(st, chainParams(1, tuneOf(2)), bandWrites[3])
}

// tuneOf is the chain with one band at gain dB; tune6 is one at +6.
func tuneOf(gain float64) tuning {
	return tuningOf(settings.Sound{Bands: [10]float64{gain}})
}

var tune6 = tuneOf(6)

// mpv takes any name, so a cast id that isn't listed would play nowhere.
func TestACastDeviceThatIsntListedIsRefused(t *testing.T) {
	s, p := run(t, t.TempDir())
	require.NoError(t, s.Select(context.Background(), []string{"speaker"}))
	was := p.last()

	for _, sel := range [][]string{{"cast:left"}, {"speaker", "cast:left"}, {"speaker", "cast:tv"}} {
		assert.Error(t, s.Select(context.Background(), sel), sel)
		assert.Equal(t, was, p.last(), sel)
		assert.Equal(t, []string{"speaker"}, s.State().Selected, sel)
	}
	var coded interface{ ErrorCode() string }
	require.ErrorAs(t, s.Select(context.Background(), []string{"cast:left"}), &coded)
	assert.Equal(t, "deviceNotFound", coded.ErrorCode())
}
