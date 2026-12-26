package aifilter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return data
}

func TestParseLabel(t *testing.T) {
	cases := map[string]struct {
		file, id string
		want     State
		wantErr  bool
	}{
		"the AI label":                 {"next-ai.json", "eQJ9IWoclhk", AI, false},
		"a track without badges":       {"next-clean.json", "emaSp37yESM", Clean, false},
		"another badge":                {"next-other-badge.json", "emaSp37yESM", Clean, false},
		"another video in the answer":  {"next-ai.json", "emaSp37yESM", Unknown, true},
		"an answer without the player": {"next-no-overlay.json", "emaSp37yESM", Unknown, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ParseLabel(fixture(t, c.file), c.id)
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.wantErr, err != nil)
		})
	}
}

func TestParseLabelOnlyTakesTheLabelsDocument(t *testing.T) {
	ai := string(fixture(t, "next-ai.json"))
	for name, url := range map[string]string{
		"a scheme and a query":   "https://support.google.com/youtube/answer/15447836?hl=de&x=1",
		"no scheme":              "//support.google.com/youtube/answer/15447836",
		"a trailing slash":       "//support.google.com/youtube/answer/15447836/",
		"upper case in the host": "//Support.Google.com/youtube/answer/15447836",
	} {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(ai, "//support.google.com/youtube/answer/15447836?hl=en", url, 1)
			got, err := ParseLabel([]byte(body), "eQJ9IWoclhk")
			require.NoError(t, err)
			assert.Equal(t, AI, got)
		})
	}
	for name, url := range map[string]string{
		"another document":  "//support.google.com/youtube/answer/154478360",
		"another host":      "//evil.example/youtube/answer/15447836",
		"the id in a query": "//support.google.com/youtube/answer/1?x=/youtube/answer/15447836",
	} {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(ai, "//support.google.com/youtube/answer/15447836?hl=en", url, 1)
			got, err := ParseLabel([]byte(body), "eQJ9IWoclhk")
			require.NoError(t, err)
			assert.Equal(t, Clean, got)
		})
	}
}

func TestParseLabelGarbageIsUnknown(t *testing.T) {
	for _, in := range []string{"", "not json", "[]", `{"currentVideoEndpoint":5}`, `{"playerOverlays":[1,2]}`} {
		got, err := ParseLabel([]byte(in), "eQJ9IWoclhk")
		assert.Equal(t, Unknown, got, in)
		assert.Error(t, err, in)
	}
}

type labelServer struct {
	*httptest.Server
	mu      sync.Mutex
	hits    map[string]int
	status  int
	lastReq *http.Request
	lastRaw map[string]any
	gate    chan struct{}
	live    atomic.Int32
	peak    atomic.Int32
	labeled map[string]bool
	huge    bool
	delay   time.Duration
	// hang never answers this id; limit answers it with 429.
	hang, limit string
	// redirect sends a HEAD request to this address; opened counts them.
	redirect string
}

func newLabelServer(t *testing.T, labelled ...string) *labelServer {
	s := &labelServer{hits: map[string]int{}, labeled: map[string]bool{}}
	for _, id := range labelled {
		s.labeled[id] = true
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			s.mu.Lock()
			s.hits["HEAD"]++
			redirect := s.redirect
			s.mu.Unlock()
			if redirect != "" {
				http.Redirect(w, r, redirect, http.StatusFound)
			}
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		id, _ := body["videoId"].(string)
		n := s.live.Add(1)
		defer s.live.Add(-1)
		for {
			p := s.peak.Load()
			if n <= p || s.peak.CompareAndSwap(p, n) {
				break
			}
		}
		s.mu.Lock()
		s.hits[id]++
		s.lastReq, s.lastRaw = r, body
		status, gate, huge, delay := s.status, s.gate, s.huge, s.delay
		hang, limit := s.hang, s.limit
		s.mu.Unlock()
		if id == hang {
			<-r.Context().Done()
			return
		}
		if id == limit {
			time.Sleep(150 * time.Millisecond)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		file := "next-clean.json"
		if s.labeled[id] {
			file = "next-ai.json"
		}
		data := fixture(t, file)
		// The fixtures name one video each; the server answers for the asked one.
		data = []byte(strings.NewReplacer("eQJ9IWoclhk", id, "emaSp37yESM", id).Replace(string(data)))
		if huge {
			// still valid JSON when cut at the cap
			data = append(data, strings.Repeat(" ", 200_000)...)
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *labelServer) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[id]
}

func newTestChecker(t *testing.T, srv *labelServer, clk *clock, dir string) *Checker {
	return closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Lang: "de", Region: "DE", Dir: dir, Now: clk.Now, Timeout: time.Second}))
}

