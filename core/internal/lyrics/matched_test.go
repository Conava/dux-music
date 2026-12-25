package lyrics

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// player is a service with one server track whose lyrics run 0.9 s early, and
// the steps a test drives: the server's answer, the audio, what is shown.
type player struct {
	*Service
	track  source.Track
	starts []float64

	mu       sync.Mutex
	here     bool // the audio copy
	decodes  int
	broken   error                    // what decoding gives
	onLookup func()                   // runs as the server is asked
	lyrics   func() *duxlyrics.Lyrics // what it answers
	shown    []float64                // the first line's start in every ready event
}

func newPlayer(t *testing.T, cacheDir, dataDir string) *player {
	p := &player{track: source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a", Duration: 44},
		starts: wordRhythm(rand.New(rand.NewPCG(9, 9)), 1, 40), onLookup: func() {}}
	p.lyrics = func() *duxlyrics.Lyrics { return &byWords("", p.starts).Lyrics }
	p.Service = quietService(t, dataDir, func(_ string, data any) {
		if ev, ok := data.(Event); ok && ev.State == "ready" {
			p.mu.Lock()
			defer p.mu.Unlock()
			at := -1.0
			if len(ev.Result.Synced) > 0 {
				at = float64(ev.Result.Synced[0].Start)
			}
			p.shown = append(p.shown, at)
		}
	}, nil)
	p.cfg.CacheDir = cacheDir
	p.client = p.newClient(p.cacheDir())
	p.cfg.Libraries = libs{"srv": lyricsLib{p: p}}
	p.cfg.AudioTiming = func() bool { return true }
	p.cfg.AudioFile = func(context.Context, source.Ref) (string, bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return "/x", p.here
	}
	p.cfg.Decode = func(_ context.Context, _ string, read func(io.Reader) error) error {
		p.mu.Lock()
		p.decodes++
		err := p.broken
		p.mu.Unlock()
		if err != nil {
			return err
		}
		return read(bytes.NewReader(stereo(later(p.starts, 0.9), nil, 44)))
	}
	return p
}

type lyricsLib struct {
	serverLib
	p *player
}

func (l lyricsLib) Lyrics(context.Context, string) (*duxlyrics.Lyrics, error) {
	l.p.onLookup()
	return l.p.lyrics(), nil
}

// arrives puts the audio copy there and tells the service, as the cache does.
func (p *player) arrives() {
	p.mu.Lock()
	p.here = true
	p.mu.Unlock()
	p.Buffered(context.Background(), p.track)
}

// play makes the track the playing one and waits for its lyrics.
func (p *player) play() {
	p.TrackChanged(&p.track)
	p.work.Wait()
}

// timings is what was shown, in turn: "early" as the source times it,
// "matched" as it is sung.
func (p *player) timings(t *testing.T) []string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, at := range p.shown {
		switch off := at - p.starts[0]; {
		case off > -0.001 && off < 0.001:
			out = append(out, "early")
		case off > 0.86 && off < 0.94:
			out = append(out, "matched")
		default:
			out = append(out, "wrong")
		}
	}
	return out
}

// Whenever the playing track's audio arrives, its lyrics are matched to it
// once, and shown again only for that.
func TestLyricsAreMatchedWheneverTheAudioArrives(t *testing.T) {
	tests := []struct {
		name string
		run  func(p *player)
		want []string
	}{
		{"before the lookup", func(p *player) { p.arrives(); p.play() }, []string{"early", "matched"}},
		{"during the lookup", func(p *player) {
			asked := false
			p.onLookup = func() {
				if !asked {
					asked = true
					p.arrives()
				}
			}
			p.play()
		}, []string{"early", "matched"}},
		{"long after the lookup", func(p *player) { p.play(); p.arrives() }, []string{"early", "matched"}},
		{"twice, as for a track that is also kept", func(p *player) {
			p.play()
			p.arrives()
			p.Stored(context.Background(), p.track)
			p.Buffered(context.Background(), p.track)
		}, []string{"early", "matched"}},
		{"for the next track, before it plays", func(p *player) {
			p.NextChanged(&p.track)
			p.work.Wait()
			p.arrives()
			p.play()
		}, []string{"matched"}},
		{"and the timing was right already", func(p *player) {
			right := byWords("", later(p.starts, 0.9))
			p.lyrics = func() *duxlyrics.Lyrics { return &right.Lyrics }
			p.play()
			p.arrives()
		}, []string{"matched"}},
		{"for lyrics the user chose", func(p *player) {
			_ = p.Choose(context.Background(), p.track.Ref(), ServerSource)
			p.play()
			p.arrives()
		}, []string{"early"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPlayer(t, t.TempDir(), t.TempDir())
			tt.run(p)
			p.work.Wait()
			assert.Equal(t, tt.want, p.timings(t))
			assert.LessOrEqual(t, p.decodes, 1, "the audio is read once")
			assert.Empty(t, p.picking)
			assert.Empty(t, p.arrived)
		})
	}
}

