package scrobble

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestAccountsOverTheSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	l := libs{"srv": &serverSource{localSource: localSource{"srv"}}}
	s := newTestService(t, l, &fakeServices{}, t.TempDir())
	r := ipc.NewRegistry()
	Register(r, func() *Service { return s })
	srv := ipc.NewServer(r, ipc.NewBus())
	require.NoError(t, srv.Listen())
	go func() { _ = srv.Serve(ctx) }()
	c, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
	rd := bufio.NewScanner(c)
	rd.Buffer(nil, 1<<20)
	require.True(t, rd.Scan(), "handshake")
	for _, step := range []struct{ method, params, want string }{
		{"connect", `"service":"other"`, `"error"`},
		{"connect", `"service":"listenbrainz","token":" "`, "user token is required"},
		{"connect", `"service":"listenbrainz","token":"bad"`, `"error"`},
		{"connect", `"service":"listenbrainz","token":"good"`, `"user":"ann"`},
		{"finishAuth", "", "start the Last.fm sign-in first"},
		{"connect", `"service":"lastfm","apiKey":"k","apiSecret":"shh"`, `"authUrl":"https://auth.example/`},
		{"finishAuth", "", `"user":"bob"`},
		{"test", `"service":"listenbrainz"`, `"user":"ann"`},
		{"test", `"service":"lastfm"`, `"user":"bob"`},
		{"test", `"service":"other"`, `"error"`},
		{"setEnabled", `"service":"lastfm","enabled":false`, `"result"`},
		{"setHearts", `"enabled":true`, `"result"`},
		{"setLibraryServer", `"library":"srv","enabled":false`, `"result"`},
		{"setLibraryAccounts", `"library":"srv","enabled":false`, `"result"`},
		{"setLibraryAccounts", `"library":"none","enabled":false`, ""},
		{"disconnect", `"service":"listenbrainz"`, `"result"`},
		{"test", `"service":"listenbrainz"`, `"error"`},
		{"status", "", `"result"`},
	} {
		_, err := c.Write([]byte(`{"id":1,"method":"scrobble.` + step.method + `","params":{` + step.params + `}}` + "\n"))
		require.NoError(t, err)
		require.True(t, rd.Scan())
		assert.Contains(t, rd.Text(), step.want, "%s %s", step.method, step.params)
	}
}

// A queue this version can't read is kept beside it, not written over.
func TestAnUnreadableQueueIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, queueFile)
	require.NoError(t, os.WriteFile(path, []byte(`{"version":99,"items":[]}`), 0o600))
	assert.Zero(t, openQueue(path).len())
	assert.NoFileExists(t, path)
	kept, err := filepath.Glob(path + "*")
	require.NoError(t, err)
	require.Len(t, kept, 1)
	data, err := os.ReadFile(kept[0])
	require.NoError(t, err)
	assert.Contains(t, string(data), `"version":99`)
}
