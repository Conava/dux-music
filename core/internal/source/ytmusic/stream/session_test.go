package stream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/link"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAgeRig is a service that age-gates every video, and a yt-dlp whose runs
// with the session do what signed says.
func newAgeRig(t *testing.T, signed string) *refusedRig {
	t.Helper()
	g := newRefusedRig(t, signed, nil)
	g.set(func(f *fakeYT) { f.playerBody = ageGate })
	return g
}

const unavailableRun = "echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1"

func TestAgeRestrictedTracksSignInOnlyToPlayAndWithinTheLimits(t *testing.T) {
	t.Run("only playback and downloads sign in", func(t *testing.T) {
		g := newAgeRig(t, "exit 1")
		for _, u := range []source.Urgency{source.Background, source.Queued} {
			for range 5 {
				require.ErrorIs(t, g.resolve(t, u), source.ErrAgeRestricted)
			}
		}
		assert.Zero(t, g.runs("signed"))
	})
	t.Run("runs keep their distance, and one that fails is the last", func(t *testing.T) {
		g := newAgeRig(t, unavailableRun)
		for range 3 {
			require.ErrorIs(t, g.resolve(t, source.Due), ErrUnavailable)
		}
		assert.Equal(t, 3, g.runs("signed"))
		assert.Equal(t, []time.Duration{signedGap, signedGap}, g.waits)

		g = newAgeRig(t, "exit 1")
		for range 3 {
			require.ErrorIs(t, g.resolve(t, source.Due), source.ErrStreamRefused)
		}
		assert.Equal(t, 1, g.runs("signed"), "one that fails is the last for a while")
	})
}

func TestAnAgeRestrictedTrackRefusedAsABotSaysSo(t *testing.T) {
	g := newAgeRig(t, "echo '"+ytdlpBot+"' >&2; exit 1")
	for range 2 { // the run itself, then what is remembered of it
		var coded source.CodeError
		require.ErrorAs(t, g.resolve(t, source.Due), &coded)
		assert.Equal(t, source.ErrBotCheck, coded)
	}
	assert.NoError(t, g.r.conn.refusal.current(), "other tracks go on")
}

// A download that asks for the track the player waits for must not keep the
// lookup going once the player has left.
func TestADownloadDoesNotCarryOnASignedLookup(t *testing.T) {
	g := newAgeRig(t, unavailableRun)
	require.Error(t, g.resolve(t, source.Due))
	require.Equal(t, 1, g.runs("signed"))
	waiting, release := make(chan struct{}), make(chan struct{})
	g.r.conn.signed.sleep = func(ctx context.Context, _ time.Duration) error {
		close(waiting)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	play, skip := context.WithCancel(source.WithUrgency(t.Context(), source.Due))
	played, loaded := make(chan error, 1), make(chan error, 1)
	go func() { _, err := g.r.Resolve(play, testVideoID, PreferOpus); played <- err }()
	<-waiting
	go func() { _, err := g.r.Resolve(t.Context(), testVideoID, PreferOpus); loaded <- err }()
	time.Sleep(50 * time.Millisecond) // the download has joined by now, if it does
	skip()
	require.ErrorIs(t, <-played, context.Canceled)
	time.Sleep(50 * time.Millisecond)
	close(release)
	assert.ErrorIs(t, <-loaded, source.ErrAgeRestricted)
	assert.Equal(t, 1, g.runs("signed"))
}

// newWorkingAgeRig is newAgeRig with signed runs that give a playable URL.
func newWorkingAgeRig(t *testing.T) *refusedRig {
	t.Helper()
	g := newAgeRig(t, "cat $(dirname $0)/answer")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(g.r.ytdlp), "answer"),
		fmt.Appendf(nil, `{"url":"%s","ext":"webm","filesize":%d}`, g.mediaURL(251), len(g.data)), 0o600))
	return g
}

