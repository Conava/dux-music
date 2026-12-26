package player

import (
	"context"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestUsableSpans(t *testing.T) {
	for name, tt := range map[string]struct {
		in   []Span
		want []Span
	}{
		"intro and outro":          {[]Span{{Start: 90, End: 100}, {Start: 0, End: 10}}, []Span{{Start: 0, End: 10}, {Start: 90, End: 100}}},
		"overlapping ones":         {[]Span{{Start: 10, End: 20}, {Start: 15, End: 30}}, []Span{{Start: 10, End: 30}}},
		"end past the track":       {[]Span{{Start: 90, End: 130}}, []Span{{Start: 90, End: 100}}},
		"start past the track":     {[]Span{{Start: 100, End: 130}}, nil},
		"under a second":           {[]Span{{Start: 10, End: 10.5}}, nil},
		"most of the track":        {[]Span{{Start: 0, End: 51}}, nil},
		"most of it together":      {[]Span{{Start: 0, End: 30}, {Start: 70, End: 100}}, nil},
		"another cut of the video": {[]Span{{Start: 0, End: 10, VideoDuration: 130}}, nil},
		"the same length, nearly":  {[]Span{{Start: 0, End: 10, VideoDuration: 101}}, []Span{{Start: 0, End: 10, VideoDuration: 101}}},
	} {
		assert.Equal(t, tt.want, usable(tt.in, 100), name)
	}
	assert.Nil(t, usable([]Span{{Start: 0, End: 10}}, 0), "unknown length")
}

// cutRig plays two tracks of 40 s on the built-in player; a has spans.
type cutRig struct {
	p   *Player
	ctx context.Context

	mu      sync.Mutex
	listens []Listen
	asked   []string
}

func newCutRig(t *testing.T, on bool, spans ...Span) *cutRig {
	t.Helper()
	useNull(t)
	dir := t.TempDir()
	res := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
	writeWAV(t, res["a"], 40)
	writeWAV(t, res["b"], 40)
	g := &cutRig{}
	o := DefaultOptions()
	o.SkipOfftopic = on
	g.p = New(Config{
		Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Options: o,
		Publish: func(topic string, data any) {
			if l, ok := data.(Listen); ok && topic == TopicListen && l.End != "" {
				g.mu.Lock()
				g.listens = append(g.listens, l)
				g.mu.Unlock()
			}
		},
		Offtopic: func(_ context.Context, t source.Track) []Span {
			g.mu.Lock()
			g.asked = append(g.asked, t.ID)
			g.mu.Unlock()
			if t.ID == "a" {
				return spans
			}
			return nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, g.p)
	g.ctx = ctx
	queue := []source.Track{{Library: "l", ID: "a", Title: "a", Duration: 40}, {Library: "l", ID: "b", Title: "b", Duration: 40}}
	require.NoError(t, g.p.Play(ctx, queue, 0, Origin{Kind: "adhoc"}))
	return g
}

// after lets d of playback pass.
func (g *cutRig) after(t *testing.T, d time.Duration) Status {
	t.Helper()
	time.Sleep(d)
	synctest.Wait()
	st, err := g.p.Status(g.ctx)
	require.NoError(t, err)
	return st
}

func (g *cutRig) first(t *testing.T) Listen {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	require.NotEmpty(t, g.listens)
	return g.listens[0]
}

func TestPartsWithoutMusicAreJumpedOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true, Span{Start: 0, End: 5}, Span{Start: 10, End: 20})
		assert.InDelta(t, 8, g.after(t, 3*time.Second).Position, 1, "the intro")
		st := g.after(t, 5*time.Second)
		assert.InDelta(t, 23, st.Position, 1, "the middle")
		assert.Equal(t, 0, st.Index)
		g.after(t, 20*time.Second)
		l := g.first(t)
		assert.Equal(t, EndPlayed, l.End)
		assert.InDelta(t, 25, l.Heard, 1.5, "what was jumped over was not heard")
		assert.True(t, l.Counted)
	})
}

func TestAnOutroEndsTheTrack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true, Span{Start: 25, End: 40})
		st := g.after(t, 28*time.Second)
		assert.Equal(t, 1, st.Index)
		l := g.first(t)
		assert.Equal(t, EndPlayed, l.End)
		assert.Equal(t, l.Duration, l.To, "played to the end, not left")
		assert.InDelta(t, 25, l.Heard, 1.5)
	})
}

