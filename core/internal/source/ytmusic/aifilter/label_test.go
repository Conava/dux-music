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

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return data
}

func TestParseLabel(t *testing.T) {
	const labelled, plain = "eQJ9IWoclhk", "emaSp37yESM"
	ai := string(fixture(t, "next-ai.json"))
	linking := func(url string) string {
		return strings.Replace(ai, "//support.google.com/youtube/answer/15447836?hl=en", url, 1)
	}
	file := func(name string) string { return string(fixture(t, name)) }
	cases := map[string]struct {
		body, id string
		want     State // Unknown comes with an error
	}{
		"the AI label":                 {ai, labelled, AI},
		"a track without badges":       {file("next-clean.json"), plain, Clean},
		"another badge":                {file("next-other-badge.json"), plain, Clean},
		"another video in the answer":  {ai, plain, Unknown},
		"an answer without the player": {file("next-no-overlay.json"), plain, Unknown},
		"empty":                        {"", labelled, Unknown},
		"not JSON":                     {"not json", labelled, Unknown},
		"a list":                       {"[]", labelled, Unknown},
		"a video of the wrong type":    {`{"currentVideoEndpoint":5}`, labelled, Unknown},
		"a player of the wrong type":   {`{"playerOverlays":[1,2]}`, labelled, Unknown},

		// only the link to the label's own document counts
		"a scheme and a query":   {linking("https://support.google.com/youtube/answer/15447836?hl=de&x=1"), labelled, AI},
		"no scheme":              {linking("//support.google.com/youtube/answer/15447836"), labelled, AI},
		"a trailing slash":       {linking("//support.google.com/youtube/answer/15447836/"), labelled, AI},
		"upper case in the host": {linking("//Support.Google.com/youtube/answer/15447836"), labelled, AI},
		"another document":       {linking("//support.google.com/youtube/answer/154478360"), labelled, Clean},
		"another host":           {linking("//evil.example/youtube/answer/15447836"), labelled, Clean},
		"the id in a query":      {linking("//support.google.com/youtube/answer/1?x=/youtube/answer/15447836"), labelled, Clean},
		"a link that is no URL":  {linking("http://[::1"), labelled, Clean},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ParseLabel([]byte(c.body), c.id)
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.want == Unknown, err != nil, "%v", err)
		})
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

func testClock() *clock {
	clk := &clock{}
	clk.now.Store(1_000_000)
	return clk
}

// opened is a checker on the real clock.
func opened(t *testing.T, srv *labelServer, o CheckerOptions) *Checker {
	o.Client, o.Base = srv.Client(), srv.URL
	return closed(t, NewChecker(o))
}

func check(c *Checker, id string, budget time.Duration) State {
	return c.Check(context.Background(), []string{id}, budget)[id]
}

