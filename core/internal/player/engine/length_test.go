package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A header keeps the full length when the audio behind it is cut off, as on a
// full disk, so only the end of the file tells.
func TestLengthTellsACutFileFromAWholeOne(t *testing.T) {
	for name, seconds := range map[string]float64{"tone.aac": 0.53, "tone-alac.m4a": 0.2, "tone.flac": 0.5, "tone-frag.m4a": 0.52,
		"tone.m4a": 0.5, "tone.mp3": 0.55, "tone.ogg": 0.5, "tone.opus": 0.51, "tone.webm": 0.51} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "copy")
			require.NoError(t, os.WriteFile(path, data, 0o600))
			whole, err := Length(t.Context(), path)
			require.NoError(t, err)
			assert.InDelta(t, seconds, whole.Seconds(), 0.03)

			require.NoError(t, os.WriteFile(path, data[:len(data)*2/5], 0o600))
			got, err := Length(t.Context(), path)
			if err == nil {
				assert.Less(t, got.Seconds(), seconds*0.6)
			}
		})
	}
}
