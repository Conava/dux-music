package cast

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func stops(commands []map[string]any) (n int) {
	for _, c := range commands {
		if c["cmd"] == "stop" {
			n++
		}
	}
	return n
}

func TestCloseEndsTheCastAlsoOnceTheDaemonIsStopping(t *testing.T) {
	b, pl, commands := newBridge(t, "9")
	ctx, stopping := context.WithCancel(t.Context())
	b.cfg.Ctx = ctx
	require.NoError(t, b.Play(ctx, "tv1"))
	require.Eventually(t, func() bool { u, _ := pl.seen(); return len(u) > 0 }, testenv.Wait, time.Millisecond)
	assert.FileExists(t, b.cfg.MarkPath)
	stopping()
	b.Close()
	assert.Equal(t, 1, stops(commands()))
	assert.NoFileExists(t, b.cfg.MarkPath)
	assert.Error(t, b.Play(t.Context(), "tv1"), "nothing starts after it")
}

func TestCloseWithoutACastStopsNone(t *testing.T) {
	t.Setenv("DMUSIC_FAKE_CAST_OWNER", "shell")
	b, _, commands := newBridge(t, "9")
	require.NoError(t, b.answering(t.Context()))
	b.Close()
	assert.Zero(t, stops(commands()))
}

// A daemon that crashed leaves its cast running and the mark behind.
func TestAStartEndsTheCastACrashLeft(t *testing.T) {
	for _, tt := range []struct {
		name, owner string
		marked      bool
		started     bool
		want        int
	}{
		{"ours", clientID, true, true, 1},
		{"another app's", "shell", true, true, 0},
		{"none runs any more", "", true, true, 0},
		{"no cast before", clientID, false, false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, _, commands := newBridge(t, "9")
			t.Setenv("DMUSIC_FAKE_CAST_OWNER", tt.owner)
			if tt.marked {
				b.mark()
			}
			require.NoError(t, b.EndLeftover(t.Context()))
			got := commands()
			assert.NoFileExists(t, b.cfg.MarkPath)
			b.Close()
			assert.Equal(t, tt.started, len(got) > 0, "the helper is started only for a cast that ran")
			assert.Equal(t, tt.want, stops(got))
		})
	}
}