// closed closes c when the test ends, so nothing it asks or writes outlives it.
func closed[C interface{ Close() }](t *testing.T, c C) C {
	t.Cleanup(c.Close)
	return c
}

func ids(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("track%06d", i)
	}
	return out
}

func TestCheckerAsksAnonymouslyWithTheMask(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA", "aaaaaaaaaaB"}, 0)
	assert.Equal(t, AI, got["aaaaaaaaaaA"])
	assert.Equal(t, Clean, got["aaaaaaaaaaB"])

	srv.mu.Lock()
	defer srv.mu.Unlock()
	r := srv.lastReq
	assert.Equal(t, "/youtubei/v1/next", r.URL.Path)
	assert.Contains(t, r.URL.Query().Get("fields"), "playerOverlays/playerOverlayRenderer/subtitleBadges/")
	assert.Contains(t, r.URL.Query().Get("fields"), "currentVideoEndpoint/watchEndpoint/videoId")
	for _, h := range []string{"Cookie", "Authorization", "X-Goog-Authuser", "X-Goog-Pageid"} {
		assert.Empty(t, r.Header.Get(h), h)
	}
	client := srv.lastRaw["context"].(map[string]any)["client"].(map[string]any)
	assert.Equal(t, "ANDROID_MUSIC", client["clientName"])
	assert.Equal(t, "9.49.51", client["clientVersion"])
	assert.Equal(t, "de", client["hl"])
	assert.Equal(t, "DE", client["gl"])
}

func TestCheckerRemembersAnswers(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	clk := &clock{}
	clk.now.Store(1_000_000)
	dir := t.TempDir()
	c := newTestChecker(t, srv, clk, dir)
	c.Check(context.Background(), []string{"aaaaaaaaaaA", "aaaaaaaaaaB"}, 0)
	assert.Equal(t, AI, c.Known("aaaaaaaaaaA"))
	assert.Equal(t, Clean, c.Known("aaaaaaaaaaB"))
	assert.Equal(t, Unknown, c.Known("aaaaaaaaaaC"))

	c.Check(context.Background(), []string{"aaaaaaaaaaA", "aaaaaaaaaaB"}, 0)
	assert.Equal(t, 1, srv.count("aaaaaaaaaaA"))
	assert.Equal(t, 1, srv.count("aaaaaaaaaaB"))

	// Both verdicts stay across a restart; a clean one is asked again after weeks.
	c.Flush()
	again := newTestChecker(t, srv, clk, dir)
	assert.Equal(t, AI, again.Known("aaaaaaaaaaA"))
	assert.Equal(t, Clean, again.Known("aaaaaaaaaaB"))
	clk.advance(negativeTTL + time.Minute)
	assert.Equal(t, Unknown, again.Known("aaaaaaaaaaB"))
	assert.Equal(t, Unknown, c.Known("aaaaaaaaaaB"))
	c.Check(context.Background(), []string{"aaaaaaaaaaB"}, 0)
	assert.Equal(t, 2, srv.count("aaaaaaaaaaB"))
}

func TestCheckerAsksOnlySoManyAtATime(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		workers, want, asked int
	}{
		{"by default", 0, 24, 40},
		{"as configured", 3, 3, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newLabelServer(t)
			srv.gate = make(chan struct{})
			clk := &clock{}
			clk.now.Store(1_000_000)
			c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: t.TempDir(), Now: clk.Now, Timeout: time.Second, Workers: tc.workers}))
			done := make(chan map[string]State)
			go func() { done <- c.CheckAt(context.Background(), ids(tc.asked), 0, Search) }()
			require.Eventually(t, func() bool { return int(srv.live.Load()) == tc.want }, testenv.Wait, 5*time.Millisecond)
			time.Sleep(50 * time.Millisecond)
			assert.EqualValues(t, tc.want, srv.peak.Load())
			close(srv.gate)
			assert.Len(t, <-done, tc.asked)
			assert.EqualValues(t, tc.want, srv.peak.Load())
		})
	}
}

