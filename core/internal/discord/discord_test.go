package discord

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type fakeDiscord struct {
	handshakes atomic.Int32
	frames     chan map[string]any
	ping       atomic.Bool
	hangUp     atomic.Bool
}

// startFake serves discord-ipc-0 in a private XDG_RUNTIME_DIR. reject answers every handshake with a close.
func startFake(t *testing.T, reject bool) *fakeDiscord {
	dir := testenv.SocketDir(t)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "discord-ipc-0"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	f := &fakeDiscord{frames: make(chan map[string]any, 16)}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn, reject)
		}
	}()
	return f
}

func (f *fakeDiscord) serve(conn net.Conn, reject bool) {
	defer conn.Close()
	op, body, err := readFrame(conn)
	if err != nil || op != opHandshake {
		return
	}
	f.handshakes.Add(1)
	var hs map[string]any
	if json.Unmarshal(body, &hs) != nil || hs["client_id"] != AppID {
		return
	}
	if reject {
		_ = writeFrame(conn, opClose, map[string]any{"code": 4000, "message": "Invalid Client ID"})
		return
	}
	_ = writeFrame(conn, opFrame, map[string]any{"cmd": "DISPATCH", "evt": "READY"})
	for {
		_, body, err := readFrame(conn)
		if err != nil {
			return
		}
		var m map[string]any
		if json.Unmarshal(body, &m) != nil {
			return
		}
		f.frames <- m
		// A ping ahead of the answer has to be answered first.
		if f.ping.Load() {
			_ = writeFrame(conn, opPing, map[string]any{})
			if op, _, err := readFrame(conn); err != nil || op != opPong {
				return
			}
		}
		_ = writeFrame(conn, opFrame, map[string]any{"cmd": m["cmd"], "nonce": m["nonce"]})
		if f.hangUp.Load() {
			return
		}
	}
}

func (f *fakeDiscord) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-f.frames:
		return m
	case <-time.After(testenv.Wait):
		t.Fatal("no frame reached the fake Discord")
		return nil
	}
}

func fastTimers(t *testing.T, bMin, bMax time.Duration) {
	oldMin, oldMax, oldInt := backoffMin, backoffMax, minInterval
	backoffMin, backoffMax, minInterval = bMin, bMax, 0
	t.Cleanup(func() { backoffMin, backoffMax, minInterval = oldMin, oldMax, oldInt })
}

func TestFrameCodec(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, writeFrame(&buf, opFrame, map[string]int{"v": 1}))
	op, body, err := readFrame(&buf)
	require.NoError(t, err)
	assert.Equal(t, uint32(opFrame), op)
	assert.JSONEq(t, `{"v":1}`, string(body))

	huge := make([]byte, 8+maxFrame+1)
	binary.LittleEndian.PutUint32(huge[4:], maxFrame+1)
	_, _, err = readFrame(bytes.NewReader(huge))
	assert.Error(t, err, "an oversized frame is refused before it is read")
}

func TestActivityReachesDiscord(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	long := strings.Repeat("x", 300)
	cases := []struct {
		name  string
		steps []*Activity // nil is Clear
		want  string      // the activity Discord gets for the last step
	}{
		{"full card", []*Activity{{Details: "Song", State: "by Band", LargeText: "Record", Start: start}},
			`{"type":2,"details":"Song","state":"by Band","assets":{"large_image":"logo","large_text":"Record"},"timestamps":{"start":1700000000}}`},
		{"progress bar and status line", []*Activity{{Details: "Song", Start: start, End: start.Add(3 * time.Minute), Status: StatusDetails}},
			`{"type":2,"status_display_type":2,"details":"Song","assets":{"large_image":"logo"},"timestamps":{"start":1700000000,"end":1700000180}}`},
		{"empty lines are left out", []*Activity{{Details: "Song", State: "  "}},
			`{"type":2,"details":"Song","assets":{"large_image":"logo"}}`},
		{"control characters and length", []*Activity{{Details: "So\x00ng\n", State: long}},
			`{"type":2,"details":"Song","state":"` + strings.Repeat("x", maxFieldLen) + `","assets":{"large_image":"logo"}}`},
		{"one character is padded", []*Activity{{Details: "A", State: "B", LargeText: "C"}},
			`{"type":2,"details":"A\u200b","state":"B\u200b","assets":{"large_image":"logo","large_text":"C\u200b"}}`},
		{"empty after cleaning", []*Activity{{Details: "\x00\n", State: "by Band"}},
			`{"type":2,"state":"by Band","assets":{"large_image":"logo"}}`},
		{"cover replaces the logo", []*Activity{{Details: "Song", Image: "https://covers.example/a.jpg"}},
			`{"type":2,"details":"Song","assets":{"large_image":"https://covers.example/a.jpg"}}`},
		{"only an https cover", []*Activity{{Details: "Song", Image: "http://srv/rest/getCoverArt?t=token"}},
			`{"type":2,"details":"Song","assets":{"large_image":"logo"}}`},
		{"clear sends null", []*Activity{{Details: "Song"}, nil}, `null`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fastTimers(t, 10*time.Millisecond, 50*time.Millisecond)
			f := startFake(t, false)
			c := New()
			defer c.Close()
			var got map[string]any
			for _, a := range tc.steps {
				if a == nil {
					c.Clear()
				} else {
					c.Set(*a)
				}
				got = f.next(t)
			}
			assert.Equal(t, int32(1), f.handshakes.Load())
			assert.Equal(t, "SET_ACTIVITY", got["cmd"])
			args := got["args"].(map[string]any)
			assert.NotZero(t, args["pid"])
			raw, err := json.Marshal(args["activity"])
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(raw))
			if last := tc.steps[len(tc.steps)-1]; last == nil || last.Image == "" {
				assert.NotContains(t, string(raw), "://")
			}
		})
	}
}

func TestRejectedHandshakeBacksOffToMax(t *testing.T) {
	fastTimers(t, 10*time.Millisecond, 400*time.Millisecond)
	f := startFake(t, true)
	c := New()
	defer c.Close()
	c.Set(Activity{Details: "Song"})

	require.Eventually(t, func() bool { return f.handshakes.Load() == 1 }, testenv.Wait, 5*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, int32(1), f.handshakes.Load(), "no new attempt before the maximum backoff")
	require.Eventually(t, func() bool { return f.handshakes.Load() == 2 }, testenv.Wait, 5*time.Millisecond)
}

func TestCloseClearsAndReturns(t *testing.T) {
	fastTimers(t, 10*time.Millisecond, 50*time.Millisecond)
	f := startFake(t, false)
	c := New()
	c.Set(Activity{Details: "Song"})
	f.next(t)
	done := make(chan struct{})
	go func() { c.Close(); close(done) }()
	got := f.next(t)
	assert.Nil(t, got["args"].(map[string]any)["activity"])
	select {
	case <-done:
	case <-time.After(testenv.Wait):
		t.Fatal("Close didn't return")
	}
}

func TestAConnectionThatDiedIdleIsReplacedAtOnce(t *testing.T) {
	fastTimers(t, time.Minute, time.Minute)
	f := startFake(t, false)
	f.ping.Store(true)
	f.hangUp.Store(true)
	c := New()
	defer c.Close()
	for _, song := range []string{"One", "Two"} {
		c.Set(Activity{Details: song})
		got := f.next(t)["args"].(map[string]any)["activity"].(map[string]any)
		assert.Equal(t, song, got["details"])
	}
	assert.Equal(t, int32(2), f.handshakes.Load())
}
