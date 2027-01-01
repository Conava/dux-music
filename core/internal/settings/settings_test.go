package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetValidatesAndKeepsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	require.NoError(t, os.WriteFile(path, []byte(`{"fromTheFuture":{"x":1},"gaplessMode":"yes","replayGainMode":"loud"}`), 0o644))

	s, err := Open(dir)
	require.NoError(t, err)
	assert.Equal(t, "yes", s.Get().GaplessMode)
	assert.Equal(t, "track", s.Get().ReplayGainMode, "a bad value falls back to the default")

	_, err = s.Set(map[string]any{"allowVolumeBoost": "true", "speed": 9.0})
	require.Error(t, err)
	assert.False(t, s.Get().AllowVolumeBoost, "nothing applies when one value is bad")

	got, err := s.Set(map[string]any{"allowVolumeBoost": "true", "speed": "1.5"})
	require.NoError(t, err)
	assert.True(t, got.AllowVolumeBoost)
	assert.Equal(t, 1.5, got.Speed)

	var onDisk map[string]any
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &onDisk))
	assert.Equal(t, map[string]any{"x": 1.0}, onDisk["fromTheFuture"])
	assert.Equal(t, true, onDisk["allowVolumeBoost"])

	for _, v := range []any{"NaN", "Inf", math.NaN()} {
		_, err = s.Set(map[string]any{"speed": v})
		assert.Error(t, err, "%v passes every range check", v)
	}
	assert.Equal(t, 1.5, s.Get().Speed)
}

// What playback settings turn into for the player.
func TestPlayerOptions(t *testing.T) {
	d := Defaults()
	o := d.PlayerOptions()
	assert.Equal(t, 100.0, o.VolumeMax)
	assert.Equal(t, "track", o.ReplayGain)

	d.AllowVolumeBoost, d.ReplayGainMode = true, "off"
	o = d.PlayerOptions()
	assert.Equal(t, 130.0, o.VolumeMax)
	assert.Equal(t, "no", o.ReplayGain, "mpv spells off as no")

	s, err := Open(t.TempDir())
	require.NoError(t, err)
	_, err = s.Set(map[string]any{"speed": "3"})
	assert.Error(t, err, "speed is 0.5 to 2")

	got, err := s.Set(map[string]any{"speed": 1.5, "equalizer": `{"enabled":true,"preset":"bass"}`})
	require.NoError(t, err)
	assert.Equal(t, Presets["bass"], got.Equalizer.Bands, "a preset sets its bands")
	assert.Equal(t, 1.5, got.PlayerOptions().Speed)

	got, err = s.Set(map[string]any{"equalizer": map[string]any{"bands": []any{1.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, -1.0}}})
	require.NoError(t, err)
	assert.Equal(t, "custom", got.Equalizer.Preset, "own bands make the preset custom")

	_, err = s.Set(map[string]any{"equalizer": map[string]any{"bands": []any{30.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0}}})
	assert.Error(t, err, "band gains are capped")

	got, err = s.Set(map[string]any{"equalizer": map[string]any{"enabled": false}})
	require.NoError(t, err)
	assert.False(t, got.Equalizer.Enabled)

	// crossfade
	assert.Equal(t, 0.0, s.Get().PlayerOptions().Crossfade, "off by default")

	got, err = s.Set(map[string]any{"crossfade": `{"enabled":true}`})
	require.NoError(t, err)
	assert.Equal(t, 5.0, got.PlayerOptions().Crossfade, "a partial object keeps the default length")

	got, err = s.Set(map[string]any{"crossfade": map[string]any{"seconds": 8.0}})
	require.NoError(t, err)
	assert.Equal(t, 8.0, got.PlayerOptions().Crossfade)

	_, err = s.Set(map[string]any{"crossfade": map[string]any{"seconds": 20.0}})
	assert.Error(t, err, "1 to 12 seconds")

	got, err = s.Set(map[string]any{"crossfade": map[string]any{"enabled": false}})
	require.NoError(t, err)
	assert.Equal(t, 0.0, got.PlayerOptions().Crossfade)
	assert.Equal(t, 8.0, got.Crossfade.Seconds, "turning it off keeps the length")
}

// A file written before the switch existed keeps the pitch.
func TestPreservePitch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"speed":1.5}`), 0o644))
	s, err := Open(dir)
	require.NoError(t, err)
	assert.True(t, s.Get().PreservePitch)
	assert.True(t, s.Get().PlayerOptions().PreservePitch)

	_, err = s.Set(map[string]any{"preservePitch": "false"})
	require.NoError(t, err)
	s, err = Open(dir)
	require.NoError(t, err)
	assert.False(t, s.Get().PreservePitch)
	assert.False(t, s.Get().PlayerOptions().PreservePitch)
}

func TestBrokenFileIsAnError(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"gaplessMode":`), 0o644))
	_, err := Open(dir)
	assert.Error(t, err)
}