func TestCheckerAsksAnonymouslyAndRemembers(t *testing.T) {
	st := testenv.NewSteps(t)
	srv := newLabelServer(t, "aaaaaaaaaaA")
	clk, dir := testClock(), t.TempDir()
	c := newTestChecker(t, srv, clk, dir)

	st.Step("what is no video id is never asked")
	assert.Empty(st, c.Check(context.Background(), []string{"", "short", "../../etc/passwd", "aaaaaaaaaa\n"}, 0))
	assert.Zero(st, srv.requests())

	st.Step("tracks are asked anonymously, for the badge only")
	got := c.Check(context.Background(), []string{"aaaaaaaaaaA", "aaaaaaaaaaB"}, 0)
	assert.Equal(st, map[string]State{"aaaaaaaaaaA": AI, "aaaaaaaaaaB": Clean}, got)
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		r := srv.lastReq
		assert.Equal(st, "/youtubei/v1/next", r.URL.Path)
		assert.Contains(st, r.URL.Query().Get("fields"), "playerOverlays/playerOverlayRenderer/subtitleBadges/")
		assert.Contains(st, r.URL.Query().Get("fields"), "currentVideoEndpoint/watchEndpoint/videoId")
		for _, h := range []string{"Cookie", "Authorization", "X-Goog-Authuser", "X-Goog-Pageid"} {
			assert.Empty(st, r.Header.Get(h), h)
		}
		client := srv.lastRaw["context"].(map[string]any)["client"].(map[string]any)
		assert.Equal(st, "ANDROID_MUSIC", client["clientName"])
		assert.Equal(st, "9.49.51", client["clientVersion"])
		assert.Equal(st, "de", client["hl"])
		assert.Equal(st, "DE", client["gl"])
	}()

	st.Step("an answer is remembered")
	assert.Equal(st, AI, c.Known("aaaaaaaaaaA"))
	assert.Equal(st, Clean, c.Known("aaaaaaaaaaB"))
	assert.Equal(st, Unknown, c.Known("aaaaaaaaaaC"))
	c.Check(context.Background(), []string{"aaaaaaaaaaA", "aaaaaaaaaaB"}, 0)
	assert.Equal(st, 2, srv.requests())

	st.Step("across a restart, and a clean one is asked again after weeks")
	c.Flush()
	again := newTestChecker(t, srv, clk, dir)
	assert.Equal(st, AI, again.Known("aaaaaaaaaaA"))
	assert.Equal(st, Clean, again.Known("aaaaaaaaaaB"))
	clk.advance(negativeTTL + time.Minute)
	assert.Equal(st, Unknown, again.Known("aaaaaaaaaaB"))
	assert.Equal(st, Unknown, c.Known("aaaaaaaaaaB"))
	assert.Equal(st, AI, c.Known("aaaaaaaaaaA"))
	c.Check(context.Background(), []string{"aaaaaaaaaaB"}, 0)
	assert.Equal(st, 2, srv.count("aaaaaaaaaaB"))
}

