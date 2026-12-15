package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/link"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ytdlpBot = `ERROR: [youtube] LUjGtyYEi90: Sign in to confirm you’re not a bot. Use --cookies-from-browser or --cookies for the authentication. See  https://github.com/yt-dlp/yt-dlp/wiki/FAQ  for more`

// clock is a time the test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// refusedRig is a service that refuses the connection, and a yt-dlp that is
// refused without a session.
type refusedRig struct {
	*fakeYT
	r     *Resolver
	clock *clock
	dir   string
	waits []time.Duration // what signed runs waited for their turn
	next  int
}

// newRefusedRig takes what the signed yt-dlp run does as shell lines.
func newRefusedRig(t *testing.T, signed string, change func(*Options)) *refusedRig {
	t.Helper()
	g := &refusedRig{fakeYT: blockedYT(t), clock: &clock{now: time.Now()}, dir: t.TempDir()}
	script := fakeYtDlp(t, fmt.Sprintf(`case "$*" in
*--cookies*) echo signed >> %[1]s/runs
%[2]s
;;
*) echo anonymous >> %[1]s/runs
echo '%[3]s' >&2; exit 1 ;;
esac`, g.dir, signed, ytdlpBot))
	o := Options{Base: g.URL, YtDlp: script, JSRuntime: fakeDeno, Session: func() string { return testCookie }}
	if change != nil {
		change(&o)
	}
	g.r = New(o)
	g.r.conn.now = g.clock.read
	g.r.conn.signed.sleep = func(ctx context.Context, d time.Duration) error {
		g.waits = append(g.waits, d)
		g.clock.add(d)
		return ctx.Err()
	}
	return g
}

func (g *refusedRig) runs(kind string) int {
	b, _ := os.ReadFile(filepath.Join(g.dir, "runs"))
	return strings.Count(string(b), kind)
}

func (g *refusedRig) asked() int { return g.get(func(f *fakeYT) int { return f.playerHits }) }

// resolve asks for a video nobody asked for before.
func (g *refusedRig) resolve(t *testing.T, u source.Urgency) error {
	t.Helper()
	g.next++
	_, err := g.r.Resolve(source.WithUrgency(t.Context(), u), fmt.Sprintf("video%06d", g.next), PreferOpus)
	return err
}

func (g *refusedRig) recover() { g.set(func(f *fakeYT) { f.playerBody, f.limited = "", "" }) }

func noSession(o *Options) { o.Session = nil }

