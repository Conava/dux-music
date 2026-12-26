package ipc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/window"
)

// ui.show opens or raises the window it names, the main one when it names none.
func TestShowingAWindow(t *testing.T) {
	tree := t.TempDir()
	for _, f := range []string{"shell.qml", "DCommon/Widgets/DIcon.qml"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(tree, f)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(tree, f), nil, 0o644))
	}
	for _, tc := range []struct {
		name, window string
		started      string // what the started UI is told to open
		shown        string // what an open one is asked to raise
		refused      bool
	}{
		{name: "none named", shown: "main"},
		{name: "main", window: "main", shown: "main"},
		{name: "mini player", window: "mini", started: "mini", shown: "mini"},
		{name: "unknown", window: "settings", refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			told := filepath.Join(t.TempDir(), "told")
			exited := make(chan struct{})
			ui := window.New(window.Config{LogPath: filepath.Join(t.TempDir(), "ui.log"), OnExit: func() { close(exited) },
				Command: func(ctx context.Context, _ ...string) *exec.Cmd {
					return exec.CommandContext(ctx, "sh", "-c", `echo "window=$DMUSIC_WINDOW" > "$0"; exec sleep 30`, told)
				}})
			bus := NewBus()
			events := make(chan map[string]any, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			bus.On(ctx, func(_ string, data any) { events <- data.(map[string]any) }, TopicUI)
			r := NewRegistry()
			RegisterUI(r, &Deps{Window: ui, Bus: bus})
			params := map[string]any{"shellDir": tree}
			if tc.window != "" {
				params["window"] = tc.window
			}

			first := call(t, r, "ui.show", params)
			if tc.refused {
				assert.NotEmpty(t, first.Error)
				assert.False(t, ui.Running())
				return
			}
			defer func() { ui.Stop(); <-exited }()
			require.Empty(t, first.Error)
			var got string
			require.Eventually(t, func() bool {
				data, _ := os.ReadFile(told)
				got = string(data)
				return strings.HasSuffix(got, "\n")
			}, testenv.Wait, 10*time.Millisecond)
			assert.Equal(t, "window="+tc.started+"\n", got)

			require.Empty(t, call(t, r, "ui.show", params).Error)
			assert.Equal(t, map[string]any{"action": "show", "window": tc.shown}, <-events)
		})
	}
}

// The open window reports which one it is, so a restart can bring the same one back.
func TestTheOpenWindowReportsItself(t *testing.T) {
	ui := window.New(window.Config{})
	r := NewRegistry()
	RegisterUI(r, &Deps{Window: ui, Bus: NewBus()})

	require.Empty(t, call(t, r, "ui.window", map[string]any{"window": "mini"}).Error)
	assert.True(t, ui.Mini())
	require.Empty(t, call(t, r, "ui.window", map[string]any{"window": "main"}).Error)
	assert.False(t, ui.Mini())
	assert.NotEmpty(t, call(t, r, "ui.window", map[string]any{"window": "settings"}).Error)
}
