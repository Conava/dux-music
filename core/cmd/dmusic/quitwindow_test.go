package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// An open window holds things the daemon should have before it stops, for a
// restart as for a quit.
func TestRestartAsksTheWindowFirst(t *testing.T) {
	// runDaemon can run only once in a process, so it gets one of its own.
	const child = "DMUSIC_TEST_DAEMON"
	if os.Getenv(child) == "" {
		ctx, cancel := context.WithTimeout(t.Context(), 2*testenv.Wait)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	done := make(chan error, 1)
	var next *relaunch
	go func() {
		r, err := runDaemon()
		next = r
		done <- err
	}()

	var socket string
	require.Eventually(t, func() bool {
		var err error
		socket, err = ipc.FindRunningSocket()
		return err == nil
	}, testenv.Wait, 20*time.Millisecond)
	c, err := net.Dial("unix", socket)
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
	sc := bufio.NewScanner(c)
	sc.Buffer(nil, 1<<20)
	// event reads up to the next event or the reply with id.
	event := func(id float64) string {
		for sc.Scan() {
			var line map[string]any
			require.NoError(t, json.Unmarshal(sc.Bytes(), &line))
			if name, ok := line["event"].(string); ok {
				return name
			}
			if line["id"] == id {
				return ""
			}
		}
		return ""
	}
	send := func(line string) {
		_, err := c.Write([]byte(line + "\n"))
		require.NoError(t, err)
	}
	send(`{"id":1,"method":"subscribe","params":{"topics":["quitting"]}}`)
	event(1)
	// Answered once startup is done.
	send(`{"id":2,"method":"version","params":{}}`)
	event(2)
	send(`{"id":3,"method":"daemon.restart"}`)
	event(3)
	assert.Equal(t, "quitting", event(0))
	send(`{"id":4,"method":"unsubscribe","params":{"topics":["quitting"]}}`)

	select {
	case err := <-done:
		require.NoError(t, err)
		assert.NotNil(t, next, "a restart")
	case <-time.After(testenv.Wait):
		require.FailNow(t, "the daemon never stopped")
	}
}
