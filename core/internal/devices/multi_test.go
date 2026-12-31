package devices

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Several outputs: one PipeWire child combines, one per output delays it.
func TestSeveralOutputs(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	require.NoError(t, err)
	bin, runDir := t.TempDir(), t.TempDir()
	calls := filepath.Join(bin, "calls")
	noServer := filepath.Join(bin, "noserver")
	// The first combine child dies at once and has to be started again.
	for name, script := range map[string]string{
		"pipewire": "#!/bin/sh\necho \"pipewire $2\" >>CALLS\ncase \"$2\" in */multi.conf) " +
			"[ -e BIN/died ] || { : >BIN/died; exit 1; };; esac\nexec " + sleep + " 600\n",
		"pw-play": "#!/bin/sh\necho \"pw-play $*\" >>CALLS\n",
		"pw-cli": "#!/bin/sh\n[ -e NOSERVER ] && { echo 'failed to connect'; exit 1; }\n" +
			"[ \"$1\" = info ] && { echo 'id: 7'; exit 0; }\necho \"pw-cli $*\" >>CALLS\n",
	} {
		script = strings.NewReplacer("CALLS", calls, "BIN", bin, "NOSERVER", noServer).Replace(script)
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700))
	}
	t.Setenv("PATH", bin)

	p := &fakePlayer{}
	s := New(p, t.TempDir(), runDir, settings.Equalizer{}, fakeCast{}, func(State) {})
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { s.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })

	st := testenv.NewSteps(t)
	called := func() string {
		data, _ := os.ReadFile(calls)
		return string(data)
	}
	confs := func() []string {
		m, _ := filepath.Glob(filepath.Join(runDir, "*.conf"))
		for i, f := range m {
			m[i] = filepath.Base(f)
		}
		return m
	}
	conf := func(sink string) string { return "out-" + token(sink) + ".conf" }
	outConf := func(sink string) string {
		data, _ := os.ReadFile(filepath.Join(runDir, conf(sink)))
		return string(data)
	}
	s.OnDeviceList(json.RawMessage(`[{"name":"pipewire/a","description":"A"},{"name":"pipewire/b","description":"B"},{"name":"pipewire/c","description":"C"}]`))
	require.True(st, s.List(ctx).CanMulti)

	st.Step("the test tone and odd values are refused")
	assert.Error(st, s.TestTone(ctx), "one output has nothing to match")
	assert.Error(st, s.SetDelay(ctx, `bad"name`, 5))
	assert.Error(st, s.SetOnDisconnect(ctx, `bad"name`, DisconnectPause))
	assert.Error(st, s.SetOnDisconnect(ctx, "a", "explode"))

	st.Step("choosing several starts the children and aims mpv at the combined sink")
	require.NoError(st, s.Select(ctx, []string{"a", "b", "c"}))
	assert.Equal(st, MultiDevice, p.last())
	assert.Equal(st, WaitEnv, p.env)
	assert.ElementsMatch(st, []string{"multi.conf", conf("a"), conf("b"), conf("c")}, confs())
	require.Eventually(st, func() bool { return strings.Count(called(), "/multi.conf\n") == 2 }, testenv.Wait, 5*time.Millisecond, "a dead child comes back")

	st.Step("the earliest output gets no delay, the others the difference, applied live")
	require.NoError(st, s.SetDelay(ctx, "a", 150))
	assert.Contains(st, outConf("a"), `"Delay (s)" = 0.1500`)
	assert.Contains(st, outConf("b"), `"Delay (s)" = 0.0000`)
	assert.Contains(st, called(), `"dl:Delay (s)" 0.1500`)
	require.NoError(st, s.SetDelay(ctx, "b", 100))
	require.NoError(st, s.SetDelay(ctx, "c", 50))
	assert.Contains(st, outConf("a"), `"Delay (s)" = 0.1000`)
	assert.Contains(st, outConf("c"), `"Delay (s)" = 0.0000`)
	require.NoError(st, s.SetDelay(ctx, "a", 100000))
	assert.Equal(st, MaxDelayMs, s.State().Delays["a"])

	st.Step("the test tone plays on all of them")
	require.NoError(st, s.TestTone(ctx))
	require.NoError(st, s.TestTone(ctx), "asked again while it plays")
	require.Eventually(st, func() bool { return !s.State().TestTone }, testenv.Wait, 5*time.Millisecond)
	assert.Contains(st, called(), "pw-play --target "+combineNode)
	assert.FileExists(st, filepath.Join(runDir, "clicks.wav"))

	st.Step("a dropped output's child goes, and leaving several stops them all")
	require.NoError(st, s.Select(ctx, []string{"a", "b"}))
	assert.NotContains(st, confs(), conf("c"))
	require.NoError(st, s.Select(ctx, []string{"a"}))
	assert.Empty(st, confs())
	assert.Equal(st, "pipewire/a", p.last())

	st.Step("without a running PipeWire playback stays on the default output")
	require.NoError(st, os.WriteFile(noServer, nil, 0o600))
	assert.ErrorIs(st, s.Select(ctx, []string{"a", "b"}), errNoServer)
	assert.Equal(st, []string{Default}, s.State().Selected)
	assert.Equal(st, "auto", p.last())
	assert.Empty(st, confs())
	require.NoError(st, os.Remove(noServer))

	st.Step("and so it does when the player won't move")
	p.fail(errors.New("no backend"))
	assert.ErrorContains(st, s.Select(ctx, []string{"a", "b"}), "no backend")
	assert.Equal(st, []string{Default}, s.State().Selected)
	assert.Empty(st, confs())
}
