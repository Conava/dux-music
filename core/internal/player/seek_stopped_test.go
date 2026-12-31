package player

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A stopped player that has a current track (a restored queue) takes a seek:
// the position moves, nothing starts, and a later play begins there.
func TestSeekWhileStopped(t *testing.T) {
	track := []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 100}}
	cases := map[string]struct {
		saved    float64
		to       float64
		relative bool
		want     float64
	}{
		"absolute":              {saved: 10, to: 40, want: 40},
		"relative from restore": {saved: 10, to: 5, relative: true, want: 15},
		"relative back":         {saved: 10, to: -4, relative: true, want: 6},
		"past the end":          {saved: 10, to: 500, want: 99},
		"exactly the end":       {saved: 10, to: 100, want: 99},
		"before the start":      {saved: 10, to: -3, want: 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := New(Config{})
			p.queue.Replace(track, 0, Origin{Kind: "adhoc"})
			p.pos = c.saved

			require.NoError(t, p.seek(context.Background(), c.to, c.relative, false))

			st := p.status()
			assert.Equal(t, StateStopped, st.State, "a seek doesn't start playback")
			assert.Equal(t, c.want, st.Position)
		})
	}

	t.Run("asked before the load, kept by a stop", func(t *testing.T) {
		p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv")})
		p.active, p.loaded = true, false
		require.NoError(t, p.seek(context.Background(), 9, false, false))
		p.onProperty("time-pos", []byte("0"))
		p.stop(context.Background())
		assert.Equal(t, 9.0, p.status().Position)
	})
	t.Run("play starts where it landed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			useNull(t)
			dir := t.TempDir()
			wav := filepath.Join(dir, "a.wav")
			writeWAV(t, wav, 30)
			rec := &recorder{}
			p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": wav}, Publish: rec.publish})
			p.queue.Replace([]source.Track{{Library: "l", ID: "a", Title: "a", Duration: 30}}, 0, Origin{Kind: "adhoc"})
			ctx := run(t, context.Background(), p)

			require.NoError(t, p.Seek(ctx, 20, false))
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.Equal(t, StateStopped, st.State)
			assert.Equal(t, 20.0, st.Position)
			assert.True(t, rec.saw(func(s Status) bool { return s.State == StateStopped && s.Position == 20 }), "the seek is published")

			require.NoError(t, p.Resume(ctx))
			require.Eventually(t, func() bool {
				return rec.saw(func(s Status) bool { return s.State == StatePlaying && !s.Loading && s.Position >= 20 })
			}, testenv.Wait, 20*time.Millisecond, "play did not start at the seek")
			assert.False(t, rec.saw(func(s Status) bool { return s.State == StatePlaying && s.Position < 19 }))
		})
	})
	t.Run("nothing queued", func(t *testing.T) {
		p := New(Config{})
		assert.EqualError(t, p.seek(context.Background(), 5, false, false), "nothing is playing")
	})
}
