package engine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// fakePulse speaks enough of the native protocol, at version 13, for one
// client. It takes audio as fast as it comes unless held.
type fakePulse struct {
	mu     sync.Mutex
	conn   net.Conn
	got    int // bytes of audio
	owed   int // bytes taken while held
	held   bool
	ops    []uint32
	create []byte // payload of the last stream request
}

const fakeStream = 7

func startPulse(t *testing.T) *fakePulse {
	path := filepath.Join(testenv.SocketDir(t), "native")
	l, err := net.Listen("unix", path)
	require.NoError(t, err)
	f := &fakePulse{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conn = c
		f.mu.Unlock()
		f.serve(c)
	}()
	t.Cleanup(func() {
		l.Close()
		f.hangUp()
		<-done
	})
	t.Setenv("PULSE_SERVER", "unix:"+path)
	t.Setenv("PULSE_COOKIE", filepath.Join(t.TempDir(), "cookie"))
	return f
}

func (f *fakePulse) serve(c net.Conn) {
	head := make([]byte, 20)
	for {
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint32(head))
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		f.mu.Lock()
		if binary.BigEndian.Uint32(head[4:]) != 0xffffffff {
			f.got += len(body)
			if f.held {
				f.owed += len(body)
			} else {
				f.send(proto.OpRequest, 0xffffffff, u32(fakeStream), u32(uint32(len(body))))
			}
			f.mu.Unlock()
			continue
		}
		op, tag := binary.BigEndian.Uint32(body[1:]), binary.BigEndian.Uint32(body[6:])
		f.ops = append(f.ops, op)
		var reply [][]byte
		switch op {
		case proto.OpAuth:
			reply = [][]byte{u32(13)}
		case proto.OpSetClientName:
			reply = [][]byte{u32(1)}
		case proto.OpCreatePlaybackStream:
			f.create = body[10:]
			reply = [][]byte{u32(fakeStream), u32(0), u32(1 << 14), u32(1 << 16), u32(1 << 14), u32(0), u32(0),
				{'a', byte(proto.FormatFloat32LE), 1}, be32(44100), {'m', 1, 0}, u32(0), tstr("speakers"), {'0'}, usec(0)}
		case proto.OpGetPlaybackLatency:
			n := s64(int64(f.got))
			reply = [][]byte{usec(0), usec(0), {'1'}, timeval(), timeval(), n, n, u64(0), u64(0)}
		case proto.OpGetSinkInfoList:
			reply = append(sinkInfo(0, "speakers", "Speakers"), sinkInfo(1, "phones", "Headphones")...)
		}
		f.send(proto.OpReply, tag, reply...)
		f.mu.Unlock()
	}
}

// send writes one command packet; f.mu is held.
func (f *fakePulse) send(op, tag uint32, values ...[]byte) {
	body := append(append(u32(op), u32(tag)...), bytes.Join(values, nil)...)
	head := make([]byte, 20)
	binary.BigEndian.PutUint32(head, uint32(len(body)))
	binary.BigEndian.PutUint32(head[4:], 0xffffffff)
	_, _ = f.conn.Write(append(head, body...))
}

func (f *fakePulse) event(op uint32, values ...[]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.send(op, 0xffffffff, values...)
}

// hold stops asking for more audio; release asks for what is owed.
func (f *fakePulse) hold() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = true
}

func (f *fakePulse) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = false
	f.send(proto.OpRequest, 0xffffffff, u32(fakeStream), u32(uint32(f.owed)))
	f.owed = 0
}

func (f *fakePulse) hangUp() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != nil {
		f.conn.Close()
	}
}

func (f *fakePulse) bytes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

func (f *fakePulse) asked(op uint32) bool { return f.count(op) > 0 }

func (f *fakePulse) count(op uint32) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, o := range f.ops {
		if o == op {
			n++
		}
	}
	return n
}

// stream is the payload of the last stream request.
func (f *fakePulse) stream() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.create)
}

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u32(v uint32) []byte  { return append([]byte{'L'}, be32(v)...) }
func s64(v int64) []byte   { return binary.BigEndian.AppendUint64([]byte{'r'}, uint64(v)) }
func u64(v uint64) []byte  { return binary.BigEndian.AppendUint64([]byte{'R'}, v) }
func usec(v uint64) []byte { return binary.BigEndian.AppendUint64([]byte{'U'}, v) }
func timeval() []byte      { return append(append([]byte{'T'}, be32(0)...), be32(0)...) }
func tstr(s string) []byte { return append(append([]byte{'t'}, s...), 0) }

func sinkInfo(index uint32, name, desc string) [][]byte {
	return [][]byte{u32(index), tstr(name), tstr(desc), {'a', byte(proto.FormatFloat32LE), 2}, be32(48000), {'m', 2, 1, 2},
		u32(0), {'v', 1}, be32(0x10000), {'0'}, u32(0), tstr("monitor"), usec(0), tstr("fake"), u32(0), {'P', 'N'}, usec(0)}
}

func pulseClient(t *testing.T) (*fakePulse, *client) {
	f := startPulse(t)
	out, err := Pulse(t.Context())
	require.NoError(t, err)
	t.Cleanup(out.Close)
	return f, newClientOn(t, out)
}