func TestARefusedConnectionKeepsItsReasonAndCode(t *testing.T) {
	const limited = "-"
	tests := []struct {
		name, body, stderr string
		code               source.CodeError
		want               string
	}{
		{"bot check", botCheck, "", source.ErrBotCheck, "Sign in to confirm you're not a bot"},
		{"typographic apostrophe", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you’re not a bot"}}`, "", source.ErrBotCheck, "not a bot"},
		{"429", limited, "", source.ErrTooManyRequests, "429"},
		{"too many videos", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"This content isn't available, try again later."}}`, "", source.ErrTooManyRequests, "try again later"},
		{"only yt-dlp says so", signInWall, ytdlpBot, source.ErrBotCheck, "LOGIN_REQUIRED: Please sign in); yt-dlp: Sign in to confirm"},
		{"yt-dlp limited", signInWall, "ERROR: [youtube] x: Unable to download API page: HTTP Error 429: Too Many Requests", source.ErrTooManyRequests, "429"},
		{"another wall", signInWall, "ERROR: [youtube] LUjGtyYEi90: Requested format is not available. Use --list-formats", source.ErrStreamRefused, "yt-dlp: Requested format is not available)"},
		{"old yt-dlp", signInWall, "Usage: yt-dlp [OPTIONS]\nyt-dlp: error: no such option: --js-runtimes", source.ErrStreamRefused, "no such option: --js-runtimes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := blockedYT(t)
			f.set(func(f *fakeYT) { f.playerBody = tt.body })
			if tt.body == limited {
				f.set(func(f *fakeYT) { f.limited = limited })
			}
			errFile := filepath.Join(t.TempDir(), "stderr")
			require.NoError(t, os.WriteFile(errFile, []byte(tt.stderr), 0o600))
			_, err := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "cat "+errFile+" >&2; exit 1")}).Resolve(t.Context(), testVideoID, PreferOpus)
			var coded source.CodeError
			require.ErrorAs(t, err, &coded)
			assert.Equal(t, tt.code, coded)
			assert.Contains(t, err.Error(), tt.want)
			assert.Equal(t, 1, strings.Count(err.Error(), coded.Message), err.Error())
		})
	}
}

func TestReasonsLeakNothing(t *testing.T) {
	secrets := []string{"https://rr1.googlevideo.com/x?sig=SECRET", "/home/SECRET/.cache/yt-dlp", "'/run/user/1000/SECRET'", "SAPISID=SECRET",
		"CgtSECRETuTERhbWhxeElkWSizjPHYBjIK", "SECRET@example.com", "~/SECRET", "www.SECRET.com"}
	for _, secret := range secrets {
		for _, text := range []string{"Unable to open " + secret + " SECRET", secret, "Failed: (" + secret + ")"} {
			assert.NotContains(t, shorten(text), "SECRET", text)
			assert.NotContains(t, ytdlpFailure("ERROR: [youtube] x: "+text, false).Error(), "SECRET", text)
		}
	}
	assert.Equal(t, "yt-dlp failed", ytdlpFailure("ERROR: [youtube] x: The channel Jane Doe is suspended", true).Error(),
		"a signed run may name the account")
	assert.Equal(t, "Unable to open", shorten("Unable to open /home/x"))
	assert.Equal(t, "a b", shorten("a \n\x1b b"))
}

func TestARefusedConnectionIsLeftAlone(t *testing.T) {
	g := newRefusedRig(t, "exit 1", noSession)
	require.ErrorIs(t, g.resolve(t, source.Background), source.ErrBotCheck)
	assert.Equal(t, 2, g.asked(), "once with the visitor, once without")
	assert.Equal(t, 1, g.get(func(f *fakeYT) int { return f.visitorHits }))
	assert.Equal(t, []string{"CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D", ""}, g.visitorSeen)
	assert.Equal(t, 1, g.runs("anonymous"))

	for range 20 {
		require.ErrorIs(t, g.resolve(t, source.Background), source.ErrBotCheck)
		require.ErrorIs(t, g.resolve(t, source.Queued), source.ErrBotCheck)
		require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
	}
	assert.Equal(t, 2, g.asked(), "too soon for anyone")

	for range 5 {
		g.clock.add(askEvery)
		for range 3 {
			require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
		}
	}
	assert.Equal(t, 7, g.asked(), "one request per interval, however many plays")
	assert.Equal(t, 1, g.get(func(f *fakeYT) int { return f.visitorHits }), "no new visitor")
	assert.Equal(t, 1, g.runs("anonymous"), "and no yt-dlp")

	g.clock.add(refusalPeriod)
	require.Error(t, g.resolve(t, source.Background))
	assert.Equal(t, 2, g.runs("anonymous"), "it is forgotten in the end")
}

func TestAPlayThatWorksEndsTheRefusal(t *testing.T) {
	g := newRefusedRig(t, "exit 1", noSession)
	require.Error(t, g.resolve(t, source.Due))
	g.recover()
	require.Error(t, g.resolve(t, source.Background))
	g.clock.add(askEvery)
	require.NoError(t, g.resolve(t, source.Due))
	require.NoError(t, g.resolve(t, source.Background))
}

func TestRetryAfterSetsTheRefusal(t *testing.T) {
	tests := []struct {
		header string
		period time.Duration
	}{{"300", 5 * time.Minute}, {"1", refusalMin}, {"999999", refusalMax}, {"-", refusalPeriod}}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			g := newRefusedRig(t, "exit 1", noSession)
			g.set(func(f *fakeYT) { f.limited = tt.header })
			require.ErrorIs(t, g.resolve(t, source.Due), source.ErrTooManyRequests)
			g.clock.add(tt.period - time.Second)
			assert.Error(t, g.r.conn.refusal.current())
			g.clock.add(time.Second)
			assert.NoError(t, g.r.conn.refusal.current())
		})
	}
}

func TestOtherRefusalsLeaveTheConnectionAlone(t *testing.T) {
	bodies := map[string]string{
		"age gate": ageGate, "unavailable": `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`, "sign-in wall": signInWall,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			f := blockedYT(t)
			f.set(func(f *fakeYT) { f.playerBody = body })
			r := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "exit 1"), JSRuntime: fakeDeno, Session: func() string { return testCookie }})
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.NoError(t, r.conn.refusal.current())
			f.set(func(f *fakeYT) { f.playerBody = "" })
			_, err = r.Resolve(t.Context(), "AAAAAAAAAAA", PreferOpus)
			assert.NoError(t, err)
		})
	}
}

func TestADueTrackPlaysSignedInAroundTheRefusal(t *testing.T) {
	g := newRefusedRig(t, "cat $(dirname $0)/answer", nil)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(g.r.ytdlp), "answer"),
		fmt.Appendf(nil, `{"url":"%s","ext":"webm","filesize":%d}`, g.mediaURL(251), len(g.data)), 0o600))

	require.NoError(t, g.resolve(t, source.Due), "refused, then signed in")
	asked := g.asked()
	for range 4 {
		g.clock.add(time.Minute)
		require.NoError(t, g.resolve(t, source.Due))
	}
	assert.Equal(t, 5, g.runs("signed"))
	assert.Equal(t, 1, g.runs("anonymous"))
	assert.Equal(t, asked, g.asked(), "the player rests while signed runs work")
	for _, u := range []source.Urgency{source.Background, source.Queued} {
		require.ErrorIs(t, g.resolve(t, u), source.ErrBotCheck, "downloads and early lookups never sign in")
	}
	assert.Equal(t, 5, g.runs("signed"))

	g.clock.add(askEverySigned - 4*time.Minute)
	g.recover()
	require.NoError(t, g.resolve(t, source.Due))
	require.NoError(t, g.resolve(t, source.Background), "the anonymous route has taken over")
	assert.Equal(t, 5, g.runs("signed"))
}

func TestASignedRunThatFailsIsTheLastForAWhile(t *testing.T) {
	for name, script := range map[string]string{"refused": "echo '" + ytdlpBot + "' >&2; exit 1", "anything else": "exit 1"} {
		t.Run(name, func(t *testing.T) {
			g := newRefusedRig(t, script, nil)
			for range 10 {
				err := g.resolve(t, source.Due)
				require.ErrorIs(t, err, source.ErrBotCheck)
				assert.NotContains(t, err.Error(), "secret")
				g.clock.add(time.Minute)
			}
			g.clock.add(refusalPeriod)
			require.Error(t, g.resolve(t, source.Due))
			assert.Equal(t, 2, g.runs("signed"))
		})
	}
}

func TestAnAgeGateStartsNoSignedRunAfterOneFailed(t *testing.T) {
	g := newRefusedRig(t, "exit 1", nil)
	require.Error(t, g.resolve(t, source.Background))
	g.clock.add(refusalPeriod - time.Minute)
	require.Error(t, g.resolve(t, source.Due))
	require.Equal(t, 1, g.runs("signed"))
	g.clock.add(2 * time.Minute) // the refusal is over, the pause of signed runs is not
	g.set(func(f *fakeYT) { f.playerBody = ageGate })
	assert.ErrorIs(t, g.resolve(t, source.Due), source.ErrStreamRefused)
	assert.Equal(t, 1, g.runs("signed"))
}

func TestAnUnavailableTrackLeavesSignedRunsOn(t *testing.T) {
	g := newRefusedRig(t, "echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1", nil)
	require.ErrorIs(t, g.resolve(t, source.Due), ErrUnavailable)
	require.ErrorIs(t, g.resolve(t, source.Due), ErrUnavailable)
	assert.Equal(t, 2, g.runs("signed"))
}

func TestSignedRunsKeepTheirDistance(t *testing.T) {
	g := newRefusedRig(t, "echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1", nil)
	for range 3 {
		require.Error(t, g.resolve(t, source.Due))
	}
	assert.Equal(t, []time.Duration{signedGap, signedGap}, g.waits)
}

// Skipping on leaves the tracks passed over without a run.
func TestSkippingQuicklyStartsNoSignedRuns(t *testing.T) {
	g := newRefusedRig(t, "echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1", nil)
	require.Error(t, g.resolve(t, source.Due))
	require.Equal(t, 1, g.runs("signed"))
	g.r.conn.signed.sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
	for i := range 5 {
		ctx, cancel := context.WithCancel(source.WithUrgency(t.Context(), source.Due))
		done := make(chan error, 1)
		go func() {
			_, err := g.r.Resolve(ctx, fmt.Sprintf("skipped%04d", i), PreferOpus)
			done <- err
		}()
		require.Eventually(t, func() bool { return len(g.r.conn.signed.slot) == 1 }, 5*time.Second, time.Millisecond)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		require.Eventually(t, func() bool { return len(g.r.conn.signed.slot) == 0 }, 5*time.Second, time.Millisecond)
	}
	assert.Equal(t, 1, g.runs("signed"))
	assert.NoError(t, g.r.conn.refusal.signedRefusal(source.Due), "a run given up is no failure")
}

func TestOneSignedRunAtATime(t *testing.T) {
	g := newRefusedRig(t, "exit 1", nil)
	lock := filepath.Join(g.dir, "lock")
	g.r.ytdlp = fakeYtDlp(t, fmt.Sprintf(`case "$*" in *--cookies*) ;; *) echo '%[1]s' >&2; exit 1;; esac
