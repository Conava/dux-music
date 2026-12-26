package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/window"
)

type fileResolver string

func (r fileResolver) Stream(context.Context, source.Ref) (player.Stream, error) {
	return player.Stream{URL: string(r)}, nil
}

// silentWAV writes 30 s of 8 kHz, 8-bit mono silence.
func silentWAV(t *testing.T) string {
	const n = 30 * 8000
	h := "RIFF\x24\x53\x07\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x80\xa9\x03\x00"
	data := make([]byte, len(h)+n)
	for i := copy(data, h); i < len(data); i++ {
		data[i] = 0x80
	}
	path := filepath.Join(t.TempDir(), "long.wav")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// A restart brings playback back in the state it was in, at its position.
func TestRestartKeepsThePlaybackState(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	tests := []struct {
		name  string
		leave func(context.Context, *player.Player) error
		want  player.State
	}{
		{"playing", func(context.Context, *player.Player) error { return nil }, player.StatePlaying},
		{"paused", func(ctx context.Context, p *player.Player) error { return p.Pause(ctx) }, player.StatePaused},
		{"stopped", func(ctx context.Context, p *player.Player) error { return p.Stop(ctx) }, player.StateStopped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := player.Config{Binary: mpv, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(dir, "mpv.sock"),
				StatePath: filepath.Join(dir, "state.json"), Resolver: fileResolver(silentWAV(t))}
			ui := window.New(window.Config{})
			start := func() (context.Context, *player.Player, func()) {
				ctx, cancel := context.WithCancel(context.Background())
				p, done := player.New(cfg), make(chan struct{})
				go func() { defer close(done); p.Run(ctx) }()
				stop := func() { cancel(); <-done }
				t.Cleanup(stop)
				return ctx, p, stop
			}

			ctx, old, stop := start()
			require.NoError(t, old.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, player.Origin{}))
			require.NoError(t, old.Seek(ctx, 12, false))
			require.Eventually(t, func() bool {
				st, err := old.Status(ctx)
				return err == nil && st.Position > 12
			}, testenv.Wait, 20*time.Millisecond, "the seek never landed")
			require.NoError(t, tt.leave(ctx, old))
			var next atomic.Pointer[relaunch]
			restartRequest(ctx, old, ui, &next, stop)()
			t.Setenv(restoreEnv, next.Load().restore())

			ctx, p, _ := start()
			takeRestore().apply(ctx, p, ui)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.want, st.State)
			assert.GreaterOrEqual(t, st.Position, 12.0)
			if tt.want == player.StatePaused {
				require.NoError(t, p.Resume(ctx))
				st, err = p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, player.StatePlaying, st.State)
				assert.GreaterOrEqual(t, st.Position, 12.0)
			}
		})
	}
}

// A restart opens the window that was up: the mini player stays the mini player.
func TestRestartBringsTheSameWindowBack(t *testing.T) {
	tree := t.TempDir()
	for _, f := range []string{"shell.qml", "DCommon/Widgets/DIcon.qml"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(tree, f)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(tree, f), nil, 0o644))
	}
	t.Setenv("DMUSIC_SHELL_DIR", tree)
	for name, mini := range map[string]bool{"main window": false, "mini player": true} {
		t.Run(name, func(t *testing.T) {
			told := filepath.Join(t.TempDir(), "told")
			exited := make(chan struct{})
			ui := window.New(window.Config{LogPath: filepath.Join(t.TempDir(), "ui.log"), OnExit: func() { close(exited) },
				Command: func(ctx context.Context, _ ...string) *exec.Cmd {
					return exec.CommandContext(ctx, "sh", "-c", `echo "window=$DMUSIC_WINDOW" > "$0"; exec sleep 30`, told)
				}})
			before := relaunch{window: true, mini: mini}
			t.Setenv(restoreEnv, before.restore())
			takeRestore().apply(context.Background(), nil, ui)
			defer func() { ui.Stop(); <-exited }()

			want := "window=\n"
			if mini {
				want = "window=mini\n"
			}
			require.Eventually(t, func() bool {
				data, _ := os.ReadFile(told)
				return string(data) == want
			}, testenv.Wait, 10*time.Millisecond)
		})
	}
}
