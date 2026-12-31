package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// client talks to an engine playing to a recording Null output.
type client struct {
	t   *testing.T
	nc  net.Conn
	out *Null
	enc *json.Encoder

	mu      sync.Mutex
	id      int64
	replies map[int64]chan map[string]any
	events  []map[string]any
	done    chan struct{}
	// serveErr is what Serve returned; read after done closes.
	serveErr error
}

func newClient(t *testing.T) *client {
	out := NewNull(true)
	c := newClientOn(t, out)
	c.out = out
	return c
}

// newClientOn talks to an engine playing to out, with the backend's env.
func newClientOn(t *testing.T, out Output, env ...string) *client {
	a, b := net.Pipe()
	c := &client{t: t, nc: b, enc: json.NewEncoder(b), replies: map[int64]chan map[string]any{},
		done: make(chan struct{})}
	go func() {
		defer close(c.done)
		c.serveErr = Serve(a, out, env)
	}()
	go func() {
		sc := bufio.NewScanner(b)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			c.mu.Lock()
			if id, ok := m["request_id"].(float64); ok {
				if ch := c.replies[int64(id)]; ch != nil {
					ch <- m
				}
			} else {
				c.events = append(c.events, m)
			}
			c.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		b.Close()
		<-c.done
	})
	return c
}

// cmd sends a command and returns its reply's error field.
func (c *client) cmd(args ...any) string {
	c.t.Helper()
	return c.reply(args...)["error"].(string)
}

// prop reads a property; the error text stands in for one that has no value.
func (c *client) prop(name string) any {
	c.t.Helper()
	m := c.reply("get_property", name)
	if e := m["error"]; e != "success" {
		return e
	}
	return m["data"]
}

func (c *client) reply(args ...any) map[string]any {
	c.t.Helper()
	c.mu.Lock()
	c.id++
	id := c.id
	ch := make(chan map[string]any, 1)
	c.replies[id] = ch
	c.mu.Unlock()
	require.NoError(c.t, c.enc.Encode(map[string]any{"command": args, "request_id": id}))
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatalf("no reply to %v", args)
		return nil
	}
}

// waitFor waits for an event and returns it.
func (c *client) waitFor(pred func(map[string]any) bool) map[string]any {
	c.t.Helper()
	var found map[string]any
	require.Eventually(c.t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.events {
			if pred(e) {
				found = e
				return true
			}
		}
		return false
	}, testenv.Wait, 10*time.Millisecond)
	return found
}

// files lists the start-file and end-file events: "start 1", "end 1 eof".
func (c *client) files() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, e := range c.events {
		switch e["event"] {
		case "start-file":
			out = append(out, fmt.Sprintf("start %v", e["playlist_entry_id"]))
		case "end-file":
			out = append(out, fmt.Sprintf("end %v %v", e["playlist_entry_id"], e["reason"]))
		}
	}
	return out
}

func ended(id int) func(map[string]any) bool {
	return func(e map[string]any) bool {
		return e["event"] == "end-file" && e["playlist_entry_id"] == float64(id)
	}
}

// Two files join on one stream when their formats match and gapless is on;
// otherwise the first plays out and a new stream opens. No frame is lost.
func TestGapless(t *testing.T) {
	for _, tt := range []struct {
		name          string
		rateA, rateB  int
		gapless       string
		wantStreams   int
		wantFramesOut int
	}{
		{"same format", 44100, 44100, "weak", 1, 2 * 4410},
		{"rate changes", 44100, 48000, "weak", 2, 4410 + 4800},
		{"gapless off", 44100, 44100, "no", 2, 2 * 4410},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			a, b := filepath.Join(dir, "a.wav"), filepath.Join(dir, "b.wav")
			writeWAV(t, a, tt.rateA, 1, 0.1, 0.5)
			writeWAV(t, b, tt.rateB, 1, 0.1, 0.5)
			c := newClient(t)
			require.Equal(t, "success", c.cmd("set_property", "gapless-audio", tt.gapless))
			require.Equal(t, "success", c.cmd("loadfile", a, "replace", "-1"))
			require.Equal(t, "success", c.cmd("loadfile", b, "append", "-1"))
			c.waitFor(ended(2))
			assert.Equal(t, []string{"start 1", "end 1 eof", "start 2", "end 2 eof"}, c.files())
			frames, streams := c.out.Frames()
			assert.Equal(t, tt.wantStreams, streams)
			assert.Len(t, frames, tt.wantFramesOut)
		})
	}
}

