package engine

import (
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func chunk(order binary.AppendByteOrder, id string, body []byte) []byte {
	out := order.AppendUint32([]byte(id), uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func wavFile(tag, channels, rate, bits int, chunks ...[]byte) []byte {
	le := binary.LittleEndian
	f := le.AppendUint16(nil, uint16(tag))
	f = le.AppendUint16(f, uint16(channels))
	f = le.AppendUint32(f, uint32(rate))
	f = le.AppendUint32(f, uint32(rate*channels*bits/8))
	f = le.AppendUint16(f, uint16(channels*bits/8))
	f = le.AppendUint16(f, uint16(bits))
	if tag == 0xFFFE {
		f = le.AppendUint16(f, 22)
		f = append(f, make([]byte, 6)...)
		f = append(f, 1, 0)
		f = append(f, make([]byte, 14)...)
	}
	body := append([]byte("WAVE"), chunk(le, "fmt ", f)...)
	for _, c := range chunks {
		body = append(body, c...)
	}
	return chunk(le, "RIFF", body)
}

// comm is an AIFF COMM body at 8000 Hz mono; compression makes it AIFC.
func comm(channels, frames, bits int, compression string) []byte {
	be := binary.BigEndian
	b := be.AppendUint16(nil, uint16(channels))
	b = be.AppendUint32(b, uint32(frames))
	b = be.AppendUint16(b, uint16(bits))
	b = append(b, 0x40, 0x0b, 0xfa, 0, 0, 0, 0, 0, 0, 0)
	if compression != "" {
		b = append(append(b, compression...), 0, 0)
	}
	return b
}

func ssnd(skip int, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(skip))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, make([]byte, skip)...)
	return chunk(binary.BigEndian, "SSND", append(b, data...))
}

func aiffFile(form string, chunks ...[]byte) []byte {
	body := []byte(form)
	for _, c := range chunks {
		body = append(body, c...)
	}
	return chunk(binary.BigEndian, "FORM", body)
}

// pcmBytes encodes 400 frames of 0.5 and 400 of -0.25.
func pcmBytes(bits int, float, big bool) []byte {
	var order binary.AppendByteOrder = binary.LittleEndian
	if big {
		order = binary.BigEndian
	}
	var out []byte
	for i := range 800 {
		v := 0.5
		if i >= 400 {
			v = -0.25
		}
		switch {
		case float && bits == 32:
			out = order.AppendUint32(out, math.Float32bits(float32(v)))
		case float:
			out = order.AppendUint64(out, math.Float64bits(v))
		case bits == 8 && !big:
			out = append(out, byte(128+v*128))
		default:
			b := binary.BigEndian.AppendUint32(nil, uint32(int32(v*(1<<31))))[:bits/8]
			if !big {
				slices.Reverse(b)
			}
			out = append(out, b...)
		}
	}
	return out
}

// Uncompressed files play their own samples, from the offset asked for;
// what the built-in player can't read says so.
func TestUncompressedFormats(t *testing.T) {
	le := binary.LittleEndian
	wav := func(tag, bits int) []byte {
		float := tag == 3
		return wavFile(tag, 1, 8000, bits, chunk(le, "LIST", []byte("odd")), chunk(le, "data", pcmBytes(bits, float, false)))
	}
	aiff := func(bits int, compression string, float, big bool) []byte {
		form := "AIFF"
		if compression != "" {
			form = "AIFC"
		}
		return aiffFile(form, chunk(binary.BigEndian, "COMM", comm(1, 800, bits, compression)), ssnd(0, pcmBytes(bits, float, big)))
	}
	data := chunk(le, "data", pcmBytes(16, false, false))
	be := binary.BigEndian
	for _, tt := range []struct {
		name    string
		file    []byte
		frames  int // of the 800 when the file plays
		wantErr string
	}{
		{name: "wav 8 bit", file: wav(1, 8), frames: 800},
		{name: "wav 16 bit", file: wav(1, 16), frames: 800},
		{name: "wav 24 bit", file: wav(1, 24), frames: 800},
		{name: "wav 32 bit", file: wav(1, 32), frames: 800},
		{name: "wav float", file: wav(3, 32), frames: 800},
		{name: "wav double", file: wav(3, 64), frames: 800},
		{name: "wav extensible", file: wav(0xFFFE, 16), frames: 800},
		{name: "wav cut off in its data", file: wav(1, 16)[:len(wav(1, 16))-200], frames: 700},
		{name: "aiff 8 bit", file: aiff(8, "", false, true), frames: 800},
		{name: "aiff 16 bit", file: aiff(16, "", false, true), frames: 800},
		{name: "aiff 24 bit", file: aiff(24, "", false, true), frames: 800},
		{name: "aiff 32 bit", file: aiff(32, "", false, true), frames: 800},
		{name: "aifc uncompressed", file: aiff(16, "NONE", false, true), frames: 800},
		{name: "aifc little endian", file: aiff(16, "sowt", false, false), frames: 800},
		{name: "aifc float", file: aiff(32, "fl32", true, true), frames: 800},
		{name: "aiff with an offset into its data", frames: 800,
			file: aiffFile("AIFF", chunk(be, "COMM", comm(1, 800, 16, "")), ssnd(6, pcmBytes(16, false, true)))},
		{name: "aiff announcing more than it holds", frames: 800,
			file: aiffFile("AIFF", chunk(be, "COMM", comm(1, 5000, 16, "")), ssnd(0, pcmBytes(16, false, true)))},

		{name: "wav a-law", file: wavFile(6, 1, 8000, 8, data), wantErr: NeedsMPV},
		{name: "aifc u-law", file: aiff(16, "ulaw", false, true), wantErr: NeedsMPV},
		{name: "wav 12 bit", file: wavFile(1, 1, 8000, 12, data), wantErr: errUnsupportedFm.Error()},
		{name: "wav nine channels", file: wavFile(1, 9, 8000, 16, data), wantErr: errUnsupportedFm.Error()},
		{name: "wav without a rate", file: wavFile(1, 1, 0, 16, data), wantErr: errUnsupportedFm.Error()},
		{name: "wav data before its format", file: chunk(le, "RIFF", append([]byte("WAVE"), data...)), wantErr: errBadFile.Error()},
		{name: "wav short format chunk", file: chunk(le, "RIFF", append([]byte("WAVE"), chunk(le, "fmt ", make([]byte, 8))...)), wantErr: errBadFile.Error()},
		{name: "wav without data", file: wavFile(1, 1, 8000, 16), wantErr: errBadFile.Error()},
		{name: "aiff data before its format", file: aiffFile("AIFF", ssnd(0, nil)), wantErr: errBadFile.Error()},
		{name: "aiff short format chunk", file: aiffFile("AIFF", chunk(be, "COMM", make([]byte, 10))), wantErr: errBadFile.Error()},
		{name: "aifc format without a codec", file: aiffFile("AIFC", chunk(be, "COMM", comm(1, 800, 16, ""))), wantErr: errBadFile.Error()},
		{name: "aiff offset past its end", file: aiffFile("AIFF", chunk(be, "COMM", comm(1, 800, 16, "")),
			chunk(be, "SSND", []byte{0, 0, 1, 0, 0, 0, 0, 0})), wantErr: errBadFile.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a")
			require.NoError(t, os.WriteFile(path, tt.file, 0o600))
			c := newClient(t)
			require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1", "start=0.025"))
			end := c.waitFor(ended(1))
			if tt.wantErr != "" {
				assert.Equal(t, tt.wantErr, end["file_error"])
				return
			}
			require.Equal(t, "eof", end["reason"], "%v", end["file_error"])
			frames, _ := c.out.Frames()
			require.Len(t, frames, tt.frames-200)
			assert.InDelta(t, 0.5, frames[0], 0.01)
			assert.InDelta(t, 0.5, frames[199], 0.01)
			assert.InDelta(t, -0.25, frames[200], 0.01)
			assert.InDelta(t, -0.25, frames[len(frames)-1], 0.01)
		})
	}
}

