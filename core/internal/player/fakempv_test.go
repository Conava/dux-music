package player

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// With FAKE_MPV_STALL_MS set, the test binary acts as mpv: it answers on
// its --input-ipc-server socket, observe_property at once and everything
// else only after the stall, like an mpv whose core is busy starting.
func TestMain(m *testing.M) {
	if slices.Contains(os.Args[1:], "--version") {
		fakeOptionParser(strings.Fields(os.Getenv("FAKE_MPV_REJECT")))
		return
	}
	if os.Getenv("FAKE_MPV_PLAY") != "" {
		fakePlayingMPV()
		return
	}
	if ms := os.Getenv("FAKE_MPV_STALL_MS"); ms != "" {
		fakeMPV(ms)
		return
	}
	// Keeps the tests, their mpv and the built-in player off the host's
	// PipeWire and PulseAudio.
	testenv.ShortTempDir()
	os.Setenv("PIPEWIRE_REMOTE", filepath.Join(os.TempDir(), "dmusic-test-no-pipewire"))
	os.Setenv("PULSE_SERVER", filepath.Join(os.TempDir(), "dmusic-test-no-pulse"))
	os.Exit(m.Run())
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

func fakeMPV(stallMS string) {
	n, _ := strconv.Atoi(stallMS)
	ready := time.Now().Add(time.Duration(n) * time.Millisecond)
	var socket string
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--input-ipc-server="); ok {
			socket = v
		}
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(2)
	}
	c, err := l.Accept()
	if err != nil {
		os.Exit(2)
	}
	enc := json.NewEncoder(c)
	sc := bufio.NewScanner(c)
	entry := 0
	for sc.Scan() {
		var req struct {
			Command   []any `json:"command"`
			RequestID int64 `json:"request_id"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.Command) == 0 {
			continue
		}
		if file := os.Getenv("FAKE_MPV_HANG"); file != "" {
			if _, err := os.Stat(file); err == nil {
				select {}
			}
		}
		reply := map[string]any{"request_id": req.RequestID, "error": "success"}
		switch req.Command[0] {
		case "observe_property":
		case "loadfile":
			time.Sleep(time.Until(ready))
			entry++
			reply["data"] = map[string]int{"playlist_entry_id": entry}
		case "set_property":
			if len(req.Command) > 1 && req.Command[1] == "loop-file" {
				if file := os.Getenv("FAKE_MPV_STALL_LOOP_FILE"); file != "" {
					if _, err := os.Stat(file); err == nil {
						time.Sleep(300 * time.Millisecond)
					}
					if f, err := os.OpenFile(file+".log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
						fmt.Fprintln(f, req.Command[2])
						f.Close()
					}
				} else {
					time.Sleep(time.Until(ready))
				}
			} else {
				time.Sleep(time.Until(ready))
			}
		default:
			time.Sleep(time.Until(ready))
		}
		_ = enc.Encode(reply)
	}
}

// fakeDuration is how long every file is to fakePlayingMPV.
const fakeDuration = 60.0

// fakeSeekDelay is how long fakePlayingMPV's core takes to run a seek, and
// fakeLag how late its IPC thread sends replies and events, in order.
const (
	fakeSeekDelay = 30 * time.Millisecond
	fakeLag       = 15 * time.Millisecond
)

// With FAKE_MPV_PLAY set, the test binary plays like mpv as far as seeks
// go: a replaced file loads at once and plays in real time, seeks queued
// before the core runs them merge the way mpv's queue_seek merges them, a
// seek event comes before the time-pos it leads to, and a seek in a file
// whose URL says "unseekable" is dropped without one.
func fakePlayingMPV() {
	var socket string
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--input-ipc-server="); ok {
			socket = v
		}
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(2)
	}
	c, err := l.Accept()
	if err != nil {
		os.Exit(2)
	}
	var log *os.File
	if path := os.Getenv("FAKE_MPV_LOG"); path != "" {
		if log, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
			os.Exit(2)
		}
	}
	type request struct {
		Command   []any `json:"command"`
		RequestID int64 `json:"request_id"`
	}
	reqs := make(chan request)
	go func() {
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var req request
			if json.Unmarshal(sc.Bytes(), &req) == nil && len(req.Command) > 0 {
				reqs <- req
			}
		}
		os.Exit(0)
	}()

	type message struct {
		at   time.Time
		data map[string]any
	}
	out := make(chan message, 1024)
	go func() {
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
	arg := func(req request, i int) any {
		if i < len(req.Command) {
			return req.Command[i]
		}
		return nil
	}
	tick := time.NewTicker(50 * time.Millisecond)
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
		case req := <-reqs:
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
	old := commandTimeout
	commandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })
	t.Setenv("FAKE_MPV_STALL_MS", "2000")

	dir := t.TempDir()
	p := New(Config{
		Binary:   os.Args[0],
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")},
	})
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
	old := commandTimeout
	commandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })
	t.Setenv("FAKE_MPV_STALL_MS", "1")

	dir := t.TempDir()
	stall := filepath.Join(dir, "stall")
	t.Setenv("FAKE_MPV_STALL_LOOP_FILE", stall)
	p := New(Config{Binary: os.Args[0], Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "track"}))

	require.NoError(t, os.WriteFile(stall, nil, 0o600))
	require.Error(t, p.SetRepeat(ctx, RepeatOne))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, RepeatOff, st.Repeat)
	require.Eventually(t, func() bool {
		log, _ := os.ReadFile(stall + ".log")
		lines := strings.Fields(string(log))
		return strings.Join(lines, ",") == "no,inf,no"
	}, 3*time.Second, 20*time.Millisecond, "mpv was not sent the old value last")
}

// An mpv whose core stalls for good stays alive, so only the unanswered
// commands show it; playback has to come back without a daemon restart.
func TestHungMPVIsReplaced(t *testing.T) {
	old := commandTimeout
	commandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })
	t.Setenv("FAKE_MPV_STALL_MS", "1")

	dir := t.TempDir()
	hang := filepath.Join(dir, "hang")
	t.Setenv("FAKE_MPV_HANG", hang)
	p := New(Config{Binary: os.Args[0], Socket: filepath.Join(dir, "mpv.sock"), Resolver: pathResolver{"a": filepath.Join(dir, "a.wav")}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Title: "a"}}, 0, Origin{Kind: "track"}))

	require.NoError(t, os.WriteFile(hang, nil, 0o600))
	require.Error(t, p.SetRepeat(ctx, RepeatOne))
	require.NoError(t, os.Remove(hang))
	require.Eventually(t, func() bool { return p.SetRepeat(ctx, RepeatOne) == nil }, 3*time.Second, 20*time.Millisecond, "the hung mpv was not replaced")
}

func TestQueueShuffledLoadsTheFirstTrackPaused(t *testing.T) {
	t.Setenv("FAKE_MPV_STALL_MS", "1")
	dir := t.TempDir()
	p := New(Config{
		Binary:   os.Args[0],
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")},
	})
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
	t.Setenv("FAKE_MPV_STALL_MS", "1")
	dir := t.TempDir()
	p := New(Config{
		Binary:   os.Args[0],
		Socket:   filepath.Join(dir, "mpv.sock"),
		Resolver: pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")},
	})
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