// What is heard is ReplayGain times mpv's cubic volume curve; mute is silence.
func TestGain(t *testing.T) {
	for _, tt := range []struct {
		name  string
		props [][2]any
		opts  string
		want  float64
	}{
		{"untouched", nil, "", 1},
		{"replaygain fallback", [][2]any{{"replaygain", "track"}}, "replaygain-fallback=-6.02", 0.5},
		{"fallback without replaygain", nil, "replaygain-fallback=-6.02", 1},
		{"volume 50", [][2]any{{"volume", 50}}, "", 0.125},
		{"muted", [][2]any{{"mute", true}}, "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.wav")
			writeWAV(t, path, 8000, 1, 0.05, 1)
			c := newClient(t)
			for _, p := range tt.props {
				require.Equal(t, "success", c.cmd("set_property", p[0], p[1]))
			}
			require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1", tt.opts))
			c.waitFor(ended(1))
			frames, _ := c.out.Frames()
			require.NotEmpty(t, frames)
			peak := 0.0
			for _, v := range frames {
				peak = math.Max(peak, math.Abs(float64(v)))
			}
			assert.InDelta(t, tt.want, peak, 0.002)
		})
	}
}

// Broken or foreign files end with an error and the engine keeps serving.
func TestHostileInput(t *testing.T) {
	dir := t.TempDir()
	flacData, err := os.ReadFile(filepath.Join("testdata", "tone.flac"))
	require.NoError(t, err)
	wav := filepath.Join(dir, "long.wav")
	writeWAV(t, wav, 8000, 1, 0.05, 0.5)
	wavData, err := os.ReadFile(wav)
	require.NoError(t, err)
	// data chunk says far more than the file holds
	wavData[40], wavData[41], wavData[42], wavData[43] = 0xff, 0xff, 0xff, 0x7f
	alacData, err := os.ReadFile("testdata/tone-alac.m4a")
	require.NoError(t, err)
	random := make([]byte, 4096)
	for i := range random {
		random[i] = byte(i*131 + i/7)
	}
	for _, tt := range []struct {
		name    string
		data    []byte
		wantErr string
	}{
		{"truncated flac", flacData[:len(flacData)/3], ""},
		{"flac header only", flacData[:100], ""},
		{"oversized wav chunk", wavData, ""},
		{"random bytes", random, NeedsMPV},
		{"empty", nil, errBadFile.Error()},
		{"truncated mp4", []byte("\x00\x00\x00\x20ftypM4A \x00\x00\x00\x00"), errBadFile.Error()},
		{"alac", alacData, NeedsMPV},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name)
			require.NoError(t, os.WriteFile(path, tt.data, 0o644))
			c := newClient(t)
			require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1"))
			end := c.waitFor(ended(1))
			if tt.wantErr != "" {
				assert.Equal(t, "error", end["reason"])
				assert.Equal(t, tt.wantErr, end["file_error"])
			}
			assert.Equal(t, "success", c.cmd("get_property", "mpv-version"), "engine still answers")
		})
	}
}

// A seek lands where asked, and repeat-one plays the file again without
// ending it.
func TestSeekAndLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	writeWAV(t, path, 8000, 1, 2, 0.5)
	c := newClient(t)
	require.Equal(t, "success", c.cmd("observe_property", 1, "time-pos"))
	require.Equal(t, "success", c.cmd("set_property", "pause", true))
	require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1"))
	c.waitFor(func(e map[string]any) bool { return e["event"] == "file-loaded" })
	require.Equal(t, "success", c.cmd("seek", 1.5, "absolute"))
	c.waitFor(func(e map[string]any) bool {
		return e["event"] == "property-change" && e["name"] == "time-pos" && e["data"] == 1.5
	})
	require.Equal(t, "success", c.cmd("set_property", "loop-file", "inf"))
	require.Equal(t, "success", c.cmd("set_property", "pause", false))
	require.Eventually(t, func() bool {
		frames, _ := c.out.Frames()
		return len(frames) > 4000
	}, testenv.Wait, 10*time.Millisecond, "played past the end of the file")
	assert.Equal(t, []string{"start 1"}, c.files(), "a looped file doesn't end")
}