func TestAgeRestrictedDownloadsTakeTheirTurn(t *testing.T) {
	g := newWorkingAgeRig(t)
	require.NoError(t, g.resolve(t, source.Download))
	asked := g.asked()
	for range 3 { // the same track, asked again before its turn
		g.next = 1
		err := g.resolve(t, source.Download)
		held, ok := source.HeldFor(err)
		require.True(t, ok, "%v", err)
		require.ErrorIs(t, err, source.ErrAgeRestricted)
		assert.Equal(t, downloadGap, held)
	}
	assert.Equal(t, asked+1, g.asked(), "the player is asked about the gate once")
	assert.Equal(t, downloadGap, g.r.StreamsWait(true))
	assert.Zero(t, g.r.StreamsWait(false), "other downloads go on")
	g.clock.add(downloadGap)
	assert.Zero(t, g.r.StreamsWait(true))
	g.next = 1
	require.NoError(t, g.resolve(t, source.Download))
	assert.Equal(t, 2, g.runs("signed"))
	assert.Empty(t, g.waits, "nothing is held up in the meantime")
}

func TestARefusedConnectionSignsNoDownloadIn(t *testing.T) {
	g := newWorkingAgeRig(t)
	require.NoError(t, g.resolve(t, source.Download))
	g.set(func(f *fakeYT) { f.playerBody = botCheck })
	g.clock.add(time.Hour)
	require.ErrorIs(t, g.resolve(t, source.Download), source.ErrBotCheck)
	g.next = 0 // known to be age-restricted
	g.clock.add(time.Minute)
	g.r.cache = map[cacheKey]cachedFormat{}
	require.ErrorIs(t, g.resolve(t, source.Download), source.ErrBotCheck)
	assert.Equal(t, 1, g.runs("signed"))
	assert.Equal(t, refusalPeriod-time.Minute, g.r.StreamsWait(false))
}

func TestPlaybackGoesBeforeADownloadsRun(t *testing.T) {
	g := newAgeRig(t, "case \"$*\" in *download000*) touch $(dirname $0)/started; exec sleep 60;; *) "+unavailableRun+";; esac")
	loaded := make(chan error, 1)
	go func() {
		_, err := g.r.Resolve(source.WithUrgency(t.Context(), source.Download), "download000", PreferOpus)
		loaded <- err
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(filepath.Dir(g.r.ytdlp), "started"))
		return err == nil
	}, testenv.Wait, time.Millisecond)
	start := time.Now()
	require.ErrorIs(t, g.resolve(t, source.Due), ErrUnavailable, "it got its run")
	assert.Less(t, time.Since(start), 5*time.Second)
	err := <-loaded
	_, ok := source.HeldFor(err)
	assert.True(t, ok, "the download is made later: %v", err)
	assert.NoError(t, g.r.conn.refusal.signedRefusal(source.Due), "that is no failure")
}

func TestAFailedDownloadRunIsTriedOnceMore(t *testing.T) {
	g := newAgeRig(t, "exit 1")
	for i := range maxDownloadFailures {
		g.next = 0
		err := g.resolve(t, source.Download)
		held, later := source.HeldFor(err)
		assert.Equal(t, i+1 < maxDownloadFailures, later, "%v", err)
		if later {
			assert.Equal(t, refusalPeriod, held)
		}
		assert.Equal(t, !later, source.GivenUp(err))
		assert.Equal(t, i+1, g.runs("signed"))
		g.clock.add(refusalPeriod)
	}

	g = newAgeRig(t, "echo '"+ytdlpBot+"' >&2; exit 1")
	for i := range 5 {
		g.next = 0
		_, later := source.HeldFor(g.resolve(t, source.Download))
		assert.True(t, later, "a refused connection is never the track's fault")
		require.Error(t, g.resolve(t, source.Due))
		assert.Equal(t, i+1, g.runs("signed"), "it stops playback's runs too")
		g.clock.add(refusalPeriod)
	}
}