func TestStoredVerdictsAreBoundedAndNotTrusted(t *testing.T) {
	st := testenv.NewSteps(t)
	srv := newLabelServer(t, ids(8)...)
	clk, dir := testClock(), t.TempDir()

	st.Step("only the newest labelled tracks are kept")
	c := opened(t, srv, CheckerOptions{Dir: dir, Now: clk.Now, MaxLabelled: 5})
	all := ids(8)
	for _, id := range all {
		check(c, id, 0)
	}
	assert.Equal(st, Unknown, c.Known(all[0]))
	assert.Equal(st, Unknown, c.Known(all[2]))
	assert.Equal(st, AI, c.Known(all[3]))
	assert.Equal(st, AI, c.Known(all[7]))
	c.Flush()
	data, err := os.ReadFile(filepath.Join(dir, labelledFile))
	require.NoError(st, err)
	assert.Len(st, strings.Fields(string(data)), 5)

	st.Step("junk in the files is skipped")
	dir = t.TempDir()
	far := clk.Now().Add(100 * 24 * time.Hour).Unix()
	require.NoError(st, os.WriteFile(filepath.Join(dir, labelledFile), []byte("aaaaaaaaaaA\n../x\n\nbad id\naaaaaaaaaaB\n"), 0o600))
	require.NoError(st, os.WriteFile(filepath.Join(dir, cleanFile), fmt.Appendf(nil, "cccccccccC0 %d\nbad %d\ncccccccccC1 soon\ncccccccccC2\n", far, far), 0o600))
	read := closed(t, NewChecker(CheckerOptions{Dir: dir, Base: "http://127.0.0.1:1", Now: clk.Now}))
	assert.Equal(st, AI, read.Known("aaaaaaaaaaA"))
	assert.Equal(st, AI, read.Known("aaaaaaaaaaB"))
	for _, id := range []string{"bad id", "bad", "cccccccccC1", "cccccccccC2"} {
		assert.Equal(st, Unknown, read.Known(id), id)
	}

	st.Step("junk and expired evidence is skipped")
	artist := "UCartistGGGGGGGGGGGGGGGG"
	line := func(id, tag string, until int64) string { return fmt.Sprintf("A%s %s %s %d\n", artist, id, tag, until) }
	require.NoError(st, os.WriteFile(filepath.Join(dir, evidenceFile), []byte(line("aaaaaaaaaaA", "L", far)+line("aaaaaaaaaaB", "L", far)+
		line("cccccccccC2", "X", far)+line("cccccccccC3", "L", 1)+line("../x", "L", far)+"Ashort\n"+fmt.Sprintf("A%s cccccccccC4 L soon\n", artist)), 0o600))
	evid := closed(t, NewChecker(CheckerOptions{Dir: dir, Base: "http://127.0.0.1:1", Now: clk.Now}))
	assert.False(st, evid.ArtistAI(artist), "two usable lines are not enough")
	labelledN, cleanN := evid.evidenceCounts("A" + artist)
	assert.Equal(st, []int{2, 0}, []int{labelledN, cleanN})

	st.Step("a clean verdict stamped by a clock that was ahead lives its lifetime from now")
	assert.Equal(st, Clean, read.Known("cccccccccC0"))
	clk.advance(negativeTTL + time.Hour)
	assert.Equal(st, Unknown, read.Known("cccccccccC0"))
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
			c := opened(t, srv, CheckerOptions{Dir: t.TempDir(), Timeout: time.Second, Workers: tc.workers})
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

func TestCallersShareOneRequestPerTrack(t *testing.T) {
	st := testenv.NewSteps(t)
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	c := newTestChecker(t, srv, testClock(), t.TempDir())
	waiting := func(id string, n int) {
		require.Eventually(st, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.flights[id] != nil && c.flights[id].waiters == n
		}, testenv.Wait, time.Millisecond)
	}
	call := func(ctx context.Context, id string) chan State {
		out := make(chan State, 1)
		go func() { out <- c.Check(ctx, []string{id}, 0)[id] }()
		return out
	}

	st.Step("one leaving keeps the request the other waits for")
	ctx, cancel := context.WithCancel(context.Background())
	first := call(ctx, "aaaaaaaaaaA")
	waiting("aaaaaaaaaaA", 1)
	second := call(context.Background(), "aaaaaaaaaaA")
	waiting("aaaaaaaaaaA", 2)
	cancel()
	<-first
	srv.gate <- struct{}{}
	assert.Equal(st, AI, <-second)
	assert.Equal(st, 1, srv.count("aaaaaaaaaaA"))

	st.Step("the last one leaving cuts it, which is no failure")
	ctx, cancel = context.WithCancel(context.Background())
	only := call(ctx, "bbbbbbbbbbB")
	require.Eventually(st, func() bool { return srv.live.Load() == 1 }, testenv.Wait, time.Millisecond)
	cancel()
	<-only
	require.Eventually(st, func() bool { return srv.live.Load() == 0 }, testenv.Wait, time.Millisecond)
	close(srv.gate)
	assert.Equal(st, Clean, check(c, "bbbbbbbbbbB", testenv.Wait), "no pause and no wait for the track")
	assert.Equal(st, 2, srv.count("bbbbbbbbbbB"))

	st.Step("a caller that finds a dropped request starts its own")
	for range 200 {
		c := newTestChecker(t, srv, testClock(), "")
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(200 * time.Microsecond); cancel() }()
		c.Check(ctx, []string{"aaaaaaaaaaA"}, 0)
		require.Equal(st, AI, check(c, "aaaaaaaaaaA", time.Second))
	}
}

func TestCheckerBacksOffTogetherAfterAFailure(t *testing.T) {
	for name, status := range map[string]int{"too many requests": 429, "a server error": 500} {
		t.Run(name, func(t *testing.T) {
			st := testenv.NewSteps(t)
			srv := newLabelServer(t)
			answer := func(status int) {
				srv.mu.Lock()
				defer srv.mu.Unlock()
				srv.status = status
			}
			clk := testClock()
			c := newTestChecker(t, srv, clk, t.TempDir())

			st.Step("a burst of one outage is one strike")
			answer(status)
			c.Check(context.Background(), ids(24), 0)
			func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				assert.Equal(st, 1, c.fails)
				assert.LessOrEqual(st, c.pausedTo.Sub(clk.Now()), backoffFirst)
			}()

			st.Step("another track waits out the same pause")
			answer(0)
			assert.Equal(st, Unknown, check(c, "aaaaaaaaaaB", 0))
			assert.Zero(st, srv.count("aaaaaaaaaaB"))

			st.Step("a second failure makes the next pause longer")
			answer(status)
			clk.advance(backoffFirst + time.Second)
			check(c, "aaaaaaaaaaC", 0)
			assert.Equal(st, 1, srv.count("aaaaaaaaaaC"))
			answer(0)
			clk.advance(backoffFirst + time.Second)
			check(c, "aaaaaaaaaaD", 0)
			assert.Zero(st, srv.count("aaaaaaaaaaD"), "still paused")

			st.Step("and it ends")
			clk.advance(backoffCeil + time.Minute)
			assert.Equal(st, Clean, check(c, "aaaaaaaaaaB", 0))
		})
	}
}