func TestCheckerAsksOncePerTrackAtATime(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	var wg sync.WaitGroup
	results := make([]map[string]State, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
		}()
	}
	require.Eventually(t, func() bool { return srv.live.Load() == 1 }, testenv.Wait, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	close(srv.gate)
	wg.Wait()
	assert.Equal(t, 1, srv.count("aaaaaaaaaaA"))
	for _, r := range results {
		assert.Equal(t, AI, r["aaaaaaaaaaA"])
	}
}

func TestCheckerBacksOffTogetherAfterAFailure(t *testing.T) {
	for name, status := range map[string]int{"too many requests": 429, "a server error": 500} {
		t.Run(name, func(t *testing.T) {
			srv := newLabelServer(t)
			srv.status = status
			clk := &clock{}
			clk.now.Store(1_000_000)
			c := newTestChecker(t, srv, clk, t.TempDir())
			got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
			assert.Equal(t, Unknown, got["aaaaaaaaaaA"])

			// Another track waits out the same pause.
			srv.mu.Lock()
			srv.status = 0
			srv.mu.Unlock()
			got = c.Check(context.Background(), []string{"aaaaaaaaaaB"}, 0)
			assert.Equal(t, Unknown, got["aaaaaaaaaaB"])
			assert.Equal(t, 0, srv.count("aaaaaaaaaaB"))

			// a second failure after the pause makes the next pause longer
			srv.mu.Lock()
			srv.status = status
			srv.mu.Unlock()
			clk.advance(backoffFirst + time.Second)
			c.Check(context.Background(), []string{"aaaaaaaaaaC"}, 0)
			assert.Equal(t, 1, srv.count("aaaaaaaaaaC"))
			srv.mu.Lock()
			srv.status = 0
			srv.mu.Unlock()
			clk.advance(backoffFirst + time.Second)
			c.Check(context.Background(), []string{"aaaaaaaaaaD"}, 0)
			assert.Equal(t, 0, srv.count("aaaaaaaaaaD"), "still paused")

			clk.advance(11 * time.Minute)
			got = c.Check(context.Background(), []string{"aaaaaaaaaaB", "aaaaaaaaaaA"}, 0)
			assert.Equal(t, Clean, got["aaaaaaaaaaB"])
			assert.Equal(t, Clean, got["aaaaaaaaaaA"])
		})
	}
}

func TestCheckerLeavesATrackUnknownWithoutAUsableAnswer(t *testing.T) {
	for name, spoil := range map[string]func(*labelServer){
		"an unreachable service": func(s *labelServer) { s.Close() },
		"a body beyond the cap":  func(s *labelServer) { s.huge, s.labeled["aaaaaaaaaaA"] = true, true },
		"a slow answer":          func(s *labelServer) { s.delay = 5 * time.Second },
	} {
		t.Run(name, func(t *testing.T) {
			srv := newLabelServer(t)
			spoil(srv)
			clk := &clock{}
			clk.now.Store(1_000_000)
			c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: t.TempDir(), Now: clk.Now, Timeout: 100 * time.Millisecond}))
			start := time.Now()
			got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
			assert.Less(t, time.Since(start), 2*time.Second)
			assert.Equal(t, Unknown, got["aaaaaaaaaaA"])
			assert.Equal(t, Unknown, c.Known("aaaaaaaaaaA"))
		})
	}
}

func TestCheckerAFailedTrackIsAskedAgainLater(t *testing.T) {
	srv := newLabelServer(t)
	srv.status = 404
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
	c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
	assert.Equal(t, 1, srv.count("aaaaaaaaaaA"), "not at once")
	srv.mu.Lock()
	srv.status = 0
	srv.mu.Unlock()
	clk.advance(failedTTL + time.Second)
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
	assert.Equal(t, Clean, got["aaaaaaaaaaA"])
}

func TestCheckerIgnoresIDsThatAreNoVideos(t *testing.T) {
	srv := newLabelServer(t)
	c := newTestChecker(t, srv, &clock{}, t.TempDir())
	got := c.Check(context.Background(), []string{"", "short", "../../etc/passwd", "aaaaaaaaaa\n"}, 0)
	assert.Empty(t, got)
	assert.Equal(t, 0, len(srv.hits))
}