func TestURLsMadeWithTheSessionStayInTheirLane(t *testing.T) {
	g := newWorkingAgeRig(t)
	for _, tt := range []struct {
		u  source.Urgency
		ok bool
	}{{source.Due, true}, {source.Queued, true}, {source.Background, false}} {
		_, err := g.r.Resolve(source.WithUrgency(t.Context(), tt.u), testVideoID, PreferOpus)
		assert.Equal(t, tt.ok, err == nil, "%v: %v", tt.u, err)
	}
	assert.Equal(t, 1, g.runs("signed"))
	g.clock.add(downloadGap)
	_, err := g.r.Resolve(source.WithUrgency(t.Context(), source.Download), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Equal(t, 2, g.runs("signed"), "a download makes its own")
}

func TestASignedRunThatTakesTooLongHasFailed(t *testing.T) {
	for name, limit := range map[string]func(g *refusedRig) (context.Context, context.CancelFunc){
		"the run": func(g *refusedRig) (context.Context, context.CancelFunc) {
			g.r.ytdlpTimeout = 100 * time.Millisecond
			return context.WithCancel(context.Background())
		},
		"its caller": func(*refusedRig) (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 300*time.Millisecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newAgeRig(t, "exec sleep 30")
			ctx, cancel := limit(g)
			defer cancel()
			_, err := g.r.Resolve(source.WithUrgency(ctx, source.Due), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.Eventually(t, func() bool { return g.r.conn.refusal.signedRefusal(source.Due) != nil }, testenv.Wait, time.Millisecond)
		})
	}
}

func TestARefusalOutlivesTheResolver(t *testing.T) {
	g := newRefusedRig(t, "exit 1", nil)
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
	asked := g.asked()
	again := New(Options{Base: g.URL, YtDlp: g.r.ytdlp, JSRuntime: fakeDeno, Session: g.r.session, Conn: g.r.conn})
	g.r.Close()
	g.r = again
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
	assert.Equal(t, asked, g.asked())
	assert.Equal(t, 1, g.runs("signed"))
}

// mpv opens the next track's URL long before it plays.
func TestTheNextTracksURLIsNotDueWhenItIsOpened(t *testing.T) {
	g := newRefusedRig(t, unavailableRun, nil)
	g.recover()
	p := NewProxy(g.r)
	t.Cleanup(func() { p.Close() })
	u, err := p.URL(source.WithUrgency(t.Context(), source.Queued), testVideoID, PreferOpus)
	require.NoError(t, err)
	g.set(func(f *fakeYT) { f.playerBody, f.address = botCheck, "elsewhere" })
	p.SetDue([]string{"AAAAAAAAAAA"})
	resp, _ := fetch(t, http.MethodGet, u, "")
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Zero(t, g.runs("signed"))
	p.SetDue([]string{"AAAAAAAAAAA", testVideoID})
	_, _ = fetch(t, http.MethodGet, u, "")
	assert.Equal(t, 1, g.runs("signed"))
}

// A 429 on another request holds the visitor request back for a moment. That
// refuses no visitor, so the next lookup asks for one again.
func TestAHoldIsNoRefusedVisitor(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	r := New(Options{Base: f.URL})
	f.set(func(f *fakeYT) { f.limited = "1" })
	body, err := r.playerRequest(dueCtx(t), testVideoID, "")
	require.Error(t, err, string(body))
	f.set(func(f *fakeYT) { f.limited = "" })
	_, err = r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.ErrorIs(t, err, source.ErrRateLimited)
	held, ok := source.HeldFor(err)
	assert.True(t, ok)
	assert.Positive(t, held)
	require.Eventually(t, func() bool {
		_, err = r.Resolve(t.Context(), testVideoID, PreferOpus)
		return err == nil
	}, testenv.Wait, 50*time.Millisecond)
	assert.NotEqual(t, []string{"", ""}, f.visitorSeen)
	assert.NotEmpty(t, f.visitorSeen[len(f.visitorSeen)-1])
}

func alive(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return err == nil && !strings.Contains(string(b), ") Z ")
}

func readPID(t *testing.T, file string) int {
	t.Helper()
	var pid int
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(file)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && pid > 0
	}, testenv.Wait, 5*time.Millisecond)
	return pid
}

