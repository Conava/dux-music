package settings

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

func eqSet(changes map[string]any) map[string]any { return map[string]any{"equalizer": changes} }

func gains(v ...float64) []any {
	out := make([]any, len(EQBands))
	for i := range out {
		out[i] = 0.0
	}
	for i, g := range v {
		out[i] = g
	}
	return out
}

func savedEqualizer(t require.TestingT, dir string) map[string]json.RawMessage {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	require.NoError(t, err)
	var file map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(`{"equalizer":`+string(rawKey(t, data, "equalizer"))+`}`), &file))
	return file["equalizer"]
}

func rawKey(t require.TestingT, data []byte, key string) json.RawMessage {
	var file map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &file))
	return file[key]
}

func TestEqualizerFromTheLastVersionLoadsUnchanged(t *testing.T) {
	for text, want := range map[string]Sound{
		`{"enabled":true,"preset":"bass","bands":[6,5,4,2,0,0,0,0,0,0]}`:    {Preset: "bass", Bands: Presets["bass"]},
		`{"enabled":true,"preset":"custom","bands":[1,2,3,0,0,0,0,0,0,-4]}`: {Preset: "custom", Bands: [10]float64{1, 2, 3, 0, 0, 0, 0, 0, 0, -4}},
	} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"equalizer":`+text+`}`), 0o600))
		s, err := Open(dir)
		require.NoError(t, err)
		e := s.Get().Equalizer
		assert.True(t, e.Enabled, text)
		assert.False(t, e.PerOutput, text)
		assert.Equal(t, want, e.For("any"), text)
	}
}

func TestOwnPresetsAndOutputs(t *testing.T) {
	st := testenv.NewSteps(t)
	dir := t.TempDir()
	s, err := Open(dir)
	require.NoError(st, err)
	set := func(changes map[string]any) Equalizer {
		st.Helper()
		got, err := s.Set(eqSet(changes))
		require.NoError(st, err, "%v", changes)
		return got.Equalizer
	}
	refused := func(changes map[string]any) {
		st.Helper()
		before := s.Get().Equalizer
		_, err := s.Set(eqSet(changes))
		assert.Error(st, err, "%v", changes)
		assert.Equal(st, before, s.Get().Equalizer, "%v", changes)
	}
	playing := "speakers"
	s.SetOutput(func() string { return playing })

	st.Step("the current sound is saved as a preset and picked")
	set(map[string]any{"enabled": true, "bands": gains(2, 1)})
	e := set(map[string]any{"save": " Late evening "})
	assert.Equal(st, Sound{Preset: "custom", Own: "Late evening", Bands: [10]float64{2, 1}}, e.Sound)
	assert.Equal(st, map[string][10]float64{"Late evening": {2, 1}}, e.Presets)

	st.Step("names taken by a preset, built in or own, and unusable ones are refused")
	for _, name := range []string{"Late evening", "bass", "Bass Boost", "custom", "Flat", "", "  ", "a\nb", "12345678901234567890123456789012345678901"} {
		refused(map[string]any{"save": name})
	}
	refused(map[string]any{"preset": "Unknown"})
	refused(map[string]any{"rename": map[string]any{"from": "Nope", "to": "x"}})
	refused(map[string]any{"rename": map[string]any{"from": "Late evening", "to": "rock"}})
	refused(map[string]any{"delete": "Nope"})
	refused(map[string]any{"correction": map[string]any{"filters": []any{}}})
	refused(map[string]any{"volume": 3})

	st.Step("preset per output starts every output with the shared sound")
	e = set(map[string]any{"perOutput": true})
	assert.Empty(st, e.Outputs)
	assert.Equal(st, e.Sound, e.For("headset"))

	st.Step("a change goes to the current output only, and to the named one")
	e = set(map[string]any{"preset": "rock"})
	assert.Equal(st, "rock", e.For("speakers").Preset)
	assert.Equal(st, "Late evening", e.For("headset").Own)
	assert.Equal(st, "Late evening", e.Sound.Own, "the shared sound stays")
	e = set(map[string]any{"output": "headset", "bands": gains(3)})
	assert.Equal(st, Sound{Preset: "custom", Bands: [10]float64{3}}, e.For("headset"))
	assert.Equal(st, "rock", e.For("speakers").Preset)
	refused(map[string]any{"output": `bad"name`, "preset": "flat"})

	st.Step("a correction is kept per output and only removed through the request")
	c := Correction{Name: "HD 600", Preamp: -6, Filters: []Filter{{Type: Peak, Freq: 100, Gain: 6, Q: 1}}}
	e = set(map[string]any{"output": "headset", "correction": &c})
	assert.Equal(st, &c, e.For("headset").Correction)
	assert.Nil(st, e.For("speakers").Correction)
	assert.Equal(st, [10]float64{3}, e.For("headset").Bands)

	st.Step("renaming follows a preset everywhere")
	set(map[string]any{"output": "headset", "preset": "Late evening"})
	e = set(map[string]any{"rename": map[string]any{"from": "Late evening", "to": "Night"}})
	assert.Equal(st, "Night", e.For("headset").Own)
	assert.Equal(st, "Night", e.Sound.Own)
	assert.Equal(st, map[string][10]float64{"Night": {2, 1}}, e.Presets)

	st.Step("a deleted preset leaves its bands as custom, and is gone from the file")
	e = set(map[string]any{"delete": "Night"})
	for _, sound := range []Sound{e.Sound, e.For("headset")} {
		assert.Equal(st, "custom", sound.Preset)
		assert.Empty(st, sound.Own)
		assert.Equal(st, [10]float64{2, 1}, sound.Bands)
	}
	assert.JSONEq(st, `{}`, string(savedEqualizer(st, dir)["presets"]))

	st.Step("a restart reads it all back")
	reopened, err := Open(dir)
	require.NoError(st, err)
	assert.Equal(st, s.Get().Equalizer, reopened.Get().Equalizer)

	st.Step("turning it off keeps the current output's sound as the shared one")
	set(map[string]any{"output": "speakers", "correction": &c})
	set(map[string]any{"output": "headset", "correction": nil})
	assert.Nil(st, s.Get().Equalizer.For("headset").Correction)
	playing = "headset"
	e = set(map[string]any{"perOutput": false})
	assert.Equal(st, [10]float64{2, 1}, e.Bands)
	assert.Equal(st, e.Sound, e.For("speakers"))

	st.Step("and on again, the current output takes the shared sound and the others have theirs back")
	e = set(map[string]any{"perOutput": true})
	assert.Equal(st, e.Sound, e.For("headset"))
	assert.Equal(st, "rock", e.For("speakers").Preset)
	assert.Equal(st, &c, e.For("speakers").Correction)
}

