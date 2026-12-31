package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type quitClient struct {
	t  *testing.T
	c  net.Conn
	sc *bufio.Scanner
}

func (q quitClient) send(method, params string) {
	q.t.Helper()
	_, err := q.c.Write([]byte(`{"id":1,"method":"` + method + `","params":` + params + "}\n"))
	require.NoError(q.t, err)
}

func (q quitClient) read() map[string]any {
	q.t.Helper()
	require.True(q.t, q.sc.Scan(), "no line from the daemon")
	var line map[string]any
	require.NoError(q.t, json.Unmarshal(q.sc.Bytes(), &line))
	return line
}

// Before it stops, the daemon gives a window that listens for it a moment to
// send what it holds. It doesn't wait for anything else.
func TestQuittingWaitsForTheWindowOnly(t *testing.T) {
	const limit = 2 * time.Second
	for _, tc := range []struct {
		name string
		// window is what the connected client does, after it subscribed to
		// topics and the quit began.
		topics string
		window func(q quitClient)
		// waits says the daemon stops only at the limit.
		waits bool
	}{
		{name: "no window"},
		{name: "a client that watches every event", topics: `{}`},
		{name: "a window that has sent it all", topics: `{"topics":["quitting"]}`, window: func(q quitClient) {
			assert.Equal(q.t, "quitting", q.read()["event"])
			q.send("unsubscribe", `{"topics":["quitting"]}`)
		}},
		{name: "a window that goes away", topics: `{"topics":["quitting"]}`, window: func(q quitClient) { q.c.Close() }},
		{name: "a window that doesn't answer", topics: `{"topics":["quitting"]}`, waits: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			bus := NewBus()
			r := NewRegistry()
			r.Topics(TopicUI)
			srv := NewServer(r, bus)
			require.NoError(t, srv.Listen())
			go func() { _ = srv.Serve(ctx) }()
			var q quitClient
			if tc.topics != "" {
				c, err := net.Dial("unix", srv.SocketPath())
				require.NoError(t, err)
				t.Cleanup(func() { c.Close() })
				require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
				q = quitClient{t, c, bufio.NewScanner(c)}
				q.read() // handshake
				q.send("subscribe", tc.topics)
				q.read()
			}
			stopped := make(chan time.Time, 2)
			quit := QuitAfterWindow(bus, limit, func() { stopped <- time.Now() })
			began := time.Now()
			quit()
			quit()
			assert.Less(t, time.Since(began), limit/4, "quit returns at once")
			if tc.window != nil {
				tc.window(q)
			}
			select {
			case at := <-stopped:
				if tc.waits {
					assert.GreaterOrEqual(t, at.Sub(began), limit)
				} else {
					assert.Less(t, at.Sub(began), limit/2)
				}
			case <-time.After(testenv.Wait):
				require.FailNow(t, "the daemon never stopped")
			}
			select {
			case <-stopped:
				assert.Fail(t, "stopped twice")
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}
