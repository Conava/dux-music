package player

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
)

func TestParseMessage(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		want    message
		reply   bool
		replyOK bool
		wantErr bool
	}{
		{
			name:    "success reply",
			line:    `{"data":{"playlist_entry_id":7},"request_id":3,"error":"success"}`,
			want:    message{RequestID: 3, Error: "success", Data: json.RawMessage(`{"playlist_entry_id":7}`)},
			reply:   true,
			replyOK: true,
		},
		{
			name:  "error reply",
			line:  `{"request_id":4,"error":"property unavailable"}`,
			want:  message{RequestID: 4, Error: "property unavailable"},
			reply: true,
		},
		{
			name: "end-file with reason and entry",
			line: `{"event":"end-file","reason":"error","playlist_entry_id":2,"file_error":"loading failed"}`,
			want: message{Event: "end-file", Reason: "error", EntryID: 2, FileError: "loading failed"},
		},
		{
			name: "property change",
			line: `{"event":"property-change","id":2,"name":"time-pos","data":12.5}`,
			want: message{Event: "property-change", ID: 2, Name: "time-pos", Data: json.RawMessage(`12.5`)},
		},
		{name: "not json", line: `{"event":`, wantErr: true},
		{name: "neither reply nor event", line: `{"data":1}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMessage([]byte(tt.line))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.reply, got.isReply())
			if tt.reply {
				assert.Equal(t, tt.replyOK, got.replyError() == nil)
			}
		})
	}
}

// A fake mpv answers two commands in reverse order with an event in
// between: each caller must get its own reply and the event must queue.
func TestConnMatchesRepliesByRequestID(t *testing.T) {
	client, server := net.Pipe()
	c := newConn(client, "mpv")
	defer c.close()

	go func() {
		r := bufio.NewReader(server)
		var ids []int64
		for range 2 {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				Command   []any `json:"command"`
				RequestID int64 `json:"request_id"`
			}
			_ = json.Unmarshal(line, &req)
			ids = append(ids, req.RequestID)
		}
		write := func(s string) { _, _ = server.Write([]byte(s + "\n")) }
		write(`{"event":"start-file","playlist_entry_id":9}`)
		b, _ := json.Marshal(map[string]any{"request_id": ids[1], "error": "success", "data": "second"})
		write(string(b))
		b, _ = json.Marshal(map[string]any{"request_id": ids[0], "error": "invalid parameter"})
		write(string(b))
	}()

	type result struct {
		data string
		err  error
	}
	first := make(chan result, 1)
	go func() {
		d, err := c.command(context.Background(), "first")
		first <- result{string(d), err}
	}()
	// Make sure "first" is written before "second".
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.pending) == 1
	}, testenv.Wait, time.Millisecond)
	d, err := c.command(context.Background(), "second")
	require.NoError(t, err)
	assert.JSONEq(t, `"second"`, string(d))

	r := <-first
	assert.EqualError(t, r.err, "mpv: invalid parameter")

	evs := c.takeEvents()
	require.Len(t, evs, 1)
	assert.Equal(t, int64(9), evs[0].EntryID)
	// What waits for a reply fails once mpv goes away.
	server.Close()
	_, err = c.command(context.Background(), "get_property", "pause")
	require.Error(t, err)
}

func TestLogTextHidesStreamTokens(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"subsonic stream", "Failed to open https://music.example.net/rest/stream?u=me&t=abc&s=salt&id=1.\n", "Failed to open https://music.example.net/…"},
		{"jellyfin stream", `cannot open "http://jf.lan:8096/Audio/42/universal?api_key=secret"`, `cannot open "http://jf.lan/…"`},
		{"credentials in the host", "ffmpeg: http://user:pw@host/x", "ffmpeg: http://host/…"},
		{"local path", "Could not open /home/me/Music/a.flac", "Could not open /home/me/Music/a.flac"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, logtext.Clean(tt.in))
		})
	}
}

// An mpv built without scripting refuses --load-scripts and --ytdl and
// won't start with them.
func TestScriptArgsFollowWhatMPVAccepts(t *testing.T) {
	both := []string{"--load-scripts=no", "--ytdl=no"}
	tests := []struct {
		name   string
		binary string
		reject string
		code   string
		want   []string
	}{
		{"full build", os.Args[0], "", "", both},
		{"no lua", os.Args[0], "--ytdl=no", "", []string{"--load-scripts=no"}},
		{"no scripting", os.Args[0], "--load-scripts=no --ytdl=no", "", nil},
		{"probe exits otherwise", os.Args[0], "--load-scripts=no --ytdl=no", "2", both},
		{"probe fails otherwise", filepath.Join(t.TempDir(), "no-mpv"), "", "", both},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FAKE_MPV_REJECT", tt.reject)
			t.Setenv("FAKE_MPV_REJECT_CODE", tt.code)
			assert.Equal(t, tt.want, scriptArgs(context.Background(), tt.binary))
		})
	}
	// A backend restart reuses what the binary accepted, and probes again
	// once the binary at that path changes.
	t.Run("probed once per binary", func(t *testing.T) {
		self, err := os.ReadFile(os.Args[0])
		require.NoError(t, err)
		bin := filepath.Join(t.TempDir(), "mpv")
		require.NoError(t, os.WriteFile(bin, self, 0o755))
		var probe scriptProbe

		t.Setenv("FAKE_MPV_REJECT", "--ytdl=no")
		assert.Equal(t, []string{"--load-scripts=no"}, probe.args(context.Background(), bin))

		t.Setenv("FAKE_MPV_REJECT", "")
		assert.Equal(t, []string{"--load-scripts=no"}, probe.args(context.Background(), bin), "same binary, no new probe")

		later := time.Now().Add(time.Hour)
		require.NoError(t, os.Chtimes(bin, later, later))
		assert.Equal(t, []string{"--load-scripts=no", "--ytdl=no"}, probe.args(context.Background(), bin), "changed binary")
	})
}

// A pause event from before the reply to a pause set tells the state before
// it, such as the one observe_property sends first; it must not undo the set.
func TestAnOlderPauseEventDoesNotUndoASet(t *testing.T) {
	const event = `{"event":"property-change","id":1,"name":"pause","data":false}`
	const reply = `{"request_id":1,"error":"success"}`
	tests := []struct {
		name    string
		lines   []string
		casting bool
		want    bool
	}{
		{name: "before the reply", lines: []string{event, reply}, want: true},
		{name: "after the reply", lines: []string{reply, event}, want: false},
		{name: "after the reply, while casting", lines: []string{reply, event}, casting: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, server := net.Pipe()
			go func() {
				_, _ = bufio.NewReader(server).ReadBytes('\n')
				_, _ = server.Write([]byte(strings.Join(tt.lines, "\n") + "\n"))
			}()
			rec := &recorder{}
			p := New(Config{Publish: rec.publish})
			p.queue.Replace(tracks("a"), 0, Origin{})
			p.active = true
			p.proc = &process{conn: newConn(client, "mpv")}
			defer p.proc.conn.close()

			require.NoError(t, p.trySetProp(context.Background(), "pause", true))
			if tt.casting {
				p.remote = &fakeRemote{}
			}
			select {
			case <-p.proc.conn.notify:
			case <-time.After(5 * time.Second):
				t.Fatal("the event never came")
			}
			p.drainEvents()
			assert.Equal(t, tt.want, p.paused)
			want := map[bool]State{true: StatePaused, false: StatePlaying}[tt.want]
			assert.True(t, rec.saw(func(s Status) bool { return s.State == want }), "the status was not published")
			assert.False(t, rec.saw(func(s Status) bool { return s.State != want }))
		})
	}
}

func TestOnlyANewEnoughMPVIsUsed(t *testing.T) {
	for name, tc := range map[string]struct{ script, version, err string }{
		"new enough":     {"echo 'mpv 0.38.0 Copyright'", "0.38", ""},
		"with a v":       {"echo 'mpv v1.0.0'", "1.0", ""},
		"too old":        {"echo 'mpv 0.37.0'", "0.37", "too old"},
		"something else": {"echo 'vlc 3.0'", "", "not an mpv version"},
		"doesn't run":    {"exit 1", "", "--version"},
	} {
		bin := filepath.Join(t.TempDir(), "mpv")
		require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o755))
		version, err := CheckMPV(t.Context(), bin)
		assert.Equal(t, tc.version, version, name)
		if tc.err == "" {
			assert.NoError(t, err, name)
		} else {
			assert.ErrorContains(t, err, tc.err, name)
		}
	}
}
