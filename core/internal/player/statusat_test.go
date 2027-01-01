package player

import (
	"context"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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

// A restart reloads the track at the position it had, a new speed changes how
// the position moves on and a pause stops it: the old time-pos dates none.
func TestARestartOrNewSpeedDropsTheStamp(t *testing.T) {
	s := testenv.NewSteps(t)
	dir := t.TempDir()
	p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	useStalling(p, 0)
	ctx := run(t, context.Background(), p)
	require.NoError(s, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 30}}, 0, Origin{Kind: "track"}))
	do := func(f func(context.Context)) {
		s.Helper()
		require.NoError(s, p.do(ctx, func(ctx context.Context) error { f(ctx); return nil }))
	}
	dated := func(ctx context.Context) {
		p.handle(message{Event: "file-loaded"})
		p.onProperty("pause", []byte("false"))
		p.onProperty("time-pos", []byte("12"))
		require.NotZero(s, p.status().At, "dated by the time-pos")
	}

	s.Step("a restart reloads where it was, without the old process's stamp")
	do(func(ctx context.Context) {
		dated(ctx)
		require.NoError(s, p.restart(ctx))
		assert.InDelta(s, 12, p.pos, 0.001)
		assert.Zero(s, p.status().At)
	})

	// The command's own status goes out before the backend's pause event.
	s.Step("a resume drops it before the backend reports it")
	do(func(ctx context.Context) {
		dated(ctx)
		require.NoError(s, p.trySetProp(ctx, "pause", true))
		require.NoError(s, p.trySetProp(ctx, "pause", false))
		assert.Zero(s, p.status().At)
	})

	s.Step("a new speed drops it too")
	do(dated)
	o := DefaultOptions()
	o.Speed = 1.5
	require.NoError(s, p.Configure(ctx, o))
	do(func(context.Context) { assert.Zero(s, p.status().At) })
}

// A pause and a new speed leave the position undated, and its readers count on
// from a dated one, so the next time-pos goes out without waiting for a second
// of the song.
func TestTheTimePosAfterAResumeOrNewSpeedGoesOutAtOnce(t *testing.T) {
	s := testenv.NewSteps(t)
	dir := t.TempDir()
	var last Position
	p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")},
		Publish: func(_ string, data any) {
			if v, ok := data.(Position); ok {
				last = v
			}
		}})
	useStalling(p, 0)
	ctx := run(t, context.Background(), p)
	require.NoError(s, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 30}}, 0, Origin{Kind: "track"}))
	do := func(f func(context.Context)) {
		s.Helper()
		require.NoError(s, p.do(ctx, func(ctx context.Context) error { f(ctx); return nil }))
	}
	timePos := func(pos string) { p.onProperty("time-pos", []byte(pos)) }
	passedOn := func(pos float64) {
		s.Helper()
		assert.Equal(s, pos, last.Position)
		assert.True(s, last.Playing)
	}
	do(func(context.Context) {
		p.handle(message{Event: "file-loaded"})
		p.onProperty("pause", []byte("false"))
		timePos("12")
	})

	s.Step("a resume by command, before the backend reports it")
	do(func(ctx context.Context) {
		require.NoError(s, p.trySetProp(ctx, "pause", true))
		require.NoError(s, p.trySetProp(ctx, "pause", false))
		p.publishStatus()
		timePos("12.1")
		passedOn(12.1)
	})

	s.Step("a resume the backend reports by itself")
	do(func(context.Context) {
		p.onProperty("pause", []byte("true"))
		p.onProperty("pause", []byte("false"))
		timePos("12.2")
		passedOn(12.2)
	})

	s.Step("a new speed")
	o := DefaultOptions()
	o.Speed = 1.5
	require.NoError(s, p.Configure(ctx, o))
	do(func(context.Context) {
		timePos("12.3")
		passedOn(12.3)
	})
}