// A timeout says the service is out only when nothing else was answered.
func TestWhichFailuresPauseEveryCheck(t *testing.T) {
	t.Run("a hung request among answered ones does not", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.hang = "hunghunghun"
		c := opened(t, srv, CheckerOptions{Timeout: 300 * time.Millisecond})
		go c.Check(context.Background(), []string{srv.hang}, 0)
		require.Eventually(t, func() bool { return srv.count(srv.hang) == 1 }, testenv.Wait, time.Millisecond)
		for _, id := range ids(5) {
			check(c, id, time.Second)
		}
		require.Eventually(t, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return !c.failed[srv.hang].IsZero()
		}, testenv.Wait, 10*time.Millisecond, "the hung track is marked failed")
		assert.Equal(t, Clean, c.CheckAt(context.Background(), []string{"searchtrack"}, time.Second, Search)["searchtrack"])
	})
	t.Run("a timeout with no answer in between does", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.hang = "hunghunghun"
		c := opened(t, srv, CheckerOptions{Timeout: 100 * time.Millisecond})
		check(c, srv.hang, 0)
		assert.Equal(t, Unknown, check(c, "aaaaaaaaaaA", 0))
		assert.Zero(t, srv.count("aaaaaaaaaaA"))
	})
	t.Run("too many requests does, though others answered", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.limit = "limitedtrk1"
		c := opened(t, srv, CheckerOptions{Timeout: time.Second})
		done := make(chan struct{})
		go func() {
			defer close(done)
			check(c, srv.limit, 0)
		}()
		require.Eventually(t, func() bool { return srv.count(srv.limit) == 1 }, testenv.Wait, time.Millisecond)
		require.Equal(t, Clean, check(c, "aaaaaaaaaaA", 0), "answered while the limited one was out")
		<-done
		assert.Equal(t, Unknown, check(c, "bbbbbbbbbbB", 0))
		assert.Zero(t, srv.count("bbbbbbbbbbB"))
	})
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
			c := opened(t, srv, CheckerOptions{Dir: t.TempDir(), Timeout: 100 * time.Millisecond})
			start := time.Now()
			assert.Equal(t, Unknown, check(c, "aaaaaaaaaaA", 0))
			assert.Less(t, time.Since(start), 2*time.Second)
			assert.Equal(t, Unknown, c.Known("aaaaaaaaaaA"))
		})
	}
	t.Run("the track is asked again, but not at once", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.status = 404
		clk := testClock()
		c := newTestChecker(t, srv, clk, t.TempDir())
		check(c, "aaaaaaaaaaA", 0)
		check(c, "aaaaaaaaaaA", 0)
		assert.Equal(t, 1, srv.count("aaaaaaaaaaA"))
		srv.mu.Lock()
		srv.status = 0
		srv.mu.Unlock()
		clk.advance(failedTTL + time.Second)
		assert.Equal(t, Clean, check(c, "aaaaaaaaaaA", 0))
	})
}

