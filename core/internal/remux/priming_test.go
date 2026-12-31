package remux

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
)

// A copy with its timestamps moved to 0 gets the original's edit back.
func TestRestorePriming(t *testing.T) {
	data, err := os.ReadFile("../container/mp4/testdata/tone.m4a")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "a.m4a")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	defer f.Close()
	open := func() (mp4.Track, time.Duration) {
		_, err := f.Seek(0, 0)
		require.NoError(t, err)
		d, err := mp4.Open(f, f)
		require.NoError(t, err)
		return d.Track(), d.Duration()
	}
	want, length := open()
	require.Positive(t, want.Priming)
	primed := time.Duration(want.Priming) * time.Second / time.Duration(want.Timescale)
	require.NoError(t, setEdit(f, 0, length+primed))
	moved, _ := open()
	require.Zero(t, moved.Priming)

	last := lastPacket(t, f)
	require.NoError(t, RestorePriming(f, last-primed, length))
	got, _ := open()
	assert.Equal(t, want, got)

	require.NoError(t, RestorePriming(f, last, length), "nothing was moved")
	got, _ = open()
	assert.Equal(t, want, got)
	assert.Error(t, RestorePriming(f, last-time.Second, length), "no encoder's delay is that long")
}

func lastPacket(t *testing.T, f *os.File) time.Duration {
	t.Helper()
	_, err := f.Seek(0, 0)
	require.NoError(t, err)
	d, err := mp4.Open(f, f)
	require.NoError(t, err)
	var last int64
	for {
		p, err := d.ReadPacket()
		if err != nil {
			return time.Duration(last) * time.Second / time.Duration(d.Track().Timescale)
		}
		last = p.Time
	}
}
