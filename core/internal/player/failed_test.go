package player

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// withDamaged is wavs plus a broken file for every id that starts with x
// and an empty recording for every id that starts with e.
func withDamaged(t testing.TB, seconds float64, ids ...string) pathResolver {
	t.Helper()
	res := wavs(t, seconds)
	dir := t.TempDir()
	for _, id := range ids {
		res[id] = filepath.Join(dir, id+".wav")
		switch id[0] {
		case 'x':
			require.NoError(t, os.WriteFile(res[id], []byte("RIFF\x04\x00\x00\x00WAVE"), 0o600))
		case 'e':
			writeWAV(t, res[id], 0)
		default:
			writeWAV(t, res[id], seconds)
		}
	}
	return res
}

// failures is what the UI is told of a run of tracks that can't play. A player
// that never stops trying is stopped by it.
type failures struct {
	heard
	statuses int
	stop     context.CancelFunc
}

func (f *failures) publish(topic string, data any) {
	f.heard.publish(topic, data)
	f.mu.Lock()
	defer f.mu.Unlock()
	if topic == TopicStatus {
		f.statuses++
	}
	if len(f.errors) > 100 || f.statuses > 1000 {
		f.stop()
	}
}

// watched starts a built-in player that f stops.
func watched(t *testing.T, res Resolver) (*Player, *failures, context.Context) {
	t.Helper()
	useNull(t)
	dir := t.TempDir()
	f := &failures{}
	p := New(Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Publish: f.publish})
	ctx, cancel := context.WithCancel(context.Background())
	f.stop = cancel
	run(t, ctx, p)
	return p, f, ctx
}

func TestDamagedFilesAreNotTriedOverAndOver(t *testing.T) {
	for _, tt := range []struct {
		name   string
		ids    string
		repeat string
		want   State
		plays  string
		codes  []string
	}{
		{"one, repeat all", "x1", RepeatAll, StateStopped, "", []string{""}},
		{"one, repeat one", "x1", RepeatOne, StateStopped, "", []string{""}},
		{"only damaged ones, repeat all", "x1 x2 x3", RepeatAll, StateStopped, "", []string{"trackFailed", ""}},
		{"only damaged ones, repeat off", "x1 x2 x3", RepeatOff, StateStopped, "", []string{"trackFailed", ""}},
		{"one that plays among them", "x1 x2 a x3", RepeatAll, StatePlaying, "a", []string{"trackFailed", "trackFailed"}},
		{"an empty recording, repeat all", "e1", RepeatAll, StateStopped, "", []string{""}},
		{"an empty recording, repeat one", "e1", RepeatOne, StateStopped, "", nil},
		{"empty recordings before one that plays", "e1 e2 e3 e4 e5 e6 e7 a", RepeatAll, StatePlaying, "a", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ids := strings.Fields(tt.ids)
				p, f, ctx := watched(t, withDamaged(t, 60, ids...))
				require.NoError(t, p.SetRepeat(ctx, tt.repeat))
				_ = p.Play(ctx, tracks(ids...), 0, Origin{})
				time.Sleep(90 * time.Second)
				st, err := p.Status(ctx)
				require.NoError(t, err, "the player was stopped for flooding the UI")
				assert.Equal(t, tt.want, st.State)
				assert.Equal(t, tt.want == StateStopped, st.Ended)
				if tt.plays != "" {
					assert.Equal(t, tt.plays, st.Track.ID)
				}
				if tt.codes != nil {
					assert.Equal(t, tt.codes, f.codes())
				}
			})
		})
	}
}

// A long run of them is gone through at a pace the UI can follow.
func TestALongRunOfDamagedFilesIsPassedSlowly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ids []string
		for i := range 60 {
			ids = append(ids, fmt.Sprintf("x%d", i))
		}
		p, f, ctx := watched(t, withDamaged(t, 60, append(ids, "a")...))
		start := time.Now()
		require.NoError(t, p.Play(ctx, tracks(append(ids, "a")...), 0, Origin{}))
		require.Eventually(t, func() bool { return len(f.tracks()) > 0 && f.tracks()[len(f.tracks())-1] == "a" }, time.Minute, 10*time.Millisecond)
		assert.Greater(t, time.Since(start), 5*time.Second)
		assert.Equal(t, []string{"trackFailed"}, f.codes())
	})
}

// A track the user starts again is tried again, and its failure told again.
func TestADamagedFileIsTriedAgainWhenAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		res := withDamaged(t, 60, "x1", "x2")
		p, f, ctx := watched(t, res)
		require.NoError(t, p.Play(ctx, tracks("x1", "x2"), 0, Origin{}))
		time.Sleep(time.Second)
		require.Equal(t, []string{"trackFailed", ""}, f.codes())
		require.NoError(t, p.Jump(ctx, 0))
		time.Sleep(time.Second)
		require.Equal(t, []string{"trackFailed", "", "trackFailed", ""}, f.codes())
		writeWAV(t, res["x2"], 60)
		require.NoError(t, p.Resume(ctx))
		time.Sleep(2 * time.Second)
		st, err := p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StatePlaying, st.State)
	})
}