// What the player asks of a running backend, from idle to stop.
func TestPlayerCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.wav")
	writeWAV(t, path, 8000, 1, 5, 0.5)
	c := newClient(t)
	s := testenv.NewSteps(t)
	ok := func(args ...any) {
		require.Equal(s, "success", c.cmd(args...), "%v", args)
	}
	loaded := func(e map[string]any) bool { return e["event"] == "file-loaded" }

	s.Step("an idle player")
	for name, want := range map[string]any{
		"pause": false, "volume": 100.0, "volume-gain": 0.0, "mute": false, "audio-device": "auto",
		"mpv-version": Version, "time-pos": "property unavailable", "duration": "property unavailable",
		"seekable": "property unavailable", "chapter": "property unavailable",
	} {
		assert.Equal(s, want, c.prop(name), name)
	}
	assert.Contains(s, c.prop("audio-device-list"), map[string]any{"name": "pipewire/null", "description": "Null output"})
	ok("request_log_messages", "warn")
	ok("observe_property", 1, "duration")
	assert.Equal(s, "error running command", c.cmd("seek", 1))

	s.Step("what it can't do is refused")
	for _, args := range [][]any{
		{"set_property", "speed", 0.4}, {"set_property", "speed", 2.5}, {"set_property", "speed", "fast"}, {"set_property", "af", "lavfi=[afade=t=out:st=1:d=1]"},
		{"set_property", "volume", 1001}, {"set_property", "volume", "loud"}, {"set_property", "volume-gain", 3},
		{"set_property", "pause", "maybe"}, {"set_property", "mute", 1}, {"set_property", "chapter", 1},
		{"set_property", "file-local-options/end", -1}, {"set_property", "file-local-options/replaygain-fallback", "x"},
		{"set_property", "pause"}, {"get_property"}, {"observe_property", 1}, {"loadfile"},
		{"seek"}, {"seek", "soon"}, {"quit"},
	} {
		assert.NotEqual(s, "success", c.cmd(args...), "%v", args)
	}
	ok("set_property", "speed", 1.5)
	ok("set_property", "speed", 1)
	ok("set_property", "af", "")

	s.Step("volume stays under its maximum")
	ok("set_property", "volume", 130)
	ok("set_property", "volume-max", 50)
	assert.Equal(s, 100.0, c.prop("volume"), "the maximum is at least 100")
	ok("set_property", "volume", 120)
	assert.Equal(s, 100.0, c.prop("volume"))
	ok("set_property", "volume-gain", -6)
	ok("set_property", "mute", true)
	assert.Equal(s, -6.0, c.prop("volume-gain"))
	assert.Equal(s, true, c.prop("mute"))

	s.Step("a loaded file tells its length and takes a seek")
	ok("set_property", "pause", true)
	ok("loadfile", path, "replace")
	c.waitFor(loaded)
	assert.Equal(s, 5.0, c.prop("duration"))
	assert.Equal(s, true, c.prop("seekable"))
	ok("seek", "2")
	require.Eventually(s, func() bool { return c.prop("time-pos") == 2.0 }, testenv.Wait, 5*time.Millisecond)

	s.Step("stop ends the track and drops what was lined up")
	ok("loadfile", path, "append")
	ok("stop")
	c.waitFor(ended(1))
	assert.Equal(s, "property unavailable", c.prop("time-pos"))
	ok("set_property", "pause", false)

	s.Step("appending to an idle player waits, append-play starts")
	ok("loadfile", path, "append")
	ok("playlist-clear")
	ok("loadfile", path, "append-play")
	c.waitFor(func(e map[string]any) bool { return e["event"] == "start-file" && e["playlist_entry_id"] == 4.0 })

	s.Step("replacing cuts off, a cleared playlist leaves nothing to follow")
	ok("loadfile", path, "replace")
	ok("loadfile", path, "append")
	ok("playlist-clear")
	ok("set_property", "file-local-options/replaygain-fallback", -3)
	require.Eventually(s, func() bool { return c.prop("time-pos") != "property unavailable" }, testenv.Wait, 5*time.Millisecond)
	ok("set_property", "file-local-options/end", 0.05)
	c.waitFor(ended(5))
	ok("set_property", "file-local-options/end", "none")

	s.Step("a line added right after the end plays at once")
	ok("loadfile", path, "append")
	c.waitFor(func(e map[string]any) bool { return e["event"] == "start-file" && e["playlist_entry_id"] == 7.0 })
	// A replaced entry ends around the time its successor starts, in either order.
	assert.ElementsMatch(s, []string{"start 1", "end 1 stop", "start 4", "end 4 stop", "start 5", "end 5 eof", "start 7"}, c.files())
	assert.NotEqual(s, "success", c.cmd("loadfile", path, "insert-at"))
}

