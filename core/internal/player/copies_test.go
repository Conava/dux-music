package player

import (
	"context"
	"os"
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

// otherCopies gives the entry's own file, or the copy's while one is set.
type otherCopies struct {
	own string

	mu     *sync.Mutex
	copy   *string
	failed *[]source.Ref
}

var diskCopy = source.Track{Library: "disk", ID: "f", Title: "a"}

func (r otherCopies) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if *r.copy != "" && len(*r.failed) == 0 {
		return Stream{URL: *r.copy, Copy: &diskCopy}, nil
	}
	return Stream{URL: r.own}, nil
}

func (r otherCopies) CopyFailed(ref source.Ref) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.failed = append(*r.failed, ref)
}

func (r otherCopies) use(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.copy = path
}

func TestEntryPlaysFromACopy(t *testing.T) {
	steps := []struct {
		name string
		// broken makes the copy a file that can't be opened.
		broken bool
		from   string
	}{
		{"a copy that opens", false, "disk"},
		{"a copy that doesn't, so the entry's own stream plays", true, "yt"},
	}
	for _, tt := range steps {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useNull(t)
				dir := t.TempDir()
				own, copied := filepath.Join(dir, "own.wav"), filepath.Join(dir, "copy.wav")
				writeWAV(t, own, 30)
				writeWAV(t, copied, 30)
				if tt.broken {
					require.NoError(t, os.WriteFile(copied, []byte("not audio"), 0o600))
				}
				res := otherCopies{own, &sync.Mutex{}, new(string), new([]source.Ref)}
				res.use(copied)
				// What history and scrobbling are told.
				named := make(chan source.Ref, 16)
				p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "s"), Resolver: res, Publish: func(_ string, data any) {
					switch d := data.(type) {
					case Listen:
						named <- d.Track.Ref()
					case Played:
						named <- d.Track.Ref()
					}
				}})
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				run(t, ctx, p)
				require.NoError(t, p.Play(ctx, []source.Track{{Library: "yt", ID: "v", Title: "a"}}, 0, Origin{Kind: "track"}))
				require.Eventually(t, func() bool {
					st, err := p.Status(ctx)
					return err == nil && st.State == StatePlaying && !st.Loading && st.PlaysFrom == tt.from && st.Position > 0
				}, testenv.Wait, 20*time.Millisecond)
				// Heard for long enough to count, the song tells both.
				time.Sleep(20 * time.Second)
				require.Len(t, named, 2)
				for range 2 {
					assert.Equal(t, source.Ref{Library: "yt", ID: "v"}, <-named)
				}
				res.mu.Lock()
				defer res.mu.Unlock()
				assert.Equal(t, tt.broken, len(*res.failed) == 1)
			})
		})
	}
}

// Another copy picked for the playing song takes over where it is.
func TestRepickKeepsThePosition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useNull(t)
		dir := t.TempDir()
		own, copied := filepath.Join(dir, "own.wav"), filepath.Join(dir, "copy.wav")
		writeWAV(t, own, 60)
		writeWAV(t, copied, 60)
		res := otherCopies{own, &sync.Mutex{}, new(string), new([]source.Ref)}
		p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "s"), Resolver: res, Publish: func(string, any) {}})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		run(t, ctx, p)
		entry := source.Track{Library: "yt", ID: "v", Title: "a"}
		require.NoError(t, p.Play(ctx, []source.Track{entry}, 0, Origin{Kind: "track"}))
		require.NoError(t, p.Seek(ctx, 20, false))
		at := func(from string) func() bool {
			return func() bool {
				st, err := p.Status(ctx)
				return err == nil && st.State == StatePlaying && !st.Loading && st.PlaysFrom == from && st.Position >= 20
			}
		}
		require.Eventually(t, at("yt"), testenv.Wait, 20*time.Millisecond)
		res.use(copied)
		require.NoError(t, p.Repick(ctx, []source.Ref{entry.Ref()}, true))
		require.Eventually(t, at("disk"), testenv.Wait, 20*time.Millisecond)

		require.NoError(t, p.Pause(ctx))
		res.use("")
		require.NoError(t, p.Repick(ctx, []source.Ref{entry.Ref()}, true))
		require.Eventually(t, func() bool {
			st, err := p.Status(ctx)
			return err == nil && st.State == StatePaused && !st.Loading && st.PlaysFrom == "yt" && st.Position >= 20
		}, testenv.Wait, 20*time.Millisecond, "a paused song stays paused")
	})
}

// The drive is pulled while the copy plays: the file ends early and is gone.
func TestPulledCopyGoesOnFromTheStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useNull(t)
		dir := t.TempDir()
		own, copied := filepath.Join(dir, "own.wav"), filepath.Join(dir, "copy.wav")
		writeWAV(t, own, 60)
		writeWAV(t, copied, 60)
		res := otherCopies{own, &sync.Mutex{}, new(string), new([]source.Ref)}
		res.use(copied)
		p := New(Config{Backend: BackendBuiltin, Socket: filepath.Join(dir, "s"), Resolver: res, Publish: func(string, any) {}})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		run(t, ctx, p)
		require.NoError(t, p.Play(ctx, []source.Track{{Library: "yt", ID: "v", Title: "a", Duration: 60}}, 0, Origin{Kind: "track"}))
		at := func(from string) func() bool {
			return func() bool {
				st, err := p.Status(ctx)
				return err == nil && st.State == StatePlaying && !st.Loading && st.PlaysFrom == from && st.Position >= 5
			}
		}
		require.Eventually(t, at("disk"), testenv.Wait, 20*time.Millisecond)
		info, err := os.Stat(copied)
		require.NoError(t, err)
		require.NoError(t, os.Truncate(copied, info.Size()/4))
		require.NoError(t, os.Remove(copied))
		// The fake clock runs on through the rest of the shortened file.
		time.Sleep(20 * time.Second)
		assert.True(t, at("yt")())
		res.mu.Lock()
		defer res.mu.Unlock()
		assert.Len(t, *res.failed, 1)
	})
}
