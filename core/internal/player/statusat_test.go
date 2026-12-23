package player

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// A status read between two time-pos reports says when its position was
// true, the arrival of that time-pos, so a client's clock isn't set late.
func TestStatusCarriesWhenThePositionWasTrue(t *testing.T) {
	tests := []struct {
		name string
		do   func(p *Player)
		// stamped: Status.At is the arrival of the last time-pos
		stamped bool
	}{
		{"playing", func(*Player) {}, true},
		{"paused since: the position stopped moving", func(p *Player) {
			p.onProperty("pause", []byte("true"))
		}, false},
		{"resumed since: it moves on from the resume", func(p *Player) {
			p.onProperty("pause", []byte("true"))
			p.onProperty("pause", []byte("false"))
		}, false},
		{"moved since by a seek", func(p *Player) { p.pos = 40 }, false},
		{"no time-pos for a while", func(p *Player) { p.timePos.at = time.Now().Add(-2 * posFresh) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(Config{Publish: func(string, any) {}})
			p.active = true
			p.handle(message{Event: "file-loaded"})
			before := time.Now()
			p.onProperty("time-pos", []byte("12.3"))
			after := time.Now()
			time.Sleep(30 * time.Millisecond)
			tt.do(p)

			st := p.status()
			if !tt.stamped {
				// no stamp: a client takes the time it received the status
				assert.Zero(t, st.At)
				return
			}
			require.Equal(t, StatePlaying, st.State)
			assert.GreaterOrEqual(t, st.At, before.UnixMilli())
			assert.LessOrEqual(t, st.At, after.UnixMilli())
		})
	}
}

// A restart reloads the track at the position it had; the old process's
// time-pos no longer dates it.
func TestStatusAtDoesntSurviveARestart(t *testing.T) {
	t.Setenv("FAKE_MPV_STALL_MS", "1")
	dir := t.TempDir()
	p := New(Config{Binary: os.Args[0], Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 30}}, 0, Origin{Kind: "track"}))
	require.NoError(t, p.do(ctx, func(context.Context) error {
		p.handle(message{Event: "file-loaded"})
		p.onProperty("pause", []byte("false"))
		p.onProperty("time-pos", []byte("12"))
		require.NotZero(t, p.status().At, "dated before the restart")
		require.NoError(t, p.restart(ctx))
		assert.InDelta(t, 12, p.pos, 0.001, "reloaded where it was")
		assert.Zero(t, p.status().At)
		return nil
	}))
}

// A new speed changes how the position moves on, so the old stamp dates nothing.
func TestStatusAtDoesntSurviveASpeedChange(t *testing.T) {
	p := New(Config{Publish: func(string, any) {}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.do(ctx, func(context.Context) error {
		p.active = true
		p.handle(message{Event: "file-loaded"})
		p.onProperty("time-pos", []byte("12"))
		require.NotZero(t, p.status().At)
		return nil
	}))
	o := DefaultOptions()
	o.Speed = 1.5
	require.NoError(t, p.Configure(ctx, o))
	require.NoError(t, p.do(ctx, func(context.Context) error {
		assert.Zero(t, p.status().At)
		return nil
	}))
}
