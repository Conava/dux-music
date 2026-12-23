package player

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// With --version the test binary stands in for mpv's option parser.
func TestMain(m *testing.M) {
	if slices.Contains(os.Args[1:], "--version") {
		fakeOptionParser(strings.Fields(os.Getenv("FAKE_MPV_REJECT")))
		return
	}
	testenv.Main(m, waitInParallel)
}

// The tests with a real mpv mostly wait for it to play, so more of them run at
// once than there are cores, unless -parallel says otherwise.
func waitInParallel() {
	flag.Parse()
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "test.parallel" })
	if !given && runtime.GOMAXPROCS(0) < 8 {
		_ = flag.Set("test.parallel", "8")
	}
}

// fakeOptionParser exits like mpv --version: 1 when an option in reject is
// there, as for one its build lacks, 0 otherwise. FAKE_MPV_REJECT_CODE
// replaces the 1.
func fakeOptionParser(reject []string) {
	code, err := strconv.Atoi(os.Getenv("FAKE_MPV_REJECT_CODE"))
	if err != nil {
		code = 1
	}
	for _, a := range os.Args[1:] {
		if slices.Contains(reject, a) {
			os.Exit(code)
		}
	}
	os.Exit(0)
}

// useFake makes p run serve over a pipe where it would start an mpv.
func useFake(p *Player, serve func(net.Conn)) {
	p.cfg.Binary = "true"
	p.start = func(ctx context.Context, _, _ string, _, _ []string) (*process, error) {
		ours, theirs := net.Pipe()
		var once sync.Once
		end := func() { once.Do(func() { _ = theirs.Close() }) }
		proc := &process{exited: make(chan struct{}), signal: func(os.Signal) error { end(); return nil }}
		go func() {
			defer close(proc.exited)
			defer end()
			serve(theirs)
		}()
		return proc, proc.attach(ctx, ours)
	}
}

type fakeRequest struct {
	Command   []any `json:"command"`
	RequestID int64 `json:"request_id"`
}

// fakeRequests reads c as fast as the player writes, as a socket would; it
// closes once c does.
func fakeRequests(c net.Conn) <-chan fakeRequest {
	reqs := make(chan fakeRequest, 1024)
	go func() {
		defer close(reqs)
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var req fakeRequest
			if json.Unmarshal(sc.Bytes(), &req) == nil && len(req.Command) > 0 {
				reqs <- req
			}
		}
	}()
	return reqs
}

// stallingMPV answers observe_property at once and everything else only after
// stall, like an mpv whose core is busy starting.
type stallingMPV struct {
	stall time.Duration
	// hang makes it stop answering for good.
	hang atomic.Bool
	// slowLoop makes loop-file changes take slowBy; loops keeps the values set
	// meanwhile.
	slowLoop atomic.Bool
	slowBy   time.Duration
	mu       sync.Mutex
	loops    []string
}

func (f *stallingMPV) loopValues() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.loops)
}

func (f *stallingMPV) serve(c net.Conn) {
	ready := time.Now().Add(f.stall)
	enc := json.NewEncoder(c)
	reqs := fakeRequests(c)
	entry := 0
	for req := range reqs {
		if f.hang.Load() {
			for range reqs {
			}
			return
		}
		reply := map[string]any{"request_id": req.RequestID, "error": "success"}
		switch req.Command[0] {
		case "observe_property":
		case "loadfile":
			time.Sleep(time.Until(ready))
			entry++
			reply["data"] = map[string]int{"playlist_entry_id": entry}
		case "set_property":
			if len(req.Command) > 2 && req.Command[1] == "loop-file" && f.slowLoop.Load() {
				time.Sleep(f.slowBy)
				f.mu.Lock()
				f.loops = append(f.loops, fmt.Sprint(req.Command[2]))
				f.mu.Unlock()
				break
			}
			time.Sleep(time.Until(ready))
		default:
			time.Sleep(time.Until(ready))
		}
		_ = enc.Encode(reply)
	}
}

// useStalling is useFake with a stalling mpv.
func useStalling(p *Player, stall time.Duration) *stallingMPV {
	f := &stallingMPV{stall: stall}
	useFake(p, f.serve)
	return f
}