func TestCheckerKeepsAtMostTheNewestPositives(t *testing.T) {
	srv := newLabelServer(t)
	clk := &clock{}
	clk.now.Store(1_000_000)
	dir := t.TempDir()
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir, Now: clk.Now, Timeout: time.Second, MaxLabelled: 5}))
	for _, id := range ids(8) {
		srv.mu.Lock()
		srv.labeled[id] = true
		srv.mu.Unlock()
		c.Check(context.Background(), []string{id}, 0)
	}
	all := ids(8)
	assert.Equal(t, Unknown, c.Known(all[0]))
	assert.Equal(t, Unknown, c.Known(all[2]))
	assert.Equal(t, AI, c.Known(all[3]))
	assert.Equal(t, AI, c.Known(all[7]))
	c.Flush()
	data, err := os.ReadFile(filepath.Join(dir, labelledFile))
	require.NoError(t, err)
	assert.Equal(t, 5, len(strings.Fields(string(data))))
}

func TestCheckerIgnoresADamagedLabelFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, labelledFile), []byte("aaaaaaaaaaA\n../x\n\nbad id\naaaaaaaaaaB\n"), 0o600))
	c := closed(t, NewChecker(CheckerOptions{Dir: dir}))
	assert.Equal(t, AI, c.Known("aaaaaaaaaaA"))
	assert.Equal(t, AI, c.Known("aaaaaaaaaaB"))
	assert.Equal(t, Unknown, c.Known("bad id"))
}

func TestCheckerReturnsAtItsBudgetAndKeepsTheLateVerdict(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	start := time.Now()
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 100*time.Millisecond)
	assert.Equal(t, Unknown, got["aaaaaaaaaaA"])
	assert.Less(t, time.Since(start), time.Second)
	close(srv.gate)
	require.Eventually(t, func() bool { return c.Known("aaaaaaaaaaA") == AI }, testenv.Wait, 5*time.Millisecond,
		"the request went on and its verdict applies from the next answer")
}

func TestCheckerDropsTheRequestsOfACancelledCaller(t *testing.T) {
	srv := newLabelServer(t)
	srv.gate = make(chan struct{})
	defer close(srv.gate)
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Check(ctx, []string{"aaaaaaaaaaA"}, 0); close(done) }()
	require.Eventually(t, func() bool { return srv.live.Load() == 1 }, testenv.Wait, 5*time.Millisecond)
	cancel()
	<-done
	require.Eventually(t, func() bool { return srv.live.Load() == 0 }, testenv.Wait, 5*time.Millisecond, "the request is cut")
	// The cut is no failure: no pause, no per-track wait.
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 50*time.Millisecond)
	assert.Equal(t, Unknown, got["aaaaaaaaaaA"])
	assert.Equal(t, 2, srv.count("aaaaaaaaaaA"))
}

func TestCheckerKeepsAFlightAnotherCallerStillWaitsFor(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan struct{})
	go func() { c.Check(ctx, []string{"aaaaaaaaaaA"}, 0); close(first) }()
	require.Eventually(t, func() bool { return srv.live.Load() == 1 }, testenv.Wait, 5*time.Millisecond)
	second := make(chan map[string]State, 1)
	go func() { second <- c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-first
	close(srv.gate)
	assert.Equal(t, AI, (<-second)["aaaaaaaaaaA"])
}

func TestCheckerStopsWaitingOnAServiceThatAnsweredNothingInAWholeBudget(t *testing.T) {
	srv := newLabelServer(t)
	srv.gate = make(chan struct{})
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 50*time.Millisecond)

	start := time.Now()
	c.Check(context.Background(), []string{"bbbbbbbbbbB"}, 5*time.Second)
	assert.Less(t, time.Since(start), 500*time.Millisecond, "the next page doesn't wait for the same stall")

	close(srv.gate)
	require.Eventually(t, func() bool { return c.Known("bbbbbbbbbbB") == Clean }, testenv.Wait, 5*time.Millisecond,
		"the unwaited request still stores its verdict")
	srv.gate = nil
	got := c.Check(context.Background(), []string{"ccccccccccC"}, time.Second)
	assert.Equal(t, Clean, got["ccccccccccC"], "an answer ends the pause: the check waits again")
}

