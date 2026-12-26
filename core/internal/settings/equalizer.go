package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// EQBands are the equalizer's center frequencies in Hz.
var EQBands = [10]int{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// Sound is what one output is equalized with. Preset names a built-in one or
// is "custom"; Own names the preset of the user's the bands came from, and
// stays apart from Preset so an older version reads the bands as custom.
type Sound struct {
	Preset     string      `json:"preset"`
	Own        string      `json:"own"`
	Bands      [10]float64 `json:"bands"`
	Correction *Correction `json:"correction"`
}

// Equalizer has 10 bands at EQBands, in dB. It runs after mpv, in PipeWire
// (internal/devices), so the player never sees it. Its Sound is the shared
// one; with PerOutput on, Outputs holds what differs from it by device key.
type Equalizer struct {
	Enabled bool `json:"enabled"`
	Sound
	PerOutput bool                   `json:"perOutput"`
	Outputs   map[string]Sound       `json:"outputs"`
	Presets   map[string][10]float64 `json:"presets"`
}

// For is the sound of the output with this device key.
func (e Equalizer) For(output string) Sound {
	if s, ok := e.Outputs[output]; ok && e.PerOutput {
		return s
	}
	return e.Sound
}

const (
	maxBandGain    = 12
	custom         = "custom"
	maxPresets     = 100
	maxOutputs     = 100
	maxPresetRunes = 40
	// DefaultOutput keys the sound while the current output isn't known.
	DefaultOutput = "default"
)

// Presets are the built-in equalizer presets; "custom" keeps the bands as set.
var Presets = map[string][10]float64{
	"flat":       {},
	"bass":       {6, 5, 4, 2, 0, 0, 0, 0, 0, 0},
	"treble":     {0, 0, 0, 0, 0, 1, 2, 4, 5, 6},
	"vocal":      {-2, -1, 0, 2, 4, 4, 3, 1, 0, -1},
	"rock":       {5, 4, 2, -1, -2, -1, 2, 3, 4, 4},
	"pop":        {-1, 1, 3, 4, 3, 0, -1, -1, 0, 1},
	"jazz":       {3, 2, 1, 2, -1, -1, 0, 1, 2, 3},
	"classical":  {4, 3, 2, 1, -1, -1, 0, 2, 3, 4},
	"electronic": {5, 4, 1, 0, -2, 1, 0, 1, 4, 5},
}

// presetLabels are the built-in presets' names on screen, which the user's
// presets may not take either.
var presetLabels = []string{"bass boost", "treble boost"}

var outputKey = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{1,200}$`)

// presetName trims a name for a preset of the user's and refuses unusable and
// taken ones.
func presetName(v any, taken map[string][10]float64) (string, error) {
	name, _ := v.(string)
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxPresetRunes ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", fmt.Errorf("a preset name is 1 to %d characters", maxPresetRunes)
	}
	lower := strings.ToLower(name)
	_, builtin := Presets[lower]
	_, own := taken[name]
	if own || builtin || lower == custom || slices.Contains(presetLabels, lower) {
		return "", fmt.Errorf("the name %q is already in use", name)
	}
	return name, nil
}

func toBands(v any) ([10]float64, error) {
	var out [10]float64
	list, ok := v.([]any)
	if !ok || len(list) != len(out) {
		return out, fmt.Errorf("equalizer.bands must be %d numbers", len(out))
	}
	for i, b := range list {
		g, err := toFloat("equalizer.bands", b)
		if err != nil || !within(g, -maxBandGain, maxBandGain) {
			return out, fmt.Errorf("equalizer.bands must be between -%d and %d dB", maxBandGain, maxBandGain)
		}
		out[i] = g
	}
	return out, nil
}

// eachSound changes the shared sound and every output's.
func (e *Equalizer) eachSound(change func(*Sound)) {
	change(&e.Sound)
	for k, s := range e.Outputs {
		change(&s)
		e.Outputs[k] = s
	}
}

// toEqualizer applies a settings.set request (or its JSON text, from the CLI)
// to cur: enabled, perOutput, preset, bands, correction (null removes it;
// only the daemon's import passes one), save, rename {from, to} and delete.
// With preset per output on, preset, bands and correction change the output
// named in "output", else current.
func toEqualizer(cur Equalizer, v any, current string) (Equalizer, error) {
	m, err := object("equalizer", v)
	if err != nil {
		return cur, err
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(objectKeys["equalizer"], k) {
			return cur, fmt.Errorf("unknown setting %q", "equalizer."+k)
		}
	}
	next := cur
	next.Outputs, next.Presets = maps.Clone(cur.Outputs), maps.Clone(cur.Presets)
	if next.Outputs == nil {
		next.Outputs = map[string]Sound{}
	}
	if next.Presets == nil {
		next.Presets = map[string][10]float64{}
	}
	if o, ok := m["output"]; ok {
		if current, _ = o.(string); !outputKey.MatchString(current) {
			return cur, errors.New("equalizer.output is not an output")
		}
	}
	if current == "" {
		current = DefaultOutput
	}
	if e, ok := m["enabled"]; ok {
		if next.Enabled, err = toBool("equalizer.enabled", e); err != nil {
			return cur, err
		}
	}
	if e, ok := m["perOutput"]; ok {
		on, err := toBool("equalizer.perOutput", e)
		if err != nil {
			return cur, err
		}
		switch {
		case on && !next.PerOutput:
			// The current output takes the shared sound, the others have theirs back.
			delete(next.Outputs, current)
		case !on && next.PerOutput:
			// What plays stays what plays.
			next.Sound = next.For(current)
		}
		next.PerOutput = on
	}

	sound, changed := next.For(current), false
	if raw, ok := m["bands"]; ok {
		if sound.Bands, err = toBands(raw); err != nil {
			return cur, err
		}
		sound.Preset, sound.Own, changed = custom, "", true
	}
	if raw, ok := m["preset"]; ok {
		name, _ := raw.(string)
		builtin, isBuiltin := Presets[name]
		own, isOwn := next.Presets[name]
		switch {
		case name == custom:
			sound.Preset, sound.Own = custom, ""
		case isBuiltin:
			sound.Preset, sound.Own, sound.Bands = name, "", builtin
		case isOwn:
			sound.Preset, sound.Own, sound.Bands = custom, name, own
		default:
			return cur, fmt.Errorf("equalizer.preset %q is unknown", name)
		}
		changed = true
	}
	if raw, ok := m["correction"]; ok {
		switch c := raw.(type) {
		case nil:
			sound.Correction = nil
		case *Correction:
			if err := c.check(); err != nil {
				return cur, err
			}
			sound.Correction = c
		default:
			return cur, errors.New("equalizer.correction can only be null; import a file to set one")
		}
		changed = true
	}
	if raw, ok := m["save"]; ok {
		if len(next.Presets) >= maxPresets {
			return cur, fmt.Errorf("there are already %d presets", maxPresets)
		}
		name, err := presetName(raw, next.Presets)
		if err != nil {
			return cur, err
		}
		next.Presets[name] = sound.Bands
		sound.Preset, sound.Own, changed = custom, name, true
	}
	switch {
	case !changed:
	case !next.PerOutput:
		next.Sound = sound
	default:
		if _, known := next.Outputs[current]; !known && len(next.Outputs) >= maxOutputs {
			return cur, fmt.Errorf("there are already %d outputs with a sound of their own", maxOutputs)
		}
		next.Outputs[current] = sound
	}

	if raw, ok := m["rename"]; ok {
		r, _ := raw.(map[string]any)
		from, _ := r["from"].(string)
		bands, known := next.Presets[from]
		if !known {
			return cur, fmt.Errorf("there is no preset %q", from)
		}
		if to, _ := r["to"].(string); strings.TrimSpace(to) != from {
			to, err := presetName(to, next.Presets)
			if err != nil {
				return cur, err
			}
			delete(next.Presets, from)
			next.Presets[to] = bands
			next.eachSound(func(s *Sound) {
				if s.Own == from {
					s.Own = to
				}
			})
		}
	}
	if raw, ok := m["delete"]; ok {
		name, _ := raw.(string)
		if _, known := next.Presets[name]; !known {
			return cur, fmt.Errorf("there is no preset %q", name)
		}
		delete(next.Presets, name)
		next.eachSound(func(s *Sound) {
			if s.Own == name {
				s.Own = ""
			}
		})
	}
	return next, nil
}

// loadCorrection reads a saved correction; nil for none.
func loadCorrection(data json.RawMessage) (*Correction, error) {
	var c *Correction
	if len(data) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &c); err != nil || c == nil {
		return nil, err
	}
	if err := c.check(); err != nil {
		return nil, err
	}
	c.Name = shortName(printable(c.Name))
	return c, nil
}

type warnf func(format string, v ...any)

// loadSound reads one saved sound; false when its bands can't be used.
func loadSound(data json.RawMessage, presets map[string][10]float64, warn warnf) (Sound, bool) {
	var f struct {
		Preset     string          `json:"preset"`
		Own        string          `json:"own"`
		Bands      any             `json:"bands"`
		Correction json.RawMessage `json:"correction"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		warn("settings: ignoring a saved equalizer sound: %v", err)
		return Sound{Preset: "flat"}, false
	}
	s, ok := Sound{Preset: custom}, true
	if f.Bands != nil {
		bands, err := toBands(f.Bands)
		if err != nil {
			warn("settings: ignoring %v", err)
			ok = false
		}
		s.Bands = bands
	}
	switch builtin, known := Presets[f.Preset]; {
	case known:
		s.Preset, s.Bands, ok = f.Preset, builtin, true
	case f.Preset == "" && f.Bands == nil:
		s.Preset = "flat"
	default:
		// An older version changes bands and leaves the name behind.
		if bands, own := presets[f.Own]; own && bands == s.Bands {
			s.Own = f.Own
		}
	}
	c, err := loadCorrection(f.Correction)
	if err != nil {
		warn("settings: ignoring the saved correction: %v", err)
	}
	s.Correction = c
	return s, ok
}

