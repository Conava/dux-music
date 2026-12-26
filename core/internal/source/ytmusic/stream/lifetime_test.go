package stream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dueCtx(t *testing.T) context.Context { return source.WithUrgency(t.Context(), source.Due) }

func TestARefusalOutlivesTheResolver(t *testing.T) {
	g := newRefusedRig(t)
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
	asked := g.asked()
	again := New(Options{Base: g.URL, YtDlp: g.r.ytdlp, Conn: g.r.conn})
	g.r.Close()
	g.r = again
	require.ErrorIs(t, g.resolve(t, source.Due), source.ErrBotCheck)
	assert.Equal(t, asked, g.asked())
}

// mpv opens the next track's URL long before it plays.
func TestTheNextTracksURLIsNotDueWhenItIsOpened(t *testing.T) {
	g := newRefusedRig(t)
	g.recover()
	p := NewProxy(g.r)
	t.Cleanup(func() { p.Close() })
	u, err := p.URL(source.WithUrgency(t.Context(), source.Queued), testVideoID, PreferOpus)
	require.NoError(t, err)
	require.True(t, g.r.conn.refusal.begin(t.Context(), &refused{code: source.ErrBotCheck, reason: "not a bot"}))
	g.set(func(f *fakeYT) { f.address = "elsewhere" })
	g.clock.add(askEvery)
	asked := g.asked()
	p.SetDue([]string{"AAAAAAAAAAA"})
	resp, _ := fetch(t, http.MethodGet, u, "")
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Equal(t, asked, g.asked(), "not due, so the player isn't asked")
	p.SetDue([]string{"AAAAAAAAAAA", testVideoID})
	_, _ = fetch(t, http.MethodGet, u, "")
	assert.Greater(t, g.asked(), asked)
}

// A 429 on another request holds the visitor request back for a moment. That
// refuses no visitor, so the next lookup asks for one again.
func TestAHoldIsNoRefusedVisitor(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	r := New(Options{Base: f.URL})
	f.set(func(f *fakeYT) { f.limited = "1" })
	body, err := r.playerRequest(dueCtx(t), clients[0], testVideoID, "")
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

// A play that joins a lookup made ahead of time is not stopped by a hold that
// only stops the less urgent one.
func TestAPlayAsksAgainWhenTheLookupItJoinedWasHeld(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	asking, answer := make(chan struct{}), make(chan struct{})
	f.visitorGate = func() { asking <- struct{}{}; <-answer }
	r := New(Options{Base: f.URL})
	ahead, played := make(chan error, 1), make(chan error, 1)
	go func() { _, err := r.Resolve(t.Context(), testVideoID, PreferOpus); ahead <- err }()
	<-asking
	f.set(func(f *fakeYT) { f.limited = "60" })
	_, err := r.playerRequest(dueCtx(t), clients[0], testVideoID, "")
	require.Error(t, err)
	f.set(func(f *fakeYT) { f.limited = "" })
	go func() { _, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus); played <- err }()
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		fl := r.flights[cacheKey{testVideoID, PreferOpus}]
		return fl != nil && fl.waiting == 2
	}, testenv.Wait, time.Millisecond)
	close(answer)
	require.ErrorIs(t, <-ahead, source.ErrRateLimited)
	require.NoError(t, <-played)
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
			r := New(Options{Base: blockedYT(t).URL, YtDlp: fakeYtDlp(t, "sleep 60 >/dev/null 2>&1 & echo $! > "+child+"; "+end)})
			ctx, cancel := context.WithCancel(dueCtx(t))
			defer cancel()
			done := make(chan struct{})
			go func() { _, _ = r.Resolve(ctx, testVideoID, PreferOpus); close(done) }()
			pid := readPID(t, child)
			if name == "cancelled" {
				require.True(t, alive(pid))
				cancel()
			}
			<-done
			r.Close()
			assert.Eventually(t, func() bool { return !alive(pid) }, testenv.Wait, time.Millisecond)
			if alive(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
	}
}

func TestAClosedResolverStartsNothing(t *testing.T) {
	g := newRefusedRig(t)
	g.r.Close()
	assert.True(t, errors.Is(g.resolve(t, source.Due), errClosed))
	assert.Zero(t, g.asked())
}
