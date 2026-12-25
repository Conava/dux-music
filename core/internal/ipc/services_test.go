package ipc

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/settings"
)

func TestTheWindowConfirmsTheServicesNotice(t *testing.T) {
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	dir := t.TempDir()
	deps := &Deps{Bus: NewBus(), Settings: prefs,
		Player: player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock")})}
	r := NewRegistry()
	RegisterSettings(r, deps)
	var published []any
	stop := deps.Bus.Keep(func(_ string, data any) { published = append(published, data) }, TopicSettings)
	seen := func(method string) any {
		got := call(t, r, method, nil)
		require.Empty(t, got.Error)
		var v map[string]any
		require.NoError(t, json.Unmarshal(got.Result, &v))
		return v["seen"]
	}

	assert.Equal(t, false, seen("services.seen"))
	assert.Equal(t, true, seen("services.confirm"))
	assert.Equal(t, true, seen("services.seen"))
	stop()

	require.Len(t, published, 1, "the window and other listeners hear of it")
	assert.True(t, published[0].(map[string]any)["settings"].(settings.Settings).ServicesSeen)
}
