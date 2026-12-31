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
)

// quiet are the ways playback is asked to be quiet while it isn't stopped by
// the end of the queue.
var quiet = map[string]func(context.Context, *Player) error{
	"pause":                func(ctx context.Context, p *Player) error { return p.Pause(ctx) },
	"play/pause":           func(ctx context.Context, p *Player) error { return p.Toggle(ctx) },
	"stop":                 func(ctx context.Context, p *Player) error { return p.Stop(ctx) },
	"headphones unplugged": func(ctx context.Context, p *Player) error { return p.PauseDisconnected(ctx) },
	"the sleep timer": func(ctx context.Context, p *Player) error {
		if err := p.SetSleep(ctx, SleepTimer, 5*time.Second); err != nil {
			return err
		}
		time.Sleep(6 * time.Second)
		return nil
	},
}

func TestATrackStillLoadingStaysQuietWhenAskedTo(t *testing.T) {
	for name, act := range quiet {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				res := newGate(wavs(t, 300, "a", "b"), "b")
				p, ctx := startBuiltinPlayer(t, res)
				require.NoError(t, p.Play(ctx, tracks("a", "b"), 0, Origin{}))
				go func() { _ = p.Jump(ctx, 1) }()
				time.Sleep(time.Second)
				require.NoError(t, act(ctx, p))
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.NotEqual(t, StatePlaying, st.State)
				assert.Equal(t, SleepOff, st.Sleep.Mode)
				close(res.release)
				time.Sleep(5 * time.Second)
				st, err = p.Status(ctx)
				require.NoError(t, err)
				assert.NotEqual(t, StatePlaying, st.State, "once it had loaded")
				assert.Zero(t, st.Position)
			})
		})
	}
}

// newLists are the ways a new list starts.
var newLists = []func(context.Context, *Player, ...string) error{
	func(ctx context.Context, p *Player, ids ...string) error {
		return p.Play(ctx, tracks(ids...), 0, Origin{})
	},
	func(ctx context.Context, p *Player, ids ...string) error {
		var refs []source.Ref
		for _, tr := range tracks(ids...) {
			refs = append(refs, tr.Ref())
		}
		return p.PlayRefs(ctx, refs, 0, Origin{}, false, func(context.Context, []source.Ref) ([]source.Track, int) { return tracks(ids...), 0 })
	},
	func(ctx context.Context, p *Player, ids ...string) error {
		return p.PlayFeed(ctx, &awayFeed{first: ids}, Origin{}, StartPlaying)
	},
}

// Whoever starts something after that wants to hear what they asked for before.
func TestAPlayStillFetchingItsListPlaysOnceQuietIsOver(t *testing.T) {
	for name, act := range map[string]func(context.Context, *Player) error{
		"play":         func(ctx context.Context, p *Player) error { return p.Resume(ctx) },
		"play/pause":   func(ctx context.Context, p *Player) error { return p.Toggle(ctx) },
		"another song": func(ctx context.Context, p *Player) error { return p.Jump(ctx, 1) },
	} {
		for _, again := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b", "c"))
					require.NoError(t, p.Play(ctx, tracks("a", "c"), 0, Origin{}))
					given := p.Given(ctx)
					require.NoError(t, p.Pause(ctx))
					require.NoError(t, act(p.Given(ctx), p))
					want := StatePlaying
					if again {
						require.NoError(t, p.Pause(ctx))
						want = StatePaused
					}
					require.NoError(t, p.Play(given, tracks("b"), 0, Origin{}))
					time.Sleep(time.Second)
					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, want, st.State)
				})
			})
		}
	}
}

// A pause that is still fading out holds for a stream that fails meanwhile.
func TestAPauseFadingOutHoldsForAStreamAskedForAgain(t *testing.T) {
	for name, fail := range map[string]func(context.Context, *Player, Item){
		"asked for again": func(ctx context.Context, p *Player, _ Item) { p.reopen(ctx) },
		"given up":        func(ctx context.Context, p *Player, it Item) { p.giveUpOn(ctx, it) },
		"a copy":          func(ctx context.Context, p *Player, it Item) { p.leaveCopy(ctx, it, Stream{Copy: &it.Track}, false) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := New(Config{Socket: filepath.Join(t.TempDir(), "mpv.sock"), Resolver: pathResolver{"a": "https://server/a", "lb": "/music/b.flac"}, Publish: func(string, any) {}})
				p.opts.FadePause = true
				useFake(p, playingMPV(""))
				ctx := run(t, t.Context(), p)
				require.NoError(t, p.Play(ctx, serverTracks("a", "lb"), 0, Origin{}))
				time.Sleep(time.Second)
				require.NoError(t, p.Pause(ctx))
				require.NoError(t, p.do(ctx, func(ctx context.Context) error {
					require.Negative(t, p.rampDir)
					it, _ := p.queue.Current()
					fail(ctx, p, it)
					return nil
				}))
				time.Sleep(3 * time.Second)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StatePaused, st.State)
			})
		})
	}
}

// A list may take long to fetch. What is asked for meanwhile is newer than the
// play and holds; what was asked for before it isn't.
func TestAPlayStillFetchingItsListStaysQuietWhenAskedTo(t *testing.T) {
	for name, act := range quiet {
		for i := range 2 * len(newLists) {
			start, playing := newLists[i/2], i%2 == 0
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p, ctx := startBuiltinPlayer(t, wavs(t, 300, "a", "b"))
					require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
					if !playing {
						require.NoError(t, p.Stop(ctx))
					}
					if !playing && name == "play/pause" {
						return // it means play then
					}
					given := p.Given(ctx)
					require.NoError(t, act(ctx, p))
					require.NoError(t, start(given, p, "b"))
					time.Sleep(5 * time.Second)
					st, err := p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, StatePaused, st.State)
					assert.Equal(t, "b", st.Track.ID)

					require.NoError(t, p.PlayShuffled(p.Given(ctx), tracks("a"), Origin{}, StartPlaying))
					st, err = p.Status(ctx)
					require.NoError(t, err)
					assert.Equal(t, StatePlaying, st.State)
				})
			})
		}
	}
}
