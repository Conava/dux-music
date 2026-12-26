package stream

import (
	"bytes"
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

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/link"
	"github.com/Conava/dux-music/core/internal/testenv"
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
// refused too.
type refusedRig struct {
	*fakeYT
	r     *Resolver
	clock *clock
	dir   string
	next  int
}

func newRefusedRig(t *testing.T) *refusedRig {
	t.Helper()
	g := &refusedRig{fakeYT: blockedYT(t), clock: &clock{now: time.Now()}, dir: t.TempDir()}
	g.r = New(Options{Base: g.URL, YtDlp: fakeYtDlp(t, fmt.Sprintf("echo run >> %s/runs\necho '%s' >&2; exit 1", g.dir, ytdlpBot))})
	g.r.conn.now = g.clock.read
	return g
}

func (g *refusedRig) runs() int {
	b, _ := os.ReadFile(filepath.Join(g.dir, "runs"))
	return strings.Count(string(b), "run")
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
		{"old yt-dlp", signInWall, "Usage: yt-dlp [OPTIONS]\nyt-dlp: error: no such option: --no-playlist", source.ErrStreamRefused, "no such option: --no-playlist"},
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
			assert.NotContains(t, ytdlpFailure("ERROR: [youtube] x: "+text).Error(), "SECRET", text)
		}
	}
	assert.Equal(t, "Unable to open", shorten("Unable to open /home/x"))
	assert.Equal(t, "a b", shorten("a \n\x1b b"))
}

func TestARefusedConnectionIsLeftAlone(t *testing.T) {
	st := testenv.NewSteps(t)
	g := newRefusedRig(t)
	assert.Zero(st, g.r.StreamsWait())

	st.Step("one round finds it out")
	require.ErrorIs(st, g.resolve(t, source.Download), source.ErrBotCheck)
	assert.Equal(st, 3, g.asked(), "once with the visitor, once without, once as the second client")
	assert.Equal(st, 1, g.get(func(f *fakeYT) int { return f.visitorHits }))
	assert.Equal(st, []string{"CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D", "", ""}, g.visitorSeen)
	assert.Equal(st, 1, g.runs())

	st.Step("nothing is asked again right away, and downloads know how long to wait")
	for range 20 {
		require.ErrorIs(st, g.resolve(t, source.Background), source.ErrBotCheck)
		require.ErrorIs(st, g.resolve(t, source.Queued), source.ErrBotCheck)
		require.ErrorIs(st, g.resolve(t, source.Due), source.ErrBotCheck)
	}
	assert.Equal(st, 3, g.asked())
	g.clock.add(time.Minute)
	assert.Equal(st, refusalPeriod-time.Minute, g.r.StreamsWait())

	st.Step("a due play asks once per interval")
	for range 5 {
		g.clock.add(askEvery)
		for range 3 {
			require.ErrorIs(st, g.resolve(t, source.Due), source.ErrBotCheck)
		}
	}
	assert.Equal(st, 8, g.asked())
	assert.Equal(st, 1, g.get(func(f *fakeYT) int { return f.visitorHits }), "no new visitor")
	assert.Equal(st, 1, g.runs(), "and no yt-dlp")

	st.Step("a resolver built again on the same connection remembers it")
	again := New(Options{Base: g.URL, YtDlp: g.r.ytdlp, Conn: g.r.conn})
	g.r.Close()
	g.r = again
	require.ErrorIs(st, g.resolve(t, source.Background), source.ErrBotCheck)
	assert.Equal(st, 8, g.asked())

	st.Step("it is forgotten in the end")
	g.clock.add(refusalPeriod)
	assert.Zero(st, g.r.StreamsWait())
	require.Error(st, g.resolve(t, source.Background))
	assert.Equal(st, 2, g.runs())

	st.Step("a play that works ends it for everything else")
	g.recover()
	require.Error(st, g.resolve(t, source.Background))
	g.clock.add(askEvery)
	require.NoError(st, g.resolve(t, source.Due))
	require.NoError(st, g.resolve(t, source.Background))

	st.Step("a closed resolver asks nothing")
	asked := g.asked()
	g.r.Close()
	assert.ErrorIs(st, g.resolve(t, source.Due), errClosed)
	assert.Equal(st, asked, g.asked())
}

func TestRetryAfterSetsTheRefusal(t *testing.T) {
	tests := []struct {
		header string
		period time.Duration
	}{{"300", 5 * time.Minute}, {"1", refusalMin}, {"999999", refusalMax}, {"-", refusalPeriod}}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			g := newRefusedRig(t)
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
			r := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "exit 1")})
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.NoError(t, r.conn.refusal.current())
			f.set(func(f *fakeYT) { f.playerBody = "" })
			_, err = r.Resolve(t.Context(), "AAAAAAAAAAA", PreferOpus)
			assert.NoError(t, err)
		})
	}
}

// moving is a Resolver on a network the test can change.
func moving(t *testing.T, f *fakeYT, o Options) (*Resolver, func(address string)) {
	t.Helper()
	var addr atomic.Value
	addr.Store(link.Address{V4: netip.MustParseAddr("10.2.0.2")})
	f.set(func(f *fakeYT) { f.address = "10.2.0.2" })
	o.Base, o.Conn = f.URL, NewConn(link.NewAt(func() link.Address { return addr.Load().(link.Address) }))
	return New(o), func(a string) {
		f.set(func(f *fakeYT) { f.address = a })
		addr.Store(link.Address{V4: netip.MustParseAddr(a)})
	}
}

func TestAnotherNetworkStartsOver(t *testing.T) {
	st := testenv.NewSteps(t)
	f := blockedYT(t)
	started := filepath.Join(t.TempDir(), "started")
	r, move := moving(t, f, Options{YtDlp: fakeYtDlp(t, "touch "+started+"; exec sleep 30")})

	st.Step("a yt-dlp run that hangs on the old network gives way to the new one")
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
	begun := time.Now()
	_, err := r.Resolve(source.WithUrgency(t.Context(), source.Due), testVideoID, PreferOpus)
	require.NoError(st, err)
	assert.Less(st, time.Since(begun), 10*time.Second)

	st.Step("a refusal was about the old address, and so was the visitor")
	f.set(func(f *fakeYT) { f.playerBody = botCheck })
	r.ytdlpTimeout = 100 * time.Millisecond
	_, err = r.Resolve(source.WithUrgency(t.Context(), source.Due), "AAAAAAAAAAA", PreferOpus)
	require.ErrorIs(st, err, source.ErrBotCheck)
	f.set(func(f *fakeYT) { f.playerBody = "" })
	visitors := f.get(func(f *fakeYT) int { return f.visitorHits })
	move("192.168.7.7")
	_, err = r.Resolve(t.Context(), "BBBBBBBBBBB", PreferOpus)
	require.NoError(st, err)
	assert.Equal(st, visitors+1, f.get(func(f *fakeYT) int { return f.visitorHits }))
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
