package stream

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dueCtx(t *testing.T) context.Context { return source.WithUrgency(t.Context(), source.Due) }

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

// A 429 on another request holds lookups back for a moment. That refuses no
// visitor, and a play that joins a lookup made ahead of time isn't stopped by
// a hold that only stops the less urgent one.
func TestAHoldStopsOnlyWhatIsNotDue(t *testing.T) {
	st := testenv.NewSteps(t)
	f := newFakeYT(t, 2_000_000)
	asking, answer := make(chan struct{}), make(chan struct{})
	f.visitorGate = func() { asking <- struct{}{}; <-answer }
	r := New(Options{Base: f.URL})

	st.Step("a play joins a lookup made ahead of time, which the hold stops")
	ahead, played := make(chan error, 1), make(chan error, 1)
	go func() { _, err := r.Resolve(t.Context(), testVideoID, PreferOpus); ahead <- err }()
	<-asking
	f.set(func(f *fakeYT) { f.limited = "1" })
	body, err := r.playerRequest(dueCtx(t), clients[0], testVideoID, "")
	require.Error(st, err, string(body))
	f.set(func(f *fakeYT) { f.limited = "" })
	go func() { _, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus); played <- err }()
	require.Eventually(st, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		fl := r.flights[cacheKey{testVideoID, PreferOpus}]
		return fl != nil && fl.waiting == 2
	}, testenv.Wait, time.Millisecond)
	close(answer)
	require.ErrorIs(st, <-ahead, source.ErrRateLimited)
	require.NoError(st, <-played)

	st.Step("another lookup waits the hold out, then asks with the same visitor")
	_, err = r.Resolve(t.Context(), "AAAAAAAAAAA", PreferOpus)
	require.ErrorIs(st, err, source.ErrRateLimited)
	held, ok := source.HeldFor(err)
	assert.True(st, ok)
	assert.Positive(st, held)
	require.Eventually(st, func() bool {
		_, err = r.Resolve(t.Context(), "AAAAAAAAAAA", PreferOpus)
		return err == nil
	}, testenv.Wait, 50*time.Millisecond)
	assert.NotEmpty(st, f.visitorSeen[len(f.visitorSeen)-1])
}