func TestAPlaceSoughtInsideAPartIsLeftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true, Span{Start: 25, End: 40})
		g.after(t, time.Second)
		require.NoError(t, g.p.Seek(g.ctx, 30, false))
		st := g.after(t, 3*time.Second)
		assert.Equal(t, 0, st.Index)
		assert.InDelta(t, 33, st.Position, 1)

		require.NoError(t, g.p.Seek(g.ctx, 22, false))
		assert.Equal(t, 1, g.after(t, 5*time.Second).Index, "before it, the outro is skipped again")
	})
}

func TestSeekingToTheStartIsARestartAndSkipsTheIntroAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true, Span{Start: 0, End: 10})
		g.after(t, 3*time.Second)
		require.NoError(t, g.p.Seek(g.ctx, 0, false))
		assert.InDelta(t, 11, g.after(t, time.Second).Position, 1.5)
	})
}

func TestNothingIsAskedWhileCasting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true)
		g.after(t, time.Second)
		g.mu.Lock()
		g.asked = nil
		g.mu.Unlock()
		require.NoError(t, g.p.SetRemote(g.ctx, &fakeRemote{}, true))
		require.NoError(t, g.p.Play(g.ctx, []source.Track{{Library: "l", ID: "b", Title: "b", Duration: 40}}, 0, Origin{Kind: "adhoc"}))
		g.after(t, time.Second)
		g.mu.Lock()
		defer g.mu.Unlock()
		assert.Empty(t, g.asked)
	})
}

func TestMostOfATrackIsNeverCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, true, Span{Start: 0, End: 30})
		assert.InDelta(t, 3, g.after(t, 3*time.Second).Position, 1)
	})
}

func TestNothingIsAskedOrCutWhileOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newCutRig(t, false, Span{Start: 0, End: 10})
		assert.InDelta(t, 3, g.after(t, 3*time.Second).Position, 1)
		g.mu.Lock()
		assert.Empty(t, g.asked)
		g.mu.Unlock()

		o := DefaultOptions()
		o.SkipOfftopic = true
		require.NoError(t, g.p.Configure(g.ctx, o))
		assert.InDelta(t, 11, g.after(t, time.Second).Position, 1.5, "turned on, it applies to the playing track")

		o.SkipOfftopic = false
		require.NoError(t, g.p.Configure(g.ctx, o))
	})
}

// Runs real mpv (null output). Skipping the next track's intro must not cut
// off the track that is fading out.
func TestSkippingAnIntroKeepsTheFadeOfThePreviousTrack(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
	writeWAV(t, res["a"], 8)
	writeWAV(t, res["b"], 40)
	for _, tt := range []struct {
		name string
		late bool
	}{{"known before the fade", false}, {"answered once the fade runs", true}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answer := make(chan struct{})
			if !tt.late {
				close(answer)
			}
			opts := DefaultOptions()
			opts.Crossfade, opts.SkipOfftopic = 3, true
			p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: opts,
				Offtopic: func(ctx context.Context, track source.Track) []Span {
					if track.ID != "b" {
						return nil
					}
					select {
					case <-answer:
					case <-ctx.Done():
						return nil
					}
					return []Span{{Start: 0, End: 10}}
				}})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run(t, ctx, p)
			require.NoError(t, p.Play(ctx, []source.Track{
				{Library: "l", ID: "a", Title: "a", Album: "x", Duration: 8},
				{Library: "l", ID: "b", Title: "b", Album: "y", Duration: 40},
			}, 0, Origin{Kind: "adhoc"}))

			state := func() (fading bool, st Status) {
				_ = p.do(ctx, func(context.Context) error {
					fading, st = p.xf != nil && p.xf.out != nil, p.status()
					return nil
				})
				return fading, st
			}
			require.Eventually(t, func() bool { fading, _ := state(); return fading }, testenv.Wait, 5*time.Millisecond)
			if tt.late {
				close(answer)
			}
			var fading bool
			require.Eventually(t, func() bool {
				var st Status
				fading, st = state()
				return st.Index == 1 && st.Position >= 10
			}, testenv.Wait, 5*time.Millisecond, "the intro wasn't skipped")
			assert.True(t, fading, "the previous track was cut off")
		})
	}
}