// Audio that arrives after the sources answered and before the pick is shown
// is not missed, and the pick without it isn't shown.
func TestSettleHearsAudioThatArrivesLate(t *testing.T) {
	p := newPlayer(t, t.TempDir(), t.TempDir())
	var used []float64
	p.Service.mu.Lock()
	p.beginLocked(key(&p.track))
	p.Service.mu.Unlock()
	p.settle(context.Background(), p.client, p.track, func(best *duxlyrics.Result) {
		used = append(used, float64(best.Synced[0].Start)-p.starts[0])
		if len(used) == 1 {
			p.arrives()
		}
	})
	require.Len(t, used, 2)
	assert.InDelta(t, 0, used[0], 0.001)
	assert.InDelta(t, 0.9, used[1], 0.04)
}

// A track played before shows its matched lyrics at once: after a restart, with
// no audio and offline, or with sources that have less to say than before.
func TestSecondPlayShowsTheMatchAtOnce(t *testing.T) {
	tests := []struct {
		name string
		then func(t *testing.T, p *player)
	}{
		{"no audio", func(*testing.T, *player) {}},
		{"offline, the answers gone", func(t *testing.T, p *player) {
			online = func() bool { return false }
			t.Cleanup(func() { online = func() bool { return true } })
			require.NoError(t, os.RemoveAll(p.cacheDir()))
			p.lyrics = func() *duxlyrics.Lyrics { return &duxlyrics.Lyrics{} }
		}},
		{"with audio, nothing to read again", func(_ *testing.T, p *player) { p.here = true }},
		{"with audio, the source lost its words", func(t *testing.T, p *player) {
			require.NoError(t, os.RemoveAll(p.cacheDir()))
			p.lyrics = func() *duxlyrics.Lyrics { return &duxlyrics.Lyrics{Plain: "text"} }
			p.here = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache, data := t.TempDir(), t.TempDir()
			first := newPlayer(t, cache, data)
			first.here = true
			first.play()
			require.Equal(t, []string{"early", "matched"}, first.timings(t))

			second := newPlayer(t, cache, data)
			tt.then(t, second)
			second.play()
			assert.Equal(t, []string{"matched"}, second.timings(t))
			assert.Zero(t, second.decodes)
			list, err := second.Choices(context.Background(), second.track.Ref())
			require.NoError(t, err)
			require.NotNil(t, list.Auto)
			assert.Equal(t, MatchSure, list.Auto.Match, "the menu says what was done")
			assert.InDelta(t, 0.9, list.Auto.Seconds, 0.04)
		})
	}
}

func TestWhatIsRememberedAboutATracksAudio(t *testing.T) {
	s := testenv.NewSteps(t)
	p := newPlayer(t, t.TempDir(), t.TempDir())
	p.here = true
	p.play()

	s.Step("the fit and the pick stay as long as the track is played")
	dir := filepath.Join(p.cfg.CacheDir, "lyrics-fit")
	old := time.Now().Add(-fitMaxAge + time.Hour)
	entries, err := os.ReadDir(dir)
	require.NoError(s, err)
	require.Len(s, entries, 2, "the fit and the pick")
	for _, e := range entries {
		require.NoError(s, os.Chtimes(filepath.Join(dir, e.Name()), old, old))
	}
	_, ok := p.matchedFor(p.track)
	require.True(s, ok)
	info, err := os.Stat(p.fitPath(p.matchedName(p.track)))
	require.NoError(s, err)
	assert.WithinDuration(s, time.Now(), info.ModTime(), time.Minute)

	s.Step("another order of sources picks anew")
	_, err = p.providers.set([]Provider{{ID: string(duxlyrics.KuGou)}, {ID: ServerSource, Enabled: true}, {ID: string(duxlyrics.LRCLIB), Enabled: true}})
	require.NoError(s, err)
	_, ok = p.matchedFor(p.track)
	assert.False(s, ok)

	s.Step("audio that can't be read is not read again on the next play")
	bad := newPlayer(t, t.TempDir(), t.TempDir())
	bad.here, bad.broken = true, errors.New("no decoder")
	bad.play()
	bad.TrackChanged(nil)
	bad.warm, bad.decided = nil, nil
	bad.play()
	assert.Equal(s, 1, bad.decodes)
	assert.NotContains(s, bad.timings(t), "matched")
}

// The song menu can be opened after the copy arrived and before the matching
// started. What it says Automatic did has to be what shows.
func TestTheMenuShowsWhatItMatched(t *testing.T) {
	tests := []struct {
		name          string
		before, after func(p *player)
		want          []string
	}{
		{"the playing track", (*player).play, func(*player) {}, []string{"early", "matched"}},
		{"the next track", func(p *player) {
			p.NextChanged(&p.track)
			p.work.Wait()
		}, (*player).play, []string{"matched"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPlayer(t, t.TempDir(), t.TempDir())
			tt.before(p)
			p.mu.Lock()
			p.here = true
			p.mu.Unlock()
			list, err := p.Choices(context.Background(), p.track.Ref())
			require.NoError(t, err)
			require.NotNil(t, list.Auto)
			require.Equal(t, MatchSure, list.Auto.Match)
			p.arrives()
			p.work.Wait()
			tt.after(p)
			assert.Equal(t, tt.want, p.timings(t))
		})
	}
}
