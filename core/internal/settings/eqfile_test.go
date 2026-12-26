package settings

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const autoEQ = "Preamp: -6.2 dB\r\n" +
	"Filter 1: ON LSC Fc 105 Hz Gain 6.0 dB Q 0.70\r\n" +
	"Filter 2: ON PK Fc 2250 Hz Gain -3.4 dB Q 1.83\r\n" +
	"Filter 3: ON HSC Fc 10000 Hz Gain 1.5 dB Q 0.70\r\n"

func TestCorrectionFiles(t *testing.T) {
	three := []Filter{
		{Type: LowShelf, Freq: 105, Gain: 6, Q: 0.7},
		{Type: Peak, Freq: 2250, Gain: -3.4, Q: 1.83},
		{Type: HighShelf, Freq: 10000, Gain: 1.5, Q: 0.7},
	}
	line := "Filter: ON PK Fc 100 Hz Gain 1 dB Q 1\n"
	for name, tc := range map[string]struct {
		text    string
		preamp  float64
		filters []Filter
		refused string
	}{
		"AutoEQ parametric with CRLF": {text: autoEQ, preamp: -6.2, filters: three},
		"AutoEQ fixed band": {
			text:    "Preamp: -5.0 dB\nFilter 1: ON PK Fc 31 Hz Gain 5.0 dB Q 1.41\nFilter 2: ON PK Fc 16000 Hz Gain -2.0 dB Q 1.41\n",
			preamp:  -5,
			filters: []Filter{{Type: Peak, Freq: 31, Gain: 5, Q: 1.41}, {Type: Peak, Freq: 16000, Gain: -2, Q: 1.41}},
		},
		"Equalizer APO with a BOM, comments and switched off lines": {
			text:    "\ufeff# mine\n\nfilter 1: OFF PK Fc 50 Hz Gain 99 dB Q 1\nFilter  2: ON  None\nFilter 3: ON PK Fc 100 Hz Gain 1 dB Q 1\nFilter 4: OFF None\n",
			filters: []Filter{{Type: Peak, Freq: 100, Gain: 1, Q: 1}},
		},
		"comma decimals": {
			text:    "Preamp: -1,5 dB\nFilter 1: ON PK Fc 105,5 Hz Gain -3,5 dB Q 0,7\n",
			preamp:  -1.5,
			filters: []Filter{{Type: Peak, Freq: 105.5, Gain: -3.5, Q: 0.7}},
		},
		"a boost past what the filter can do": {
			text:    "Filter 1: ON PK Fc 100 Hz Gain 25 dB Q 1\nFilter 2: ON PK Fc 200 Hz Gain -30 dB Q 1\n",
			filters: []Filter{{Type: Peak, Freq: 100, Gain: 20, Q: 1}, {Type: Peak, Freq: 200, Gain: -30, Q: 1}},
		},
		"32 filters":          {text: strings.Repeat(line, 32), filters: repeat(Filter{Type: Peak, Freq: 100, Gain: 1, Q: 1}, 32)},
		"200 filters":         {text: strings.Repeat(line, 200), refused: "32 filters"},
		"GraphicEQ":           {text: "GraphicEQ: 20 -1.2; 21 -1.3\n", refused: "GraphicEQ"},
		"empty":               {text: "", refused: "no filters"},
		"only a preamp":       {text: "Preamp: -3 dB\n", refused: "no filters"},
		"5 MB":                {text: strings.Repeat("# x\n", 5<<18), refused: "64 KB"},
		"NaN":                 {text: "Filter 1: ON PK Fc 100 Hz Gain NaN dB Q 1\n", refused: "line 1"},
		"another command":     {text: line + "Include: other.txt\n", refused: "line 2"},
		"another filter type": {text: "Filter 1: ON LP Fc 100 Hz\n", refused: "line 1"},
		"shelf without Q":     {text: "Filter 1: ON LSC Fc 100 Hz Gain 3 dB\n", refused: "line 1"},
		"binary":              {text: "\x00\x01\x02", refused: "line 1"},
		"too low a frequency": {text: "Filter 1: ON PK Fc 9 Hz Gain 1 dB Q 1\n", refused: "range"},
		"too high":            {text: "Filter 1: ON PK Fc 22001 Hz Gain 1 dB Q 1\n", refused: "range"},
		"too much gain":       {text: "Filter 1: ON PK Fc 100 Hz Gain 31 dB Q 1\n", refused: "range"},
		"too much cut":        {text: "Filter 1: ON PK Fc 100 Hz Gain -31 dB Q 1\n", refused: "range"},
		"Q too small":         {text: "Filter 1: ON PK Fc 100 Hz Gain 1 dB Q 0.05\n", refused: "range"},
		"Q too large":         {text: "Filter 1: ON PK Fc 100 Hz Gain 1 dB Q 11\n", refused: "range"},
		"loud preamp":         {text: "Preamp: 40 dB\n" + line, refused: "range"},
		"number too long":     {text: "Filter 1: ON PK Fc " + strings.Repeat("9", 400) + " Hz Gain 1 dB Q 1\n", refused: "range"},
	} {
		path := filepath.Join(t.TempDir(), "Arden HD 60 ParametricEQ.txt")
		require.NoError(t, os.WriteFile(path, []byte(tc.text), 0o600))
		got, err := LoadCorrection(path)
		if tc.refused != "" {
			if assert.Error(t, err, name) {
				assert.Contains(t, err.Error(), tc.refused, name)
			}
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, Correction{Name: "Arden HD 60", Preamp: tc.preamp, Filters: tc.filters}, got, name)
	}
}

func repeat(f Filter, n int) []Filter {
	out := make([]Filter, n)
	for i := range out {
		out[i] = f
	}
	return out
}

// The name shown comes from the file name, without anything that would break a
// label.
func TestCorrectionName(t *testing.T) {
	for file, want := range map[string]string{
		"Sennheiser HD 600 FixedBandEQ.txt":  "Sennheiser HD 600",
		"a\tb\u202ec\n.txt":                  "abc",
		" .txt":                              "Correction",
		strings.Repeat("ü", 100) + ".eq.txt": strings.Repeat("ü", 60),
	} {
		assert.Equal(t, want, correctionName("/some/where/"+file), "%q", file)
	}
}

// Only a regular file is read: a pipe would block and a device never ends.
func TestCorrectionNeedsARegularFile(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	for _, path := range []string{fifo, "/dev/zero", dir, filepath.Join(dir, "missing")} {
		_, err := LoadCorrection(path)
		assert.Error(t, err, path)
	}
}