// Every key older versions wrote and no setting reads, crossfade's
// albumGapless included, loads without a warning and leaves at the next write.
func TestRetiredKeysLoadQuietlyAndLeaveAtTheNextWrite(t *testing.T) {
	dir := t.TempDir()
	old := `{"gaplessMode":"yes","skipRules":{"minRating":2},"previousThreshold":8,"playNextOrder":"newest",` +
		`"continueTracks":9,"similarTracks":"adventurous","shuffleMode":"albums","historyMonths":3,"skipSilenceStart":true,"skipSilenceEnd":false,"prefetchTracks":3,"lyricsForDownloads":false,` +
		`"crossfade":{"enabled":true,"seconds":4,"albumGapless":false,"fromTheFuture":1},"futureKey":7}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(old), 0o644))

	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, log.SetLogFile(logPath))
	t.Cleanup(func() { _ = log.SetLogFile("") })
	s, err := Open(dir)
	require.NoError(t, err)
	assert.Equal(t, "yes", s.Get().GaplessMode)
	assert.Equal(t, 4.0, s.Get().Crossfade.Seconds)
	logged, err := os.ReadFile(logPath)
	require.NoError(t, err)
	for _, key := range append(slices.Clone(retired), "albumGapless", "similarTracks", "shuffleMode", "historyMonths") {
		assert.NotContains(t, string(logged), key, "a retired key logs no warning")
	}

	_, err = s.Set(map[string]any{"speed": 1.5})
	require.NoError(t, err)
	var onDisk map[string]any
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &onDisk))
	for _, key := range append(slices.Clone(retired), "similarTracks", "shuffleMode", "historyMonths") {
		assert.NotContains(t, onDisk, key)
	}
	assert.Equal(t, map[string]any{"enabled": true, "seconds": 4.0, "fromTheFuture": 1.0}, onDisk["crossfade"])
	assert.Equal(t, 7.0, onDisk["futureKey"], "keys it doesn't know stay")
	assert.Equal(t, true, onDisk["skipSilence"])
}

// Retired and unknown keys are refused, and nothing beside them applies.
func TestRetiredKeysAreRefusedOverIPC(t *testing.T) {
	for _, tt := range []struct {
		key   string
		value any
		name  string
	}{
		{"skipRules", 2.0, "skipRules"},
		{"continueTracks", 2.0, "continueTracks"},
		{"similarTracks", "close", "similarTracks"},
		{"shuffleMode", "albums", "shuffleMode"},
		{"historyMonths", 3.0, "historyMonths"},
		{"previousThreshold", 2.0, "previousThreshold"},
		{"skipSilenceEnd", 2.0, "skipSilenceEnd"},
		{"crossfade", map[string]any{"enabled": true, "albumGapless": false}, "crossfade.albumGapless"},
		{"volume", 3.0, "volume"},
	} {
		s, err := Open(t.TempDir())
		require.NoError(t, err)
		before := s.Get()
		_, err = s.Set(map[string]any{"speed": 1.5, tt.key: tt.value})
		require.EqualError(t, err, fmt.Sprintf("unknown setting %q", tt.name))
		assert.Equal(t, before, s.Get())
	}
}

// skipSilence takes over from the two switches it replaced: on when either was.
func TestSkipSilenceMigratesFromTheTwoOldSwitches(t *testing.T) {
	tests := []struct {
		file string
		want bool
	}{
		{`{"skipSilenceStart":true}`, true},
		{`{"skipSilenceEnd":true}`, true},
		{`{"skipSilenceStart":false,"skipSilenceEnd":false}`, false},
		{`{"skipSilence":false,"skipSilenceStart":true}`, false},
		{`{"skipSilence":true}`, true},
		{`{}`, false},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(tt.file), 0o644))
		s, err := Open(dir)
		require.NoError(t, err)
		assert.Equal(t, tt.want, s.Get().SkipSilence, tt.file)
		assert.Equal(t, tt.want, s.Get().PlayerOptions().SkipSilence, tt.file)
	}
}

func TestSetKeepsUnknownKeysInsideNestedSettings(t *testing.T) {
	for _, key := range []string{"equalizer", "crossfade"} {
		dir := t.TempDir()
		path := filepath.Join(dir, FileName)
		require.NoError(t, os.WriteFile(path, []byte(`{"`+key+`":{"fromTheFuture":7}}`), 0o644))
		s, err := Open(dir)
		require.NoError(t, err)

		_, err = s.Set(map[string]any{key: map[string]any{"enabled": true}})
		require.NoError(t, err)

		var onDisk map[string]any
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, &onDisk))
		nested := onDisk[key].(map[string]any)
		assert.Equal(t, 7.0, nested["fromTheFuture"], key)
		assert.Equal(t, true, nested["enabled"], key)
	}
}

// Keep playing comes back to what was chosen before it was turned off.
func TestAutoContinueRemembersWhatWasTurnedOff(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	require.NoError(t, err)
	assert.Equal(t, "similar", s.Get().AutoContinueLast)
	for _, v := range []string{"random", "off", "off"} {
		_, err = s.Set(map[string]any{"autoContinue": v})
		require.NoError(t, err)
	}
	s, err = Open(dir)
	require.NoError(t, err)
	assert.Equal(t, "off", s.Get().AutoContinue)
	assert.Equal(t, "random", s.Get().AutoContinueLast)
}