// fakeDuration is how long every file is to playingMPV.
const fakeDuration = 60.0

// fakeSeekDelay is how long playingMPV's core takes to run a seek, and
// fakeLag how late its IPC thread sends replies and events, in order.
const (
	fakeSeekDelay = 30 * time.Millisecond
	fakeLag       = 15 * time.Millisecond
)

// playingMPV plays like mpv as far as seeks go: a replaced file loads at once
// and plays in real time, seeks queued before the core runs them merge the way
// mpv's queue_seek merges them, a seek event comes before the time-pos it leads
// to, and a seek in a file whose URL says "unseekable" is dropped without one.
// Every command is appended to logPath, when one is given.
func playingMPV(logPath string) func(net.Conn) {
	return func(c net.Conn) { servePlaying(c, logPath) }
}

func servePlaying(c net.Conn, logPath string) {
	var log *os.File
	if logPath != "" {
		var err error
		if log, err = os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
			return
		}
		defer log.Close()
	}
	reqs := fakeRequests(c)

	type message struct {
		at   time.Time
		data map[string]any
	}
	out := make(chan message, 1024)
	written := make(chan struct{})
	// The goroutine ends with the fake: a synctest bubble waits for all.
	defer func() { close(out); <-written }()
	go func() {
		defer close(written)
		enc := json.NewEncoder(c)
		for m := range out {
			time.Sleep(time.Until(m.at))
			_ = enc.Encode(m.data)
		}
	}()
	send := func(data map[string]any) { out <- message{time.Now().Add(fakeLag), data} }
	observed := map[string]any{}
	var loaded, paused, seekable bool
	var base float64
	var baseAt time.Time
	var entry int
	var queued string
	var amount float64
	var due <-chan time.Time
	pos := func() float64 {
		if loaded && !paused {
			return min(base+time.Since(baseAt).Seconds(), fakeDuration)
		}
		return base
	}
	setPos := func(v float64) { base, baseAt = min(max(v, 0), fakeDuration), time.Now() }
	prop := func(name string, data any) {
		if id, ok := observed[name]; ok {
			send(map[string]any{"event": "property-change", "id": id, "name": name, "data": data})
		}
	}
	arg := func(req fakeRequest, i int) any {
		if i < len(req.Command) {
			return req.Command[i]
		}
		return nil
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if loaded && !paused {
				prop("time-pos", pos())
			}
			continue
		case <-due:
			target := amount
			if queued == "relative" {
				target += pos()
			}
			setPos(target)
			queued, due = "", nil
			send(map[string]any{"event": "seek"})
			prop("time-pos", pos())
			continue
		case req, ok := <-reqs:
			if !ok {
				return
			}
			if log != nil {
				data, _ := json.Marshal(req.Command)
				_, _ = log.Write(append(data, '\n'))
			}
			reply := map[string]any{"request_id": req.RequestID, "error": "success"}
			var after func()
			switch req.Command[0] {
			case "observe_property":
				observed[fmt.Sprint(arg(req, 2))] = arg(req, 1)
			case "loadfile":
				entry++
				id := entry
				reply["data"] = map[string]int{"playlist_entry_id": id}
				if arg(req, 2) != "replace" {
					break
				}
				url := fmt.Sprint(arg(req, 1))
				start := 0.0
				for _, o := range strings.Split(fmt.Sprint(arg(req, 4)), ",") {
					if v, ok := strings.CutPrefix(o, "start="); ok {
						start, _ = strconv.ParseFloat(v, 64)
					}
				}
				after = func() {
					loaded, seekable = true, !strings.Contains(url, "unseekable")
					queued, due = "", nil
					setPos(start)
					send(map[string]any{"event": "start-file", "playlist_entry_id": id})
					send(map[string]any{"event": "file-loaded"})
					prop("duration", fakeDuration)
					prop("seekable", seekable)
					prop("time-pos", pos())
				}
			case "set_property":
				if arg(req, 1) == "pause" {
					now := pos()
					paused, _ = arg(req, 2).(bool)
					setPos(now)
					after = func() { prop("pause", paused) }
				}
			case "stop":
				loaded, queued, due = false, "", nil
			case "seek":
				a, _ := arg(req, 1).(float64)
				mode, _ := arg(req, 2).(string)
				switch {
				case !loaded:
					reply["error"] = "error running command"
				case !seekable:
				case mode == "absolute":
					queued, amount = mode, a
				case queued == "":
					queued, amount = "relative", a
				default:
					amount += a
				}
				if queued != "" && due == nil {
					due = time.After(fakeSeekDelay)
				}
			}
			send(reply)
			if after != nil {
				after()
			}
		}
	}
}

