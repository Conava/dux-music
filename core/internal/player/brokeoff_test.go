package player

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// endCurrent has playingMPV's current file end, and moves on to the one lined
// up, which the fake doesn't do by itself.
func endCurrent(ctx context.Context, p *Player, reason string) error {
	next := p.nextEntry
	p.handle(message{Event: "end-file", EntryID: p.curEntry, Reason: reason, FileError: "loading failed"})
	if next == 0 || p.endedInto != next {
		return nil
	}
	p.handle(message{Event: "start-file", EntryID: next})
	p.handle(message{Event: "file-loaded"})
	return p.seek(ctx, 0, false, false)
}

// A server that breaks a song off is asked for the rest, and again for a while
// if it is away. mpv reports both as events only.
func TestASongAServerBrokeOffGoesOn(t *testing.T) {
	for _, tt := range []struct {
		name string
		url  string
		at   float64
		// away is how long every load of a fails after it; ends has them end at
		// once instead.
		away time.Duration
		ends bool
		act  func(context.Context, *Player) error
		// plays is what is current after 30 s, at at least from.
		plays string
		from  float64
		state State
		loads int
		codes []string
	}{
		{name: "it answers again at once", at: 20, plays: "a", from: 48, state: StatePlaying, loads: 2},
		{name: "it is away for a moment", at: 20, away: 5 * time.Second, plays: "a", from: 40, state: StatePlaying},
		{name: "it stays away", at: 20, away: time.Hour, plays: "b", state: StatePlaying, codes: []string{"trackFailed"}},
		{name: "the song is shorter than its library says", at: 40, ends: true, plays: "b", state: StatePlaying, loads: 2},
		{name: "the song was as good as over", at: 55, plays: "b", from: 28, state: StatePlaying, loads: 1},
		{name: "it can't be sought, so it would start again from 0", url: "https://server/unseekable-a", at: 20, plays: "b", from: 28, state: StatePlaying, loads: 1},
		{name: "a file", url: "/music/a.flac", at: 20, plays: "b", from: 28, state: StatePlaying, loads: 1},
		{name: "sought while it is away", at: 20, away: 5 * time.Second, plays: "a", from: 50, state: StatePlaying,
			act: func(ctx context.Context, p *Player) error { return p.Seek(ctx, 30, false) }},
		{name: "paused while it is away", at: 20, away: 5 * time.Second, plays: "a", from: 19, state: StatePaused,
			act: func(ctx context.Context, p *Player) error { return p.Toggle(ctx) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				url := tt.url
				if url == "" {
					url = "https://server/a"
				}
				dir := t.TempDir()
				log := filepath.Join(dir, "commands")
				h := &heard{}
				p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": url, "b": "/music/b.flac"}, Publish: h.publish})
				useFake(p, playingMPV(log))
				ctx := run(t, t.Context(), p)
				list := tracks("a", "b")
				list[0].Duration, list[1].Duration = fakeDuration, fakeDuration
				require.NoError(t, p.Play(ctx, list, 0, Origin{}))
				if strings.Contains(url, "unseekable") {
					time.Sleep(time.Duration(tt.at) * time.Second)
				} else {
					require.NoError(t, p.Seek(ctx, tt.at-1, false))
					time.Sleep(time.Second)
				}
				end := func(reason string) {
					require.NoError(t, p.do(ctx, func(context.Context) error {
						if !p.active || p.queue.Index() != 0 {
							return nil
						}
						return endCurrent(ctx, p, reason)
					}))
				}
				end("eof")
				start := time.Now()
				if tt.ends {
					time.Sleep(50 * time.Millisecond)
					end("eof")
				}
				acted := tt.act == nil
				for time.Since(start) < 30*time.Second {
					time.Sleep(20 * time.Millisecond)
					if time.Since(start) < tt.away {
						end("error")
					}
					if !acted && time.Since(start) > time.Second {
						acted = true
						require.NoError(t, tt.act(ctx, p))
					}
				}
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.plays, st.Track.ID)
				assert.Equal(t, tt.state, st.State)
				assert.GreaterOrEqual(t, st.Position, tt.from)
				assert.ElementsMatch(t, tt.codes, h.codes())
				if tt.loads > 0 {
					n := 0
					for _, u := range loads(t, log) {
						if strings.Contains(u, url) {
							n++
						}
					}
					assert.Equal(t, tt.loads, n)
				}
			})
		})
	}
}
