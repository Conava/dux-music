package player

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// serverResolver streams every track from its library's address and keeps what
// it is told of one that stopped.
type serverResolver struct {
	urls map[string]string
	mu   sync.Mutex
	held map[string]bool
}

func (r *serverResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	return Stream{URL: r.urls[ref.ID]}, nil
}

func (r *serverResolver) StreamFailed(ref source.Ref, _ error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held[ref.Library] = true
	return true
}

func (r *serverResolver) StreamWorked(source.Ref) bool { return false }
func (r *serverResolver) CanAsk(source.Ref) bool       { return false }
func (r *serverResolver) Stamp() uint64                { return 0 }
func (r *serverResolver) Held(ref source.Ref) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held[ref.Library]
}

// loads are the loadfile commands the fake got: address and options.
func loads(t *testing.T, log string) []string {
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	var out []string
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, `["loadfile"`) && strings.Contains(line, `"replace"`) {
			out = append(out, line)
		}
	}
	return out
}

type errorsSeen struct {
	mu  sync.Mutex
	got []map[string]string
}

func (e *errorsSeen) publish(topic string, data any) {
	if topic == TopicError {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.got = append(e.got, data.(map[string]string))
	}
}

func streamingPlayer(t *testing.T, urls map[string]string) (*Player, *errorsSeen, string, context.Context) {
	log := filepath.Join(t.TempDir(), "commands")
	seen := &errorsSeen{}
	p := New(Config{Socket: filepath.Join(t.TempDir(), "mpv.sock"), Publish: seen.publish,
		Resolver: &serverResolver{urls: urls, held: map[string]bool{}}})
	useFake(p, playingMPV(log))
	return p, seen, log, run(t, context.Background(), p)
}

func libraryTracks(lib string, ids ...string) []source.Track {
	out := tracks(ids...)
	for i := range out {
		out[i].Library = lib
	}
	return out
}

func TestAServerThatStopsSending(t *testing.T) {
	const away, other = "http://away.invalid/", "http://other.invalid/"
	tests := []struct {
		name  string
		urls  map[string]string
		queue []source.Track
		// loads is how often a track is loaded, plays what plays at the end,
		// "" for nothing.
		loads int
		plays string
		told  int
	}{
		{"asked again, it goes on without a word", map[string]string{"a": away + "silent-once"},
			libraryTracks("x", "a"), 2, "a", 0},
		{"a slow start that still fills is left alone", map[string]string{"a": away + "buffering"},
			libraryTracks("x", "a"), 1, "a", 0},
		{"nothing helps, so the other library plays", map[string]string{"a": away + "silent", "b": other + "b"},
			append(libraryTracks("x", "a"), libraryTracks("y", "b")...), 3, "b", 1},
		{"nothing helps and nothing else is there", map[string]string{"a": away + "silent", "b": away + "silent2"},
			libraryTracks("x", "a", "b"), 2, "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, seen, log, ctx := streamingPlayer(t, tt.urls)
				require.NoError(t, p.Play(ctx, tt.queue, 0, Origin{Kind: "tracks"}))
				time.Sleep(30 * time.Second)
				synctest.Wait()
				st, err := p.Status(ctx)
				require.NoError(t, err)
				if tt.plays == "" {
					assert.Equal(t, StateStopped, st.State)
				} else {
					assert.Equal(t, StatePlaying, st.State)
					assert.Equal(t, tt.plays, st.Track.ID)
					assert.Positive(t, st.Position)
				}
				assert.Len(t, loads(t, log), tt.loads)
				seen.mu.Lock()
				defer seen.mu.Unlock()
				require.Len(t, seen.got, tt.told)
				if tt.told > 0 {
					assert.Equal(t, CodeNotResponding, seen.got[0]["code"])
					assert.Equal(t, "x", seen.got[0]["library"])
				}
			})
		})
	}
}

// mpv tells nothing about a file it is still opening, so what comes in over its
// connections decides.
func TestAFileThatTakesLongToOpenIsLeftAlone(t *testing.T) {
	for _, tt := range []struct {
		name string
		// url "opening" has mpv tell nothing; "silent" holds its first bytes.
		url string
		// forced is a rest of a stream mpv reads from 0 up to where it broke off.
		forced, comes bool
		loads         int
	}{
		{"data keeps coming", "http://a.invalid/opening", false, true, 1},
		{"nothing comes", "http://a.invalid/opening", false, false, 2},
		{"mpv reads up to the rest", "http://a.invalid/silent", true, true, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _, log, ctx := streamingPlayer(t, map[string]string{"a": tt.url})
				var n atomic.Uint64
				p.arrived = func(int) uint64 {
					if tt.comes {
						return n.Add(1000)
					}
					return 1000
				}
				require.NoError(t, p.Play(ctx, libraryTracks("x", "a"), 0, Origin{Kind: "tracks"}))
				if tt.forced {
					require.NoError(t, p.do(ctx, func(context.Context) error { p.forcedEntry = p.curEntry; return nil }))
				}
				time.Sleep(stallAfter + 4*stallEvery)
				synctest.Wait()
				assert.Len(t, loads(t, log), tt.loads)
			})
		})
	}
}

// A load asked for on a change of network gets the whole wait, so the stall
// watch doesn't load it a second time for the same silence.
func TestAChangeOfNetworkLoadsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, log, ctx := streamingPlayer(t, map[string]string{"a": "http://a.invalid/silent"})
		require.NoError(t, p.Play(ctx, libraryTracks("x", "a"), 0, Origin{Kind: "tracks"}))
		time.Sleep(stallAfter - stallEvery)
		require.NoError(t, p.Reconnect(ctx, true, func(netip.Addr) bool { return true }))
		time.Sleep(stallAfter - stallEvery)
		synctest.Wait()
		assert.Len(t, loads(t, log), 2)
	})
}

func TestPlaybackFollowsAChangeOfNetwork(t *testing.T) {
	stranded := func(netip.Addr) bool { return true }
	tests := []struct {
		name          string
		url           string
		moved, holds  bool
		paused, again bool
	}{
		{"its address is gone", "http://a.invalid/a", false, true, false, true},
		{"another way out", "http://a.invalid/a", true, false, false, true},
		{"paused stays paused", "http://a.invalid/a", true, false, true, true},
		{"its address is still there", "http://a.invalid/a", false, false, false, false},
		{"a local file", "/music/a.flac", true, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _, log, ctx := streamingPlayer(t, map[string]string{"a": tt.url})
				p.holds = func(int, func(netip.Addr) bool) bool { return tt.holds }
				require.NoError(t, p.Play(ctx, libraryTracks("x", "a"), 0, Origin{Kind: "tracks"}))
				time.Sleep(5 * time.Second)
				if tt.paused {
					require.NoError(t, p.Pause(ctx))
					synctest.Wait()
				}
				require.NoError(t, p.Reconnect(ctx, tt.moved, stranded))
				time.Sleep(time.Second)
				synctest.Wait()
				st, err := p.Status(ctx)
				require.NoError(t, err)
				got := loads(t, log)
				if !tt.again {
					assert.Len(t, got, 1)
					return
				}
				require.Len(t, got, 2)
				assert.True(t, slices.ContainsFunc(got[1:], func(l string) bool { return strings.Contains(l, "start=5") || strings.Contains(l, "start=4.9") }), got[1])
				assert.Equal(t, tt.paused, st.State == StatePaused)
				assert.GreaterOrEqual(t, st.Position, 4.9)
			})
		})
	}
}