func TestCheckerPrefetchReturnsAtOnceAndKeepsTheVerdicts(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, t.TempDir())
	// The service holds every answer back, so this returns without one.
	c.Prefetch([]string{"aaaaaaaaaaA", "bbbbbbbbbbB"})
	assert.Equal(t, Unknown, c.Known("aaaaaaaaaaA"))
	close(srv.gate)
	require.Eventually(t, func() bool { return c.Known("aaaaaaaaaaA") == AI && c.Known("bbbbbbbbbbB") == Clean }, testenv.Wait, 5*time.Millisecond)
}

func TestCheckerAFailedBurstIsOneStrike(t *testing.T) {
	srv := newLabelServer(t)
	srv.status = 503
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := newTestChecker(t, srv, clk, "")
	c.Check(context.Background(), ids(24), 0)
	assert.LessOrEqual(t, c.pausedTo.Sub(clk.Now()), backoffFirst, "24 requests of one outage are one failure")
	assert.Equal(t, 1, c.fails)
}

func TestCheckerStartsAFreshCheckWhenTheOneItCouldJoinWasDropped(t *testing.T) {
	srv := newLabelServer(t, "aaaaaaaaaaA")
	clk := &clock{}
	clk.now.Store(1_000_000)
	for range 200 {
		c := newTestChecker(t, srv, clk, "")
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(200 * time.Microsecond); cancel() }()
		c.Check(ctx, []string{"aaaaaaaaaaA"}, 0)
		got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, time.Second)
		require.Equal(t, AI, got["aaaaaaaaaaA"], "a caller with time to wait gets the verdict")
	}
}

func TestCheckerAnswersASearchAheadOfQueuedBackgroundChecks(t *testing.T) {
	srv := newLabelServer(t)
	srv.delay = 200 * time.Millisecond
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Now: clk.Now, Timeout: time.Second, Workers: 4}))
	c.Prefetch(ids(150))

	got := c.CheckAt(context.Background(), []string{"searchtrk01", "searchtrk02"}, time.Second, Search)
	assert.Equal(t, Clean, got["searchtrk01"])
	assert.Equal(t, Clean, got["searchtrk02"])
	assert.Less(t, srv.requests(), 20, "one round, with a worker kept free for it, not behind the 150 queued checks")
}

func TestCheckerDoesNotWaitForACheckItCannotAnswerInTime(t *testing.T) {
	srv := newLabelServer(t)
	srv.gate = make(chan struct{})
	defer close(srv.gate)
	clk := &clock{}
	clk.now.Store(1_000_000)
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Now: clk.Now, Timeout: testenv.Wait, Workers: 4}))
	go c.Check(context.Background(), ids(100), 0)
	// Nothing is answered, so the queue is full once every track is in it.
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.flights) == 100
	}, testenv.Wait, time.Millisecond)

	// The queue ahead takes several times this budget.
	start := time.Now()
	got := c.Check(context.Background(), []string{"lasttrack01"}, 3*time.Second)
	assert.Equal(t, Unknown, got["lasttrack01"])
	assert.Less(t, time.Since(start), 2*time.Second, "a page behind a full queue is shown at once")
}

func TestCheckerCapsACleanVerdictFromAClockThatWasAhead(t *testing.T) {
	dir := t.TempDir()
	far := time.Now().Add(100 * 24 * time.Hour).Unix()
	require.NoError(t, os.WriteFile(filepath.Join(dir, cleanFile), []byte(fmt.Sprintf("aaaaaaaaaaA %d\n", far)), 0o600))
	clk := &clock{}
	clk.now.Store(time.Now().Unix())
	c := closed(t, NewChecker(CheckerOptions{Base: "http://127.0.0.1:1", Dir: dir, Now: clk.Now}))
	assert.Equal(t, Clean, c.Known("aaaaaaaaaaA"))
	clk.advance(negativeTTL + time.Hour)
	assert.Equal(t, Unknown, c.Known("aaaaaaaaaaA"), "the verdict lives its lifetime from now, not from the stamp")
}