// What a wrapper around yt-dlp starts ends with the run, cancelled or not.
func TestNothingARunStartedOutlivesIt(t *testing.T) {
	for name, end := range map[string]string{"cancelled": "wait", "left behind": "exit 1"} {
		t.Run(name, func(t *testing.T) {
			child := filepath.Join(t.TempDir(), "child")
			g := newAgeRig(t, "sleep 60 >/dev/null 2>&1 & echo $! > "+child+"; "+end)
			ctx, cancel := context.WithCancel(dueCtx(t))
			defer cancel()
			done := make(chan struct{})
			go func() { _, _ = g.r.Resolve(ctx, testVideoID, PreferOpus); close(done) }()
			pid := readPID(t, child)
			if name == "cancelled" {
				require.True(t, alive(pid))
				cancel()
			}
			<-done
			g.r.Close()
			assert.Eventually(t, func() bool { return !alive(pid) }, testenv.Wait, time.Millisecond)
			if alive(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
	}
}

const exitHelper = "DMUSIC_TEST_EXIT_HELPER"

// The daemon leaves right after it closes its libraries, with a signed run
// under way. The cookies must be gone by then.
func TestNoCookieFileOutlivesTheProcess(t *testing.T) {
	if dir := os.Getenv(exitHelper); dir != "" {
		f := ageYT(t)
		script := fakeYtDlp(t, "touch "+dir+"/started; sleep 60 & wait")
		p := NewProxy(New(Options{Base: f.URL, YtDlp: script, JSRuntime: fakeDeno, Session: func() string { return testCookie }}))
		ctx, cancel := context.WithCancel(dueCtx(t))
		go func() { _, _ = p.URL(ctx, testVideoID, PreferOpus) }()
		for {
			if _, err := os.Stat(dir + "/started"); err == nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
		_ = p.Close()
		os.Exit(0)
	}
	for range 5 {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestNoCookieFileOutlivesTheProcess$")
		cmd.Env = append(os.Environ(), exitHelper+"="+dir, "XDG_RUNTIME_DIR="+dir, "TMPDIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		require.FileExists(t, filepath.Join(dir, "started"))
		left, err := filepath.Glob(filepath.Join(dir, cookieDirPrefix+"*"))
		require.NoError(t, err)
		assert.Empty(t, left)
	}
}

func TestAClosedResolverStartsNothing(t *testing.T) {
	g := newRefusedRig(t, "exit 1", nil)
	g.r.Close()
	assert.True(t, errors.Is(g.resolve(t, source.Due), errClosed))
	assert.Zero(t, g.asked())
}

func TestASignInLetsSignedRunsStartAgain(t *testing.T) {
	bot, limited := "echo '"+ytdlpBot+"' >&2; exit 1", "echo 'ERROR: [youtube] x: HTTP Error 429: Too Many Requests' >&2; exit 1"
	for _, tt := range []struct {
		name, failure, cookie string
		again                 bool
	}{
		{"another sign-in", bot, "SAPISID=new; SID=b", true},
		{"rotated cookies", bot, strings.Replace(testCookie, "; SID=sid-secret", "; SID=rotated", 1), false},
		{"after too many requests", limited, "SAPISID=new; SID=b", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newRefusedRig(t, tt.failure, nil)
			require.Error(t, g.resolve(t, source.Due))
			require.Equal(t, 1, g.runs("signed"))
			asked := g.asked()
			next := New(Options{Base: g.URL, YtDlp: g.r.ytdlp, JSRuntime: fakeDeno, Session: func() string { return tt.cookie }, Conn: g.r.conn})
			next.SessionAccepted()
			g.r = next
			require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
			want := 1
			if tt.again {
				want++
				assert.Equal(t, []time.Duration{signedGap}, g.waits, "the distance stays")
			}
			assert.Equal(t, want, g.runs("signed"))
			assert.LessOrEqual(t, g.asked(), asked+1, "the refusal stays")
		})
	}
}

func TestNoSignedRunForADownloadButTheAgeGates(t *testing.T) {
	g := newWorkingAgeRig(t)
	signed, err := g.r.signedSetup()
	require.NoError(t, err)
	for _, u := range []source.Urgency{source.Background, source.Queued, source.Download} {
		for _, why := range []error{source.ErrBotCheck, source.ErrTooManyRequests, source.ErrStreamRefused} {
			_, err := g.r.runSigned(source.WithUrgency(t.Context(), u), testVideoID, PreferOpus, signed, why)
			require.ErrorIs(t, err, errNotDue)
		}
	}
	assert.Zero(t, g.runs("signed"))
}

const ytdlpAge = `ERROR: [youtube] LUjGtyYEi90: Sign in to confirm your age. This video may be inappropriate for some users.`

// Downloads that fail for ten hours leave every play its run.
func TestFailingDownloadsNeverStopPlayback(t *testing.T) {
	g := newAgeRig(t, "exit 1")
	failed := 0
	for range 40 {
		before := g.runs("signed")
		require.Error(t, g.resolve(t, source.Download))
		failed += g.runs("signed") - before
		g.clock.add(refusalPeriod / 2)

		before = g.runs("signed")
		require.Error(t, g.resolve(t, source.Due))
		assert.Equal(t, 1, g.runs("signed")-before, "a play got its run")
		g.clock.add(refusalPeriod / 2)
		g.r.conn.refusal.play = pause{} // that failure paused playback, rightly
	}
	assert.Equal(t, 40, failed)
}

func TestAnAccountWithoutAConfirmedAgeIsAskedOnce(t *testing.T) {
	g := newAgeRig(t, "echo '"+ytdlpAge+"' >&2; exit 1")
	for range 4 {
		err := g.resolve(t, source.Download)
		require.ErrorIs(t, err, source.ErrAgeNotConfirmed)
		assert.True(t, source.GivenUp(err))
		var coded source.CodeError
		require.ErrorAs(t, err, &coded)
		assert.Equal(t, source.ErrAgeNotConfirmed, coded, "the reason shown")
		g.clock.add(24 * time.Hour)
	}
	assert.Equal(t, 1, g.runs("signed"))
	assert.NoError(t, g.r.conn.refusal.signedRefusal(source.Due), "the connection is fine")

	g.r.SessionAccepted()
	require.Error(t, g.resolve(t, source.Download))
	assert.Equal(t, 1, g.runs("signed"), "the same session again")
	g.r.session = func() string { return "SAPISID=new; SID=b" }
	g.r.SessionAccepted()
	require.Error(t, g.resolve(t, source.Download))
	assert.Equal(t, 2, g.runs("signed"))

	// Playing one asks now and then, in case the age was confirmed since.
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrAgeNotConfirmed)
	assert.Equal(t, 2, g.runs("signed"))
	g.clock.add(refusalPeriod)
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrAgeNotConfirmed)
	assert.Equal(t, 3, g.runs("signed"))
}

func TestPausesOutlastARestart(t *testing.T) {
	for name, tt := range map[string]struct {
		script     string
		play, load error
	}{
		"a download failed":        {"exit 1", nil, errors.New("")},
		"the connection refused":   {"echo '" + ytdlpBot + "' >&2; exit 1", source.ErrBotCheck, source.ErrBotCheck},
		"the download just worked": {"", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			g := newWorkingAgeRig(t)
			if tt.script != "" {
				g = newAgeRig(t, tt.script)
			}
			file := filepath.Join(t.TempDir(), "state", "pauses.json")
			g.r.conn.state = file
			_ = g.resolve(t, source.Download)
			require.Equal(t, 1, g.runs("signed"))

			data, err := os.ReadFile(file)
			require.NoError(t, err)
			for _, secret := range []string{"secret", "video", "SAPISID", "http"} {
				assert.NotContains(t, string(data), secret)
			}
			next := NewConn(link.New(), file)
			for u, want := range map[source.Urgency]error{source.Due: tt.play, source.Download: tt.load} {
				got := next.refusal.signedRefusal(u)
				assert.Equal(t, want != nil, got != nil, "%v", u)
				if source.ConnectionRefused(want) {
					assert.ErrorIs(t, got, want)
				}
			}
			wait := next.signed.downloadWait(time.Now())
			assert.Greater(t, wait, downloadGap/2)
			assert.LessOrEqual(t, wait, downloadGap)
		})
	}
}

func TestPausesOfAClockSetBackEnd(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pauses.json")
	far := time.Now().Add(1000 * time.Hour).UTC().Format(time.RFC3339)
	require.NoError(t, os.WriteFile(file, fmt.Appendf(nil, `{"downloadStarted":%q,"downloads":{"until":%[1]q}}`, far), 0o600))
	c := NewConn(link.New(), file)
	assert.LessOrEqual(t, c.refusal.remaining(true), refusalPeriod)
	assert.LessOrEqual(t, c.signed.downloadWait(time.Now()), downloadGap)
}

func TestAPlayThatGetsNoRunLeavesADownloadsAlone(t *testing.T) {
	g := newAgeRig(t, "case \"$*\" in *download000*) touch $(dirname $0)/started; sleep 0.5; exit 1;; esac")
	g.r.conn.refusal.play = pause{err: errors.New("yt-dlp failed"), until: g.clock.read().Add(time.Hour)}
	loaded := make(chan error, 1)
	go func() {
		_, err := g.r.Resolve(source.WithUrgency(t.Context(), source.Download), "download000", PreferOpus)
		loaded <- err
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(filepath.Dir(g.r.ytdlp), "started"))
		return err == nil
	}, testenv.Wait, time.Millisecond)
	require.Error(t, g.resolve(t, source.Due))
	<-loaded
	assert.Error(t, g.r.conn.refusal.signedRefusal(source.Download), "its run went on to its own end")
}
