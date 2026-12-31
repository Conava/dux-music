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

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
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
		// sleep is the mode of the sleep timer after the restart.
		sleep string
		// late has the timer run out during the restart.
		late bool
	}{
		{"playing", func(context.Context, *player.Player) error { return nil }, player.StatePlaying, player.SleepOff, false},
		{"paused", func(ctx context.Context, p *player.Player) error { return p.Pause(ctx) }, player.StatePaused, player.SleepOff, false},
		{"stopped", func(ctx context.Context, p *player.Player) error { return p.Stop(ctx) }, player.StateStopped, player.SleepOff, false},
		{"with a sleep timer", func(ctx context.Context, p *player.Player) error {
			return p.SetSleep(ctx, player.SleepTimer, time.Hour)
		},
			player.StatePlaying, player.SleepTimer, false},
		{"with a sleep timer that runs out", func(ctx context.Context, p *player.Player) error {
			return p.SetSleep(ctx, player.SleepTimer, time.Hour)
		},
			player.StatePaused, player.SleepOff, true},
		{"to stop after a song", func(ctx context.Context, p *player.Player) error { return p.SetSleepAfter(ctx, 0) }, player.StatePlaying, player.SleepAfterEntry, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := player.Config{Binary: mpv, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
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
			left := next.Load()
			if tt.late {
				left.sleep.At = time.Now().Unix() - 1
			}
			t.Setenv(restoreEnv, left.restore())

			ctx, p, _ := start()
			takeRestore().apply(ctx, p, ui)
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.want, st.State)
			assert.GreaterOrEqual(t, st.Position, 12.0)
			assert.Equal(t, tt.sleep, st.Sleep.Mode)
			if tt.sleep != player.SleepOff {
				assert.Equal(t, left.sleep, st.Sleep, "the same moment or entry")
			}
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

// Playback that waits for the next songs goes on waiting, the last song isn't
// played again.
func TestRestartGoesOnWaitingForTheNextSongs(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	var restarted atomic.Bool
	cfg := player.Config{Binary: mpv, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
		StatePath: filepath.Join(t.TempDir(), "state.json"), Resolver: fileResolver(silentWAV(t)), Options: player.DefaultOptions(),
		Continue: func(ctx context.Context, _ string, _ []source.Track, _ map[source.Ref]bool) ([]source.Track, map[source.Ref]player.Why, error) {
			if restarted.Load() {
				return []source.Track{{Library: "l", ID: "b", Title: "b"}}, nil, nil
			}
			<-ctx.Done()
			return nil, nil, ctx.Err()
		}}
	cfg.Options.AutoContinue = player.ContinueSimilar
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
	require.NoError(t, old.Seek(ctx, 29.5, false))
	require.Eventually(t, func() bool {
		st, err := old.Status(ctx)
		return err == nil && st.Loading && st.Position == 0
	}, testenv.Wait, 20*time.Millisecond, "it never waited")
	ui := window.New(window.Config{})
	var next atomic.Pointer[relaunch]
	restartRequest(ctx, old, ui, &next, stop)()
	t.Setenv(restoreEnv, next.Load().restore())
	restarted.Store(true)

	ctx, p, _ := start()
	takeRestore().apply(ctx, p, ui)
	require.Eventually(t, func() bool {
		st, err := p.Status(ctx)
		require.NoError(t, err)
		require.False(t, st.Track.ID == "a" && st.State == player.StatePlaying && !st.Loading, "the last song plays again")
		return st.Track.ID == "b" && st.State == player.StatePlaying && !st.Loading
	}, testenv.Wait, 20*time.Millisecond)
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