mkdir %[2]s || { echo overlap >> %[3]s/runs; exit 1; }
sleep 0.05
rmdir %[2]s
echo 'ERROR: Video unavailable' >&2; exit 1`, ytdlpBot, lock, g.dir))
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			_, err := g.r.Resolve(source.WithUrgency(t.Context(), source.Due), fmt.Sprintf("parallel%03d", i), PreferOpus)
			assert.ErrorIs(t, err, ErrUnavailable)
		})
	}
	wg.Wait()
	assert.Zero(t, g.runs("overlap"))
}

func TestWhatTheSignedRunLacksIsSaid(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Options)
		code   source.CodeError
	}{
		{"no deno", func(o *Options) { o.JSRuntime = "" }, source.ErrRefusedNeedsJSRuntime},
		{"no yt-dlp", func(o *Options) { o.YtDlp = "" }, source.ErrRefusedNeedsYtDlp},
		{"no session", noSession, source.ErrBotCheck},
		{"nothing at all", func(o *Options) { *o = Options{Base: o.Base} }, source.ErrBotCheck},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRefusedRig(t, "exit 1", tt.change)
			for range 2 { // fresh, and while the refusal lasts
				err := g.resolve(t, source.Due)
				var coded source.CodeError
				require.ErrorAs(t, err, &coded)
				assert.Equal(t, tt.code, coded)
				assert.True(t, source.ConnectionRefused(err))
			}
			assert.Zero(t, g.runs("signed"))
		})
	}
}

// moving is a Resolver on a network the test can change.
func moving(t *testing.T, f *fakeYT, o Options) (*Resolver, func(address string)) {
	t.Helper()
	var addr atomic.Value
	addr.Store(link.Address{V4: netip.MustParseAddr("10.2.0.2")})
	f.set(func(f *fakeYT) { f.address = "10.2.0.2" })
	o.Base, o.Conn = f.URL, NewConn(link.NewAt(func() link.Address { return addr.Load().(link.Address) }), "")
	return New(o), func(a string) {
		f.set(func(f *fakeYT) { f.address = a })
		addr.Store(link.Address{V4: netip.MustParseAddr(a)})
	}
}

func TestAnotherNetworkStartsOver(t *testing.T) {
	f := blockedYT(t)
	r, move := moving(t, f, Options{})
	due := source.WithUrgency(t.Context(), source.Due)
	_, err := r.Resolve(due, testVideoID, PreferOpus)
	require.ErrorIs(t, err, source.ErrBotCheck)
	f.set(func(f *fakeYT) { f.playerBody = "" })
	move("192.168.1.5")
	_, err = r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err, "the refusal was about the old address")
	assert.Equal(t, 2, f.get(func(f *fakeYT) int { return f.visitorHits }), "with a visitor of its own")
}

func TestAURLFromTheOldAddressIsResolvedAgain(t *testing.T) {
	for name, noticed := range map[string]bool{"change noticed": true, "same local address": false} {
		t.Run(name, func(t *testing.T) {
			f := newFakeYT(t, 5_000_000)
			r, move := moving(t, f, Options{})
			p := NewProxy(r)
			t.Cleanup(func() { p.Close() })
			u, err := p.URL(source.WithUrgency(t.Context(), source.Queued), testVideoID, PreferOpus)
			require.NoError(t, err)
			if noticed {
				move("192.168.1.5")
			} else {
				f.set(func(f *fakeYT) { f.address = "198.51.100.7" })
			}
			resp, body := fetch(t, http.MethodGet, u, "")
			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.True(t, bytes.Equal(f.data, body))
			assert.Equal(t, 2, f.get(func(f *fakeYT) int { return f.playerHits }))
			if noticed {
				assert.Zero(t, f.get(func(f *fakeYT) int { return f.refusals }), "the old URL isn't even tried")
			}
		})
	}
}

// A yt-dlp run that hangs on the old network gives way to the new one.
func TestAnExtractionMovesToTheNewNetwork(t *testing.T) {
	f := blockedYT(t)
	started := filepath.Join(t.TempDir(), "started")
	r, move := moving(t, f, Options{YtDlp: fakeYtDlp(t, "touch "+started+"; exec sleep 30")})
	go func() {
		for {
			if _, err := os.Stat(started); !errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		f.set(func(f *fakeYT) { f.playerBody = "" })
		move("192.168.1.5")
	}()
	start := time.Now()
	_, err := r.Resolve(source.WithUrgency(t.Context(), source.Due), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 10*time.Second)
}

func TestDownloadsThroughTheProxyNeverSignIn(t *testing.T) {
	for name, u := range map[string]source.Urgency{"download": source.Background, "player": source.Queued} {
		t.Run(name, func(t *testing.T) {
			f := newFakeYT(t, 2_000_000)
			signed := filepath.Join(t.TempDir(), "signed")
			r, _ := moving(t, f, Options{JSRuntime: fakeDeno, Session: func() string { return testCookie },
				YtDlp: fakeYtDlp(t, `case "$*" in *--cookies*) touch `+signed+`;; esac; exit 1`)})
			p := NewProxy(r)
			t.Cleanup(func() { p.Close() })
			raw, err := p.URL(source.WithUrgency(t.Context(), u), testVideoID, PreferOpus)
			require.NoError(t, err)
			p.SetDue([]string{testVideoID})
			f.set(func(f *fakeYT) { f.playerBody, f.address = botCheck, "elsewhere" })
			resp, _ := fetch(t, http.MethodGet, raw, "")
			assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
			_, err = os.Stat(signed)
			assert.Equal(t, u == source.Background, errors.Is(err, os.ErrNotExist))
		})
	}
}