// The first play right after mpv starts must wait for a core that is slow
// to come up instead of failing on the per-command timeout.
func TestFirstPlayWaitsForSlowMPVStart(t *testing.T) {
	shortCommandTimeout(t, 50*time.Millisecond)

	dir := t.TempDir()
	p := New(Config{
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")},
	})
	useStalling(p, 300*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "track"}))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePlaying, st.State)
}

// A repeat change mpv answers too late is refused, and the old value is sent
// behind it so mpv ends up as the status says.
func TestSetRepeatTimeoutRevertsTheBackend(t *testing.T) {
	shortCommandTimeout(t, 50*time.Millisecond)
	dir := t.TempDir()
	p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	mpv := useStalling(p, 0)
	mpv.slowBy = 75 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "track"}))

	mpv.slowLoop.Store(true)
	require.Error(t, p.SetRepeat(ctx, RepeatOne))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, RepeatOff, st.Repeat)
	require.Eventually(t, func() bool { return strings.Join(mpv.loopValues(), ",") == "inf,no" },
		testenv.Wait, 5*time.Millisecond, "mpv was not sent the old value last")
}

// An mpv whose core stalls for good stays alive, so only the unanswered
// commands show it; playback has to come back without a daemon restart.
func TestHungMPVIsReplaced(t *testing.T) {
	shortCommandTimeout(t, 50*time.Millisecond)
	dir := t.TempDir()
	p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	var first atomic.Pointer[stallingMPV]
	useFake(p, func(c net.Conn) {
		f := &stallingMPV{}
		first.CompareAndSwap(nil, f)
		f.serve(c)
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "track"}))

	first.Load().hang.Store(true)
	require.Error(t, p.SetRepeat(ctx, RepeatOne))
	require.Eventually(t, func() bool { return p.SetRepeat(ctx, RepeatOne) == nil }, testenv.Wait, 5*time.Millisecond, "the hung mpv was not replaced")
}

func shortCommandTimeout(t *testing.T, d time.Duration) {
	old := commandTimeout
	commandTimeout = d
	t.Cleanup(func() { commandTimeout = old })
}

func TestQueueShuffledLoadsTheFirstTrackPaused(t *testing.T) {
	dir := t.TempDir()
	p := New(Config{
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")},
	})
	useStalling(p, 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.QueueShuffled(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}, {Library: "l", ID: "b", Title: "b"}}, Origin{Kind: "tracks"}))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePaused, st.State)
	assert.NotNil(t, st.Track)
	q, err := p.Queue(ctx)
	require.NoError(t, err)
	assert.Len(t, q.Items, 2)
}

func TestQueueFeedAndQueueShuffledPauseAPlayingTrack(t *testing.T) {
	dir := t.TempDir()
	p := New(Config{
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")},
	})
	useStalling(p, 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	two := []source.Track{{Library: "l", ID: "a", Title: "a"}, {Library: "l", ID: "b", Title: "b"}}

	for name, queue := range map[string]func() error{
		"shuffled": func() error { return p.QueueShuffled(ctx, two, Origin{Kind: "tracks"}) },
		"feed": func() error {
			return p.QueueFeed(ctx, &fakeFeed{batches: [][]source.Track{two}}, Origin{Kind: "tracks"})
		},
	} {
		require.NoError(t, p.Play(ctx, two, 0, Origin{Kind: "track"}))
		st, err := p.Status(ctx)
		require.NoError(t, err)
		require.Equal(t, StatePlaying, st.State)
		require.NoError(t, queue(), name)
		st, err = p.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, StatePaused, st.State, name)
		assert.NotNil(t, st.Track, name)
	}
}