// loadEqualizer reads the saved equalizer. An entry that can't be used is
// left out by itself.
func loadEqualizer(data json.RawMessage, warn warnf) Equalizer {
	out := Defaults().Equalizer
	var f struct {
		Enabled   any                        `json:"enabled"`
		PerOutput any                        `json:"perOutput"`
		Presets   map[string]json.RawMessage `json:"presets"`
		Outputs   map[string]json.RawMessage `json:"outputs"`
	}
	// A wrong type in one field still reads the others.
	if err := json.Unmarshal(data, &f); err != nil {
		warn("settings: equalizer: %v", err)
	}
	out.Enabled, _ = f.Enabled.(bool)
	out.PerOutput, _ = f.PerOutput.(bool)
	for _, name := range slices.Sorted(maps.Keys(f.Presets)) {
		var raw any
		if json.Unmarshal(f.Presets[name], &raw) != nil {
			continue
		}
		bands, err := toBands(raw)
		trimmed, nameErr := presetName(name, out.Presets)
		if err != nil || nameErr != nil || trimmed != name || len(out.Presets) >= maxPresets {
			warn("settings: ignoring the saved preset %q", name)
			continue
		}
		out.Presets[name] = bands
	}
	out.Sound, _ = loadSound(data, out.Presets, warn)
	for _, key := range slices.Sorted(maps.Keys(f.Outputs)) {
		if s, ok := loadSound(f.Outputs[key], out.Presets, warn); ok && outputKey.MatchString(key) && len(out.Outputs) < maxOutputs {
			out.Outputs[key] = s
		}
	}
	return out
}

