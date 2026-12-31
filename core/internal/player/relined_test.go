package player

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type askedResolver struct {
	stream Stream
	asked  *atomic.Int32
}

func (r askedResolver) Stream(context.Context, source.Ref) (Stream, error) {
	r.asked.Add(1)
	return r.stream, nil
}

// The playing track's copy can be deleted: it plays on from the open file
// with its gain, and a reload asks for it again.
func TestTheDeletedFileOfThePlayingTrack(t *testing.T) {
	for _, tt := range []struct {
		name    string
		deleted bool
	}{{"file gone", true}, {"file there", false}} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useNull(t)
				dir := t.TempDir()
				a := filepath.Join(dir, "a.wav")
				writeWAV(t, a, 20)
				gain := -12.0
				resolver := askedResolver{Stream{URL: a, GainDB: &gain}, new(atomic.Int32)}
				opts := DefaultOptions()
				opts.ReplayGain = "track"
				p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "mpv.sock"), Resolver: resolver,
					Options: opts, Publish: func(string, any) {}})
				ctx := run(t, context.Background(), p)
				require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{Kind: "adhoc"}))
				require.Eventually(t, func() bool {
					st, err := p.Status(ctx)
					return err == nil && st.Position > 0.2
				}, testenv.Wait, 20*time.Millisecond)
				if tt.deleted {
					require.NoError(t, os.Remove(a))
				}
				require.NoError(t, p.StreamReady(ctx, tracks("a")[0].Ref()))
				opts.ReplayGain = "album"
				require.NoError(t, p.Configure(ctx, opts))
				require.NoError(t, p.do(ctx, func(context.Context) error {
					assert.Equal(t, gain, p.gain)
					return nil
				}))
				before, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Eventually(t, func() bool {
					st, err := p.Status(ctx)
					return err == nil && st.State == StatePlaying && st.Position > before.Position+0.3
				}, testenv.Wait, 20*time.Millisecond, "it plays on")

				asked := resolver.asked.Load()
				require.NoError(t, p.do(ctx, func(ctx context.Context) error {
					if err := p.loadCurrent(ctx, 1, true); !errors.Is(err, errLoading) {
						return err
					}
					return nil
				}))
				if tt.deleted {
					assert.Eventually(t, func() bool { return resolver.asked.Load() > asked }, testenv.Wait, 5*time.Millisecond)
				} else {
					assert.Equal(t, asked, resolver.asked.Load())
				}
			})
		})
	}
}

// A resolver whose copy, at -12, is asked for again once its file is deleted.
type deletedResolver struct {
	dir         string
	fails, bare bool
}

func (r deletedResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	gain := -12.0
	path := filepath.Join(r.dir, ref.ID)
	if !fileGone(path) {
		return Stream{URL: path, GainDB: &gain}, nil
	}
	if r.fails {
		return Stream{}, errors.New("server unreachable")
	}
	if r.bare {
		return Stream{URL: path + ".new"}, nil
	}
	return Stream{URL: path + ".new", GainDB: &gain}, nil
}

// A deleted copy is never lined up, also when the playing track is its own
// next, and its gain holds until the new stream brings one.
func TestADeletedCopyIsNotLinedUp(t *testing.T) {
	for _, tt := range []struct {
		name  string
		queue []string
		// later turns repeat all on after the deletion, not before.
		later, fails, bare bool
	}{
		{name: "two tracks, repeat all", queue: []string{"a", "b"}},
		{name: "one track, repeat all turned on after", queue: []string{"a"}, later: true},
		{name: "one track, repeat all", queue: []string{"a"}},
		{name: "one track, the lookup fails", queue: []string{"a"}, fails: true},
		{name: "one track, the new stream has no gain", queue: []string{"a"}, bare: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newGlideRig(t, time.Millisecond)
				dir := t.TempDir()
				for _, id := range tt.queue {
					require.NoError(t, os.WriteFile(filepath.Join(dir, id), nil, 0o600))
				}
				r.p.cfg.Resolver = deletedResolver{dir, tt.fails, tt.bare}
				a := filepath.Join(dir, "a")
				r.play(t, tt.queue...)
				if !tt.later {
					require.NoError(t, r.p.SetRepeat(r.ctx, RepeatAll))
				}
				loads := len(r.loads(a))

				require.NoError(t, os.Remove(a))
				require.NoError(t, r.p.StreamReady(r.ctx, tracks("a")[0].Ref()))
				if tt.later {
					require.NoError(t, r.p.SetRepeat(r.ctx, RepeatAll))
				}
				if len(tt.queue) > 1 {
					require.NoError(t, r.p.do(r.ctx, func(context.Context) error { r.p.onStartFile(r.p.nextEntry); return nil }))
				}
				if !tt.fails {
					require.Eventually(t, func() bool { return len(r.loads(a+".new")) > 0 }, testenv.Wait, 5*time.Millisecond)
				}
				require.NoError(t, r.p.do(r.ctx, func(context.Context) error { return nil }))
				assert.Len(t, r.loads(a), loads, "the deleted file")

				if len(tt.queue) == 1 {
					opts := DefaultOptions()
					opts.ReplayGain = "album"
					require.NoError(t, r.p.Configure(r.ctx, opts))
					require.NoError(t, r.p.do(r.ctx, func(context.Context) error {
						assert.Equal(t, -12.0, r.p.gain)
						return nil
					}))
				}
			})
		})
	}
}

// copyResolver has the server's stream until the copy exists; its first lookup
// of b answers only when released.
type copyResolver struct {
	copied           *atomic.Bool
	entered, release chan struct{}
	asked            *atomic.Int32
}

func (r copyResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	if ref.ID != "b" {
		return Stream{URL: "/" + ref.ID}, nil
	}
	url := "/b-stream"
	if r.copied.Load() {
		url = "/b-copy"
	}
	if r.asked.Add(1) == 1 {
		close(r.entered)
		<-r.release
	}
	return Stream{URL: url}, nil
}

// A copy that arrives while the next track is still looked up is used, though
// the lookup began before it existed.
func TestACopyReadyDuringTheLookupIsUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGlideRig(t, time.Millisecond)
		res := copyResolver{new(atomic.Bool), make(chan struct{}), make(chan struct{}), new(atomic.Int32)}
		r.p.cfg.Resolver = res
		r.play(t, "a", "b")
		<-res.entered

		res.copied.Store(true)
		require.NoError(t, r.p.StreamReady(r.ctx, tracks("b")[0].Ref()))
		close(res.release)

		require.Eventually(t, func() bool { return len(r.loads("/b-copy")) == 1 }, testenv.Wait, 5*time.Millisecond)
		assert.Empty(t, r.loads("/b-stream"), "the outdated stream is never lined up")
	})
}
