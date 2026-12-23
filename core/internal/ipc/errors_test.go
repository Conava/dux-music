package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// Every way of answering words an error the same, so the UI can word it
// whichever method failed. Only a call to a server says the server was slow.
func TestErrorRepliesCarryOneCode(t *testing.T) {
	reason := library.Reason{Code: "serverAuth", Message: "Wrong password"}
	slow := fmt.Errorf("get: %w", context.DeadlineExceeded)
	ways := map[string]func(*ConnWriter, error){
		"local":  func(w *ConnWriter, err error) { Reply(w, 1)(nil, err) },
		"server": func(w *ConnWriter, err error) { replyServer(w, 1)(nil, err) },
		"error":  func(w *ConnWriter, err error) { respondErr(w, 1, err) },
		"player": func(w *ConnWriter, err error) { respondPlayer(w, 1, err) },
	}
	same := func(want codedError) map[string]codedError {
		return map[string]codedError{"local": want, "server": want, "error": want, "player": want}
	}
	server := codedError{Error: "the server didn't answer in time", Code: "serverUnreachable"}
	for _, tc := range []struct {
		name string
		err  error
		want map[string]codedError
	}{
		{"plain", errors.New("boom"), same(codedError{Error: "boom"})},
		{"reason", fmt.Errorf("add: %w", reason), same(codedError{Error: "Wrong password", Code: "serverAuth"})},
		{"detailed", library.Detailed{Reason: reason, Detail: "Home"}, same(codedError{Error: "Wrong password", Code: "serverAuth", Detail: "Home"})},
		{"source code", fmt.Errorf("play: %w", source.ErrBotCheck), same(codedError{Error: "play: " + source.ErrBotCheck.Message, Code: "botCheck"})},
		{"not found", fmt.Errorf("album: %w", source.ErrNotFound), same(codedError{Error: "album: not found", Code: "notFound"})},
		{"timeout", slow, map[string]codedError{
			"local":  {Error: "it took too long"},
			"server": server,
			"error":  server,
			// Keeps its code; the player itself is no server.
			"player": {Error: "it took too long", Code: "serverUnreachable"},
		}},
	} {
		for way, answer := range ways {
			conn, peer := net.Pipe()
			t.Cleanup(func() { conn.Close(); peer.Close() })
			go answer(duxipc.NewConnWriter(conn), tc.err)
			rd := bufio.NewScanner(peer)
			require.True(t, rd.Scan())
			var got codedError
			require.NoError(t, json.Unmarshal(rd.Bytes(), &got))
			want := tc.want[way]
			want.ID = 1
			assert.Equal(t, want, got, "%s: %s", way, tc.name)
		}
	}
}
