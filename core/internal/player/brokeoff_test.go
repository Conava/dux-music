package player

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// endCurrent has playingMPV's current file end, and moves on to the one lined
// up, which the fake doesn't do by itself.
func endCurrent(ctx context.Context, p *Player, reason string) error {
	return endWith(ctx, p, reason, "loading failed")
}

func endWith(ctx context.Context, p *Player, reason, fileError string) error {
	next := p.nextEntry
	p.handle(message{Event: "end-file", EntryID: p.curEntry, Reason: reason, FileError: fileError})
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
		// endsWith is the error the second end comes with, instead of just ending.
		endsWith string
		act      func(context.Context, *Player) error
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
		{name: "it can't be sought in", url: "https://server/unseekable-a", at: 20, plays: "a", from: 48, state: StatePlaying, loads: 2},
		{name: "it can't be sought in and there is no rest", url: "https://server/unseekable-a", at: 40, ends: true,
			endsWith: "no audio or video data played", plays: "b", state: StatePlaying, loads: 2},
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
					if tt.endsWith == "" {
						end("eof")
					} else {
						require.NoError(t, p.do(ctx, func(ctx context.Context) error {
							return endWith(ctx, p, "error", tt.endsWith)
						}))
					}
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
				if tt.plays == "a" && strings.Contains(url, "unseekable") {
					assert.False(t, st.Seekable, "forced for mpv only")
				}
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

// mpv itself reaches the rest of a stream without ranges.
func TestMPVGoesOnWithABrokenStreamItCantSeekIn(t *testing.T) {
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	path := filepath.Join(t.TempDir(), "song.wav")
	writeWAV(t, path, 16)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" && asked.Add(1) == 1 {
			_, _ = w.Write(data[:len(data)/4])
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"},
		Resolver: pathResolver{"a": server.URL + "/a", "b": server.URL + "/b"}, Publish: func(string, any) {}})
	ctx := run(t, t.Context(), p)
	list := tracks("a", "b")
	list[0].Duration, list[1].Duration = 16, 16
	require.NoError(t, p.Play(ctx, list, 0, Origin{}))

	require.Eventually(t, func() bool {
		st, err := p.Status(ctx)
		require.NoError(t, err)
		require.Equal(t, "a", st.Track.ID, "the next song took over")
		return st.Position > 7
	}, testenv.Wait, 20*time.Millisecond)
	assert.EqualValues(t, 2, asked.Load())
}