func TestPlaybackOnTheSoundServer(t *testing.T) {
	f, c := pulseClient(t)
	dir := t.TempDir()
	long := filepath.Join(dir, "long.wav")
	writeWAV(t, long, 44100, 1, 2, 0.5)
	s := testenv.NewSteps(t)

	s.Step("every frame reaches the chosen output")
	short := filepath.Join(dir, "short.wav")
	writeWAV(t, short, 44100, 1, 0.5, 0.5)
	require.Equal(s, "success", c.cmd("set_property", "audio-device", "pipewire/phones"))
	require.Equal(s, "success", c.cmd("loadfile", short, "replace", "-1"))
	c.waitFor(ended(1))
	assert.Equal(s, []string{"start 1", "end 1 eof"}, c.files())
	assert.Equal(s, 4*22050, f.bytes())
	assert.Contains(s, f.stream(), "phones\x00")

	s.Step("pause corks the stream and a seek flushes it")
	f.hold()
	require.Equal(s, "success", c.cmd("loadfile", long, "replace", "-1"))
	require.Eventually(s, func() bool { return f.bytes() > 4*22050 }, testenv.Wait, 5*time.Millisecond)
	require.Equal(s, "success", c.cmd("set_property", "pause", true))
	f.release()
	require.Eventually(s, func() bool { return f.asked(proto.OpCorkPlaybackStream) }, testenv.Wait, 5*time.Millisecond)
	require.Equal(s, "success", c.cmd("seek", 1.5, "absolute"))
	require.Eventually(s, func() bool { return f.asked(proto.OpFlushPlaybackStream) }, testenv.Wait, 5*time.Millisecond)
	require.Equal(s, "success", c.cmd("set_property", "pause", false))
	c.waitFor(ended(2))

	s.Step("the outputs are listed, and again when one changes")
	require.Equal(s, "success", c.cmd("observe_property", 1, "audio-device-list"))
	f.event(proto.OpSubscribeEvent, u32(uint32(proto.EventSink)), u32(1))
	list := c.waitFor(func(e map[string]any) bool {
		return e["name"] == "audio-device-list" && strings.Contains(fmt.Sprint(e["data"]), "phones")
	})
	assert.Contains(s, list["data"], map[string]any{"name": "pipewire/phones", "description": "Headphones"})

	s.Step("another output picked mid-track takes the stream over")
	f.hold()
	streams := f.count(proto.OpCreatePlaybackStream)
	require.Equal(s, "success", c.cmd("loadfile", long, "replace", "-1"))
	require.Eventually(s, func() bool { return f.count(proto.OpCreatePlaybackStream) == streams+1 }, testenv.Wait, 5*time.Millisecond)
	require.Equal(s, "success", c.cmd("set_property", "audio-device", "pipewire/speakers"))
	require.Eventually(s, func() bool { return f.count(proto.OpCreatePlaybackStream) == streams+2 }, testenv.Wait, 5*time.Millisecond)
	assert.Contains(s, f.stream(), "speakers\x00")
	f.release()

	s.Step("a removed output pauses and says why")
	f.hold()
	before := f.bytes()
	require.Equal(s, "success", c.cmd("loadfile", long, "replace", "-1"))
	require.Eventually(s, func() bool { return f.bytes() > before }, testenv.Wait, 5*time.Millisecond)
	f.event(proto.OpPlaybackStreamKilled, u32(fakeStream))
	e := c.waitFor(func(e map[string]any) bool { return e["event"] == OutputError })
	assert.Contains(s, e["file_error"], "the output was removed")

	s.Step("a server that goes away ends the player")
	f.hangUp()
	select {
	case <-c.done:
		assert.ErrorIs(s, c.serveErr, errLost)
	case <-time.After(testenv.Wait):
		s.Fatal("the player went on")
	}
}

// A stream the equalizer pins carries its PipeWire properties.
func TestStreamPropertiesReachTheSoundServer(t *testing.T) {
	f := startPulse(t)
	out, err := Pulse(t.Context())
	require.NoError(t, err)
	c := newClientOn(t, out, "PIPEWIRE_PROPS={ node.dont-fallback = true target.object = effect }")
	path := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, path, 44100, 2, 0.1, 0.5)
	require.Equal(t, "success", c.cmd("loadfile", path, "replace"))
	c.waitFor(ended(1))
	assert.Contains(t, f.stream(), "target.object\x00")
}

func TestNoSoundServer(t *testing.T) {
	for name, tc := range map[string]struct{ server, runtime, dir, want string }{
		"a network server is refused": {server: "tcp:host:4713", want: "only a local socket"},
		"nothing to look in":          {want: "XDG_RUNTIME_DIR is not set"},
		"no socket in the runtime":    {dir: t.TempDir(), want: "no sound server"},
		"no socket in the pulse path": {runtime: t.TempDir(), want: "no sound server"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PULSE_SERVER", tc.server)
			t.Setenv("PULSE_RUNTIME_PATH", tc.runtime)
			t.Setenv("XDG_RUNTIME_DIR", tc.dir)
			_, err := Pulse(t.Context())
			require.ErrorContains(t, err, tc.want)
		})
	}
}