func TestACallerWaitsNoLongerThanItsBudget(t *testing.T) {
	st := testenv.NewSteps(t)
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.gate = make(chan struct{})
	c := newTestChecker(t, srv, testClock(), t.TempDir())

	st.Step("it returns at its budget")
	start := time.Now()
	assert.Equal(st, Unknown, check(c, "aaaaaaaaaaA", 100*time.Millisecond))
	assert.Less(st, time.Since(start), time.Second)

	st.Step("the next page doesn't wait for the same stall")
	start = time.Now()
	check(c, "bbbbbbbbbbB", 5*time.Second)
	assert.Less(st, time.Since(start), 500*time.Millisecond)

	st.Step("a prefetch returns without an answer")
	c.Prefetch([]string{"cccccccccc1", "cccccccccc2"})
	assert.Equal(st, Unknown, c.Known("cccccccccc1"))

	st.Step("the late verdicts are kept")
	close(srv.gate)
	require.Eventually(st, func() bool {
		return c.Known("aaaaaaaaaaA") == AI && c.Known("bbbbbbbbbbB") == Clean && c.Known("cccccccccc2") == Clean
	}, testenv.Wait, 5*time.Millisecond)

	st.Step("an answer ends the pause: the check waits again")
	srv.mu.Lock()
	srv.gate, srv.delay = nil, 50*time.Millisecond
	srv.mu.Unlock()
	assert.Equal(st, Clean, check(c, "ddddddddddD", time.Second))
}

func TestAQueueDoesNotHoldAPageUp(t *testing.T) {
	t.Run("a search goes ahead of queued background checks", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.delay = 200 * time.Millisecond
		c := opened(t, srv, CheckerOptions{Timeout: time.Second, Workers: 4})
		c.Prefetch(ids(150))
		queued := ids(150)[149]
		got := c.CheckAt(context.Background(), []string{"searchtrk01", queued}, time.Second, Search)
		assert.Equal(t, map[string]State{"searchtrk01": Clean, queued: Clean}, got, "a track that was already queued goes ahead too")
		assert.Less(t, srv.requests(), 20, "one round, with a worker kept free for it, not behind the 150 queued checks")
	})
	t.Run("a check that can't be answered in time isn't waited for", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.gate = make(chan struct{})
		defer close(srv.gate)
		c := opened(t, srv, CheckerOptions{Timeout: testenv.Wait, Workers: 4})
		go c.Check(context.Background(), ids(100), 0)
		// Nothing is answered, so the queue is full once every track is in it.
		require.Eventually(t, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return len(c.flights) == 100
		}, testenv.Wait, time.Millisecond)
		start := time.Now()
		assert.Equal(t, Unknown, check(c, "lasttrack01", 3*time.Second))
		assert.Less(t, time.Since(start), 2*time.Second)
	})
	t.Run("the first answer sets the latency as measured", func(t *testing.T) {
		srv := newLabelServer(t)
		srv.delay = 400 * time.Millisecond
		c := opened(t, srv, CheckerOptions{})
		check(c, "aaaaaaaaaaA", 0)
		c.mu.Lock()
		defer c.mu.Unlock()
		assert.Greater(t, c.latency, 350*time.Millisecond)
	})
}

func TestCheckerOpensTheConnectionOnlyWhenItIsWorthIt(t *testing.T) {
	st := testenv.NewSteps(t)
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	t.Cleanup(other.Close)
	srv := newLabelServer(t)
	srv.redirect = other.URL
	clk := testClock()
	var metered atomic.Bool
	metered.Store(true)
	c := opened(t, srv, CheckerOptions{Now: clk.Now, Metered: metered.Load})
	quiet := func(n int, why string) {
		c.Open()
		time.Sleep(100 * time.Millisecond)
		assert.Equal(st, n, srv.count("HEAD"), why)
	}

	st.Step("not on a metered connection")
	quiet(0, "metered")
	metered.Store(false)

	st.Step("a cold one is opened, and a redirect to a consent page not followed")
	c.Open()
	require.Eventually(st, func() bool { return srv.count("HEAD") == 1 }, testenv.Wait, time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	assert.Zero(st, elsewhere.Load())

	st.Step("a warm one is left alone until it has idled out")
	clk.advance(11 * time.Second)
	check(c, "aaaaaaaaaaA", 0)
	quiet(1, "warm")
	clk.advance(11 * time.Second)
	c.Open()
	require.Eventually(st, func() bool { return srv.count("HEAD") == 2 }, testenv.Wait, time.Millisecond)

	st.Step("not while backing off")
	srv.mu.Lock()
	srv.limit = "limitedtrk1"
	srv.mu.Unlock()
	check(c, "limitedtrk1", 0)
	clk.advance(11 * time.Second)
	quiet(2, "backing off after a 429")
}