// What a reading of the old keys sees keeps an own preset's sound: an older
// version knows no own preset names.
func TestAnOwnPresetReadsAsCustomForOlderVersions(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	require.NoError(t, err)
	_, err = s.Set(eqSet(map[string]any{"enabled": true, "bands": gains(2, 1)}))
	require.NoError(t, err)
	_, err = s.Set(eqSet(map[string]any{"save": "Mine"}))
	require.NoError(t, err)

	saved := savedEqualizer(t, dir)
	assert.JSONEq(t, `true`, string(saved["enabled"]))
	assert.JSONEq(t, `"custom"`, string(saved["preset"]))
	assert.JSONEq(t, `[2,1,0,0,0,0,0,0,0,0]`, string(saved["bands"]))
}

// One entry the file got wrong costs that entry, not the whole equalizer, and
// keys from a newer version survive a save.
func TestADamagedEqualizerEntry(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"equalizer":{
		"enabled":true,"preset":"custom","bands":[1,0,0,0,0,0,0,0,0,0],"perOutput":true,"future":1,
		"correction":{"name":"x","preamp":0,"filters":[{"type":"peak","freq":100,"gain":90,"q":1}]},
		"presets":{"Good":[1,1,1,1,1,1,1,1,1,1],"Loud":[99,0,0,0,0,0,0,0,0,0],"bass":[0,0,0,0,0,0,0,0,0,0]},
		"outputs":{"ok":{"preset":"custom","own":"Good","bands":[1,1,1,1,1,1,1,1,1,1],"later":true},
			"edited":{"preset":"custom","own":"Good","bands":[3,0,0,0,0,0,0,0,0,0]},
			"newer":{"preset":"flat","correction":{"name":"n","preamp":0,"filters":[{"type":"notch","freq":100,"gain":0,"q":1}]}},
			"gone":{"preset":"custom","own":"Deleted","bands":[2,0,0,0,0,0,0,0,0,0]},
			"bad":{"preset":"custom","bands":[99,0,0,0,0,0,0,0,0,0]}}}}`), 0o600))
	s, err := Open(dir)
	require.NoError(t, err)
	e := s.Get().Equalizer
	assert.Equal(t, Sound{Preset: "custom", Bands: [10]float64{1}}, e.Sound, "the loud correction is left out")
	assert.Equal(t, map[string][10]float64{"Good": {1, 1, 1, 1, 1, 1, 1, 1, 1, 1}}, e.Presets)
	assert.Equal(t, map[string]Sound{
		"ok":   {Preset: "custom", Own: "Good", Bands: [10]float64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
		"gone": {Preset: "custom", Bands: [10]float64{2}},
		// an older version changed a band and left the preset's name on it
		"edited": {Preset: "custom", Bands: [10]float64{3}},
		"newer":  {Preset: "flat"},
	}, e.Outputs)

	_, err = s.Set(eqSet(map[string]any{"enabled": false}))
	require.NoError(t, err)
	saved := savedEqualizer(t, dir)
	assert.JSONEq(t, `1`, string(saved["future"]))
	assert.Contains(t, string(saved["outputs"]), `"later": true`)

	// what couldn't be read is still there, also after changes beside it
	_, err = s.Set(eqSet(map[string]any{"output": "newer", "preset": "rock"}))
	require.NoError(t, err)
	_, err = s.Set(eqSet(map[string]any{"save": "Other"}))
	require.NoError(t, err)
	saved = savedEqualizer(t, dir)
	var outputs map[string]map[string]any
	var names map[string]any
	require.NoError(t, json.Unmarshal(saved["presets"], &names))
	assert.ElementsMatch(t, []string{"Good", "Loud", "bass", "Other"}, slices.Collect(maps.Keys(names)))
	require.NoError(t, json.Unmarshal(saved["outputs"], &outputs))
	assert.Equal(t, 99.0, outputs["bad"]["bands"].([]any)[0])
	assert.Contains(t, fmt.Sprint(outputs["newer"]["correction"]), "notch")
	assert.Contains(t, string(saved["correction"]), "90")
}

func TestASavedCorrectionsNameIsCleaned(t *testing.T) {
	dir := t.TempDir()
	name := `a\tb\u202e` + strings.Repeat("x", 100)
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"equalizer":{"correction":{"name":"`+name+
		`","preamp":0,"filters":[{"type":"peak","freq":100,"gain":1,"q":1}]}}}`), 0o600))
	s, err := Open(dir)
	require.NoError(t, err)
	require.NotNil(t, s.Get().Equalizer.Correction)
	assert.Equal(t, "ab"+strings.Repeat("x", 58), s.Get().Equalizer.Correction.Name)
}