// mpv moves on to the entry lined up by itself, faster than the player hears
// of the failure.
func TestMPVGivesUpOnDamagedFiles(t *testing.T) {
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	for list, repeat := range map[string]string{"x1": RepeatAll, "x1 x2 x3": RepeatAll, "e1": RepeatAll, "e2": RepeatOne} {
		t.Run(list, func(t *testing.T) {
			t.Parallel()
			ids := strings.Fields(list)
			f := &failures{}
			p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"},
				Resolver: withDamaged(t, 60, ids...), Publish: f.publish})
			ctx, cancel := context.WithCancel(context.Background())
			f.stop = cancel
			run(t, ctx, p)
			require.NoError(t, p.SetRepeat(ctx, repeat))
			_ = p.Play(ctx, tracks(ids...), 0, Origin{})
			require.Eventually(t, func() bool {
				st, err := p.Status(ctx)
				return err != nil || st.Ended
			}, testenv.Wait, 10*time.Millisecond)
			assert.NoError(t, ctx.Err(), "the player was stopped for flooding the UI")
			assert.LessOrEqual(t, len(f.codes()), 2)
		})
	}
}

// Tracks that are only short aren't taken for empty ones.
func TestShortTracksAllPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := strings.Fields("a b c d e2 f g h")
		p, f, ctx := watched(t, wavs(t, 0.2, ids...))
		require.NoError(t, p.Play(ctx, tracks(ids...), 0, Origin{}))
		time.Sleep(5 * time.Second)
		assert.Equal(t, ids, f.tracks())
		assert.Empty(t, f.codes())
	})
}

// refusedSongs says why a stream broke, as YouTube Music does.
type refusedSongs struct {
	*pingedServer
	why error
}

func (r refusedSongs) StreamFailure(ref source.Ref) error {
	if strings.HasPrefix(ref.ID, "s") {
		return r.why
	}
	return nil
}

// Songs that are damaged, gone or refused for themselves say nothing about
// their server, so a long run of them doesn't keep a good one out of reach. A
// server whose every answer looks like that is still asked more slowly in the end.
func TestSongsThatFailForThemselvesDontSlowTheirServerDown(t *testing.T) {
	for _, tt := range []struct {
		name      string
		bad       int
		fileError string
		why       error
		want      State
		max       int
	}{
		{name: "damaged, on mpv", bad: 30, fileError: "unrecognized file format", want: StatePlaying, max: 31},
		{name: "damaged, on the built-in player", bad: 25, fileError: "not a valid audio file", want: StatePlaying, max: 26},
		{name: "refused by the service", bad: 25, fileError: "loading failed", why: source.ErrTrackUnavailable, want: StatePlaying, max: 26},
		{name: "the server fails them", bad: 40, fileError: "loading failed", want: StatePlaying, max: 12},
		{name: "nothing but such answers", bad: 400, fileError: "unrecognized file format", want: StatePlaying, max: 55},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "commands")
				urls, ids := pathResolver{"g": "https://server/g"}, []string{}
				for i := range tt.bad {
					id := fmt.Sprintf("s%d", i)
					urls[id], ids = "https://server/"+id, append(ids, id)
				}
				h := &heard{}
				res := refusedSongs{&pingedServer{pathResolver: urls, ping: 20 * time.Millisecond}, tt.why}
				p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: res, Publish: h.publish})
				useFake(p, playingMPV(log))
				ctx := run(t, t.Context(), p)
				require.NoError(t, p.Play(ctx, serverTracks(append(ids, "g")...), 0, Origin{}))
				for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(10 * time.Millisecond) {
					require.NoError(t, p.do(ctx, func(context.Context) error {
						if it, _ := p.queue.Current(); p.active && it.Track.ID != "g" {
							p.loaded = false // it never opened
							p.handle(message{Event: "end-file", EntryID: p.curEntry, Reason: "error", FileError: tt.fileError})
						}
						return nil
					}))
				}
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, st.State)
				time.Sleep(time.Second) // for the last ping
				n := len(loads(t, log))
				assert.LessOrEqual(t, n, tt.max)
				if tt.bad < tt.max {
					assert.Equal(t, "g", st.Track.ID)
					assert.Equal(t, tt.max, n)
				}
			})
		})
	}
}

// The same for songs that can't be looked up.
func TestSongsThatAreGoneArePassedQuickly(t *testing.T) {
	for _, why := range []error{source.ErrNotFound, source.ErrAgeRestricted, source.ErrTrackUnavailable} {
		t.Run(why.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var ids, bad []string
				for i := range 25 {
					bad = append(bad, fmt.Sprintf("b%d", i))
				}
				ids = append(append([]string{}, bad...), "c")
				p, _, ctx := watched(t, lookupFails{pathResolver: wavs(t, 300, "c"), bad: bad, why: why})
				_ = p.Play(ctx, tracks(ids...), 0, Origin{})
				go func() { _ = p.Next(ctx) }()
				time.Sleep(15 * time.Second)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, StatePlaying, st.State)
				assert.Equal(t, "c", st.Track.ID)
			})
		})
	}
}