// Seeks queued before the pump runs them add up the way mpv's do, so a
// relative seek counts from the seek before it, not from the last position.
func TestQueuedSeeksAddUp(t *testing.T) {
	type seek struct {
		pos  float64
		mode string
	}
	tests := []struct {
		name  string
		seeks []seek
		want  float64
	}{
		{name: "relative", seeks: []seek{{5, "relative"}}, want: 8},
		{name: "two relative", seeks: []seek{{5, "relative"}, {5, "relative"}}, want: 13},
		{name: "absolute then relative", seeks: []seek{{20, "absolute"}, {5, "relative"}}, want: 25},
		{name: "relative then absolute", seeks: []seek{{5, "relative"}, {20, "absolute"}}, want: 20},
		{name: "back past the start", seeks: []seek{{-2, "relative"}, {-2, "relative"}}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ready := make(chan struct{})
			close(ready)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			e := &engine{ctx: ctx, seek: -1, pos: 3, wake: make(chan struct{}, 1),
				cur: &entry{ready: ready, in: input{seekable: true}}}
			e.wctx, e.wcancel = context.WithCancel(ctx)
			for _, s := range tt.seeks {
				require.NoError(t, e.seekCmd([]json.RawMessage{json.RawMessage(fmt.Sprint(s.pos)), json.RawMessage(`"` + s.mode + `"`)}))
			}
			assert.InDelta(t, tt.want, e.seek, 1e-9)
		})
	}
}

// A lost output ends Serve without a pause or an output error first: either
// could reach the player before the exit and carry into the restarted backend.
// The two race, so the loss repeats.
func TestLostOutputEndsServeWithoutPausing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.wav")
	writeWAV(t, path, 8000, 1, 30, 0.5)
	for range 100 {
		c := newClient(t)
		require.Equal(t, "success", c.cmd("observe_property", 1, "pause"))
		require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1"))
		require.Eventually(t, func() bool {
			frames, _ := c.out.Frames()
			return len(frames) > 0
		}, testenv.Wait, time.Millisecond)

		c.out.Lose()

		select {
		case <-c.done:
		case <-time.After(10 * time.Second):
			t.Fatal("Serve kept running on a lost output")
		}
		require.ErrorIs(t, c.serveErr, errLost)
		c.mu.Lock()
		for _, e := range c.events {
			assert.NotEqual(t, OutputError, e["event"], "no output error before the exit")
			assert.False(t, e["event"] == "property-change" && e["name"] == "pause" && e["data"] == true, "no pause before the exit: %v", e)
		}
		c.mu.Unlock()
	}
}

// The pump hits the loss on its own write, before any exit: that path must
// stay silent too, since a pause or an output error sent there is not undone.
func TestFailedWriteWithALostOutputStaysSilent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.wav")
	writeWAV(t, path, 8000, 1, 30, 0.5)
	c := newClient(t)
	require.Equal(t, "success", c.cmd("observe_property", 1, "pause"))
	c.out.FailWrites(errLost)
	require.Equal(t, "success", c.cmd("loadfile", path, "replace", "-1"))

	assert.Never(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.events {
			if e["event"] == OutputError || (e["event"] == "property-change" && e["name"] == "pause" && e["data"] == true) {
				return true
			}
		}
		return false
	}, 300*time.Millisecond, 5*time.Millisecond)
}

// What a stream has sent shows while it is still opening, so that a slow start
// isn't taken for a silent server.
func TestAnOpeningStreamTellsWhatArrived(t *testing.T) {
	more := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		for range 2 {
			_, _ = w.Write([]byte("RIFF\x00\x00\x00\x00WAVE"))
			w.(http.Flusher).Flush()
			select {
			case <-more:
			case <-r.Context().Done():
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	c := newClient(t)
	require.Equal(t, "success", c.cmd("loadfile", srv.URL, "replace"))
	got := func(n float64) {
		t.Helper()
		require.Eventually(t, func() bool {
			state, ok := c.prop("demuxer-cache-state").(map[string]any)
			return ok && state["total-bytes"] == n
		}, testenv.Wait, 5*time.Millisecond)
	}
	got(12)
	more <- struct{}{}
	got(24)
}