// An output that fails pauses and names itself; the file stays for another try.
func TestAFailedOutputPausesAndSaysWhy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, path, 8000, 1, 1, 0.5)
	for _, tt := range []struct {
		name, device, want string
		fail               func(*Null)
	}{
		{name: "won't open", device: "auto", want: "default output: no such sink",
			fail: func(n *Null) { n.OpenErr = errors.New("no such sink") }},
		{name: "refuses audio", device: "pipewire/usb", want: "usb: unplugged",
			fail: func(n *Null) { n.FailWrites(errors.New("unplugged")) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newClient(t)
			tt.fail(c.out)
			require.Equal(t, "success", c.cmd("set_property", "audio-device", tt.device))
			require.Equal(t, "success", c.cmd("loadfile", path, "replace"))
			e := c.waitFor(func(e map[string]any) bool { return e["event"] == OutputError })
			assert.Equal(t, tt.want, e["file_error"])
			assert.Equal(t, true, c.prop("pause"))
			assert.Equal(t, []string{"start 1"}, c.files())
		})
	}
}

// A stream address that can't be played ends the file with an error that
// keeps the address, and the token in it, to itself.
func TestAnAddressThatCantBePlayed(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)
	away := httptest.NewServer(http.RedirectHandler("http://elsewhere.invalid/a", http.StatusFound))
	t.Cleanup(away.Close)
	for name, tc := range map[string]struct{ url, want string }{
		"not found":                  {missing.URL, "404"},
		"nothing listens":            {gone.URL, "refused"},
		"redirected to another host": {away.URL, "redirected to another host"},
		"a file that isn't there":    {"file://" + filepath.Join(t.TempDir(), "gone.flac"), "no such file"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClient(t)
			require.Equal(t, "success", c.cmd("loadfile", tc.url+"?t=s3cret", "replace"))
			end := c.waitFor(ended(1))
			assert.Equal(t, "error", end["reason"])
			msg, _ := end["file_error"].(string)
			assert.Contains(t, msg, tc.want)
			if !strings.HasPrefix(tc.url, "file:") {
				assert.NotContains(t, msg, "s3cret")
			}
		})
	}
}
