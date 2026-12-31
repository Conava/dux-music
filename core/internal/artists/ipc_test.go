package artists

import (
	"bufio"
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestArtistPagesOverTheSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := &fakeLib{info: source.ArtistInfo{Artist: source.Artist{Library: "srv", ID: "a", Name: "Known"}}}
	s, _ := newService(t, lib, true)
	s.online.ep.FanartTV = s.online.ep.Commons
	var svc *Service
	r := ipc.NewRegistry()
	Register(r, func() *Service { return svc })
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
	call := func(method, params, want string) {
		_, err := c.Write([]byte(`{"id":1,"method":"` + method + `","params":{` + params + `}}` + "\n"))
		require.NoError(t, err)
		require.True(t, rd.Scan())
		assert.Contains(t, rd.Text(), want, "%s %s", method, params)
	}
	call("browse.artist", "", "not available")
	svc = s
	known := `"library":"srv","id":"a","name":"Known"`
	call("browse.artist", known, "Known is a band.")
	call("artistInfo.setKey", `"provider":"fanarttv","key":"secretkey"`, `"hasKey":true`)
	call("browse.artistImage", known, `"source":"fanart.tv"`)
	s.online.ep.FanartTV = "http://127.0.0.1:1"
	_, err = s.online.fanartImage(ctx, "mb-known")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secretkey", "the key stays out of errors")
	call("browse.artistImage", `"library":"srv","id":"c","name":"Nobody"`, `"path":""`)
	call("browse.artistPlaylists", known, `"result"`)
	call("artistInfo.status", "", `"online":true`)
	call("artistInfo.setKey", `"provider":"nope","key":"x"`, "provider must be")
	call("artistInfo.setKey", `"provider":"fanarttv","key":"a b"`, "doesn't look like an API key")
	call("artistInfo.setKey", `"provider":"fanarttv","key":"secretkey"`, `"hasKey":true`)
	call("artistInfo.setKey", `"provider":"fanarttv","key":""`, `"hasKey":false`)
}
