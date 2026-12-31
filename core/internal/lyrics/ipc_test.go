package lyrics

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

func TestLyricsOverTheSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	s := quietService(t, dir, func(string, any) {}, nil)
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
	require.True(t, rd.Scan(), "handshake")
	call := func(method, params string) string {
		_, err := c.Write([]byte(`{"id":1,"method":"lyrics.` + method + `","params":{` + params + `}}` + "\n"))
		require.NoError(t, err)
		require.True(t, rd.Scan())
		return rd.Text()
	}
	song := `"library":"srv","id":"song"`
	for _, step := range []struct{ method, params, want string }{
		{"get", `"library":"srv"`, "library and id are required"},
		{"get", song, "from the server"},
		{"choices", song, `"source":"server"`},
		{"choose", song + `,"source":"kugou"`, `"error"`},
		{"choose", song + `,"source":"server"`, `true`},
		{"setOffset", `"by":1,"to":1`, "give one of to and by"},
		{"setOffset", `"to":"x"`, `"error"`},
		{"setOffset", `"by":"x"`, `"error"`},
		{"setProviders", "", "providers is required"},
		{"setProviders", `"providers":[1]`, "expected ids"},
		{"setProviders", `"providers":"nope"`, `"error"`},
		{"setProviders", `"providers":[{"id":"server","enabled":true}]`, `"name":"Server","enabled":true`},
		{"setProviders", `"providers":["lrclib"]`, `"name":"LRCLIB","enabled":true`},
		{"providers", "", `"name":"LRCLIB","enabled":true`},
	} {
		assert.Contains(t, call(step.method, step.params), step.want, "%s %s", step.method, step.params)
	}

	s.TrackChanged(&source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"})
	s.work.Wait()
	assert.Contains(t, call("setOffset", `"to":1.5`), `"offset":1.5`)
	assert.Contains(t, call("setOffset", `"by":-0.5`), `"offset":1`)
	assert.FileExists(t, s.offsetPath("srv:song"))
}
