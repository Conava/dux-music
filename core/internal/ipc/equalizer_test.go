package ipc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/loudness"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/settings"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestImportingACorrection(t *testing.T) {
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	prefs.SetOutput(func() string { return "speakers" })
	_, err = prefs.Set(map[string]any{"equalizer": map[string]any{"perOutput": true}})
	require.NoError(t, err)
	dir := t.TempDir()
	store, err := library.Open(context.Background(), dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := library.NewManager(store, source.Registry{}, source.Env{Meter: loudness.Find(false)})
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock")})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	deps := &Deps{Bus: NewBus(), Settings: prefs, Libraries: lib, Player: pl}
	r := NewRegistry()
	RegisterSettings(r, deps)
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	good := write("Phones ParametricEQ.txt", "Preamp: -3 dB\nFilter 1: ON PK Fc 100 Hz Gain 3 dB Q 1\n")

	// the codes the window words
	for text, code := range map[string]string{"GraphicEQ: 20 1\n": "eqGraphicEQ", "Preamp: -3 dB\n": "eqNoFilters"} {
		got := call(t, r, "equalizer.import", map[string]any{"file": write("refused.txt", text)})
		assert.Contains(t, got.raw, `"code":"`+code+`"`, "%q", text)
	}

	for _, params := range []map[string]any{
		{"file": "relative.txt"},
		{"file": write("bad.txt", "GraphicEQ: 20 1\n")},
		{"file": filepath.Join(dir, "gone.txt")},
		{"file": good, "output": `bad"name`},
	} {
		assert.NotEmpty(t, call(t, r, "equalizer.import", params).Error, "%v", params)
	}
	assert.Empty(t, prefs.Get().Equalizer.Outputs, "a refused import changes nothing")

	require.Empty(t, call(t, r, "equalizer.import", map[string]any{"file": good}).Error)
	got := prefs.Get().Equalizer
	require.NotNil(t, got.For("speakers").Correction)
	assert.Equal(t, "Phones", got.For("speakers").Correction.Name)
	assert.Nil(t, got.For("headset").Correction)
}