func TestCheckerAHungRequestDoesNotPauseChecksThatAreAnswered(t *testing.T) {
	srv := newLabelServer(t)
	srv.hang = "hunghunghun"
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Timeout: 300 * time.Millisecond}))
	go c.Check(context.Background(), []string{srv.hang}, 0)
	require.Eventually(t, func() bool { return srv.count(srv.hang) == 1 }, testenv.Wait, time.Millisecond)
	for _, id := range ids(5) {
		c.Check(context.Background(), []string{id}, time.Second)
	}
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.failed[srv.hang].IsZero()
	}, testenv.Wait, 10*time.Millisecond, "the hung track is marked failed")

	got := c.CheckAt(context.Background(), []string{"searchtrack"}, time.Second, Search)
	assert.Equal(t, Clean, got["searchtrack"], "answers came while it hung: the service is up")
}

func TestCheckerATimeoutWithNoAnswerInBetweenPausesEveryCheck(t *testing.T) {
	srv := newLabelServer(t)
	srv.hang = "hunghunghun"
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Timeout: 100 * time.Millisecond}))
	c.Check(context.Background(), []string{srv.hang}, 0)
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
	assert.Equal(t, Unknown, got["aaaaaaaaaaA"])
	assert.Equal(t, 0, srv.count("aaaaaaaaaaA"), "nothing answered since: the service is out")
}

func TestCheckerATooManyRequestsPausesAtOnceThoughOthersAnswered(t *testing.T) {
	srv := newLabelServer(t)
	srv.limit = "limitedtrk1"
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Timeout: time.Second}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Check(context.Background(), []string{srv.limit}, 0)
	}()
	require.Eventually(t, func() bool { return srv.count(srv.limit) == 1 }, testenv.Wait, time.Millisecond)
	require.Equal(t, Clean, c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)["aaaaaaaaaaA"], "answered while the limited one was out")
	<-done

	got := c.Check(context.Background(), []string{"bbbbbbbbbbB"}, 0)
	assert.Equal(t, Unknown, got["bbbbbbbbbbB"])
	assert.Equal(t, 0, srv.count("bbbbbbbbbbB"))
}

func TestCheckerTheFirstAnswerSetsTheLatencyAsMeasured(t *testing.T) {
	srv := newLabelServer(t)
	srv.delay = 400 * time.Millisecond
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL}))
	c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
	c.mu.Lock()
	defer c.mu.Unlock()
	assert.Greater(t, c.latency, 350*time.Millisecond)
}

func TestCheckerOpenReachesTheServiceButNotWhereItRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	t.Cleanup(other.Close)
	srv := newLabelServer(t)
	srv.redirect = other.URL
	c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL}))
	c.Open()
	require.Eventually(t, func() bool { return srv.count("HEAD") == 1 }, testenv.Wait, time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	assert.Zero(t, elsewhere.Load(), "a redirect to a consent page is not followed")
}

func TestCheckerOpenAsksOnlyWhenTheConnectionIsWorthOpening(t *testing.T) {
	t.Run("a warm connection is left alone", func(t *testing.T) {
		srv := newLabelServer(t)
		clk := &clock{}
		clk.now.Store(1_000_000)
		c := newTestChecker(t, srv, clk, "")
		c.Check(context.Background(), []string{"aaaaaaaaaaA"}, 0)
		c.Open()
		time.Sleep(100 * time.Millisecond)
		assert.Zero(t, srv.count("HEAD"), "the connection is warm")

		clk.advance(11 * time.Second)
		c.Open()
		require.Eventually(t, func() bool { return srv.count("HEAD") == 1 }, testenv.Wait, time.Millisecond, "idle for longer than a connection lives")
	})
	t.Run("nothing on a metered connection or while backing off", func(t *testing.T) {
		srv := newLabelServer(t)
		var metered atomic.Bool
		metered.Store(true)
		c := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Metered: metered.Load}))
		c.Open()
		time.Sleep(100 * time.Millisecond)
		assert.Zero(t, srv.count("HEAD"), "metered")

		metered.Store(false)
		srv.limit = "limitedtrk1"
		c.Check(context.Background(), []string{srv.limit}, 0)
		c.Open()
		time.Sleep(100 * time.Millisecond)
		assert.Zero(t, srv.count("HEAD"), "backing off after a 429")
	})
}