// mergeEqualizer is mergeObject for the equalizer: a preset or an output that
// is gone must not come back from the file, while what this version can't read
// stays in it.
func mergeEqualizer(old, next json.RawMessage) json.RawMessage {
	merged := mergeObject(old, next)
	var oldFields, nextFields, out map[string]json.RawMessage
	if json.Unmarshal(old, &oldFields) != nil || json.Unmarshal(next, &nextFields) != nil || json.Unmarshal(merged, &out) != nil || out == nil {
		return merged
	}
	read := loadEqualizer(old, func(string, ...any) {})
	keepCorrection(oldFields, out)
	for _, key := range []string{"presets", "outputs"} {
		var was, is map[string]json.RawMessage
		if json.Unmarshal(nextFields[key], &is) != nil || is == nil {
			continue
		}
		_ = json.Unmarshal(oldFields[key], &was)
		for name, v := range is {
			is[name] = mergeObject(was[name], v)
			var wasSound, isSound map[string]json.RawMessage
			if key == "outputs" && json.Unmarshal(was[name], &wasSound) == nil && json.Unmarshal(is[name], &isSound) == nil {
				keepCorrection(wasSound, isSound)
				if data, err := json.Marshal(isSound); err == nil {
					is[name] = data
				}
			}
		}
		for name, v := range was {
			_, preset := read.Presets[name]
			_, output := read.Outputs[name]
			known := key == "presets" && preset || key == "outputs" && output
			if _, kept := is[name]; !kept && !known {
				is[name] = v
			}
		}
		if data, err := json.Marshal(is); err == nil {
			out[key] = data
		}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return merged
	}
	return data
}

// keepCorrection puts a saved correction that can't be read back where the
// sound would say there is none.
func keepCorrection(was, is map[string]json.RawMessage) {
	if _, err := loadCorrection(was["correction"]); err != nil && string(is["correction"]) == "null" {
		is["correction"] = was["correction"]
	}
}
