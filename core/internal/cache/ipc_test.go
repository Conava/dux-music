package cache

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Every cache method over the socket: what it answers, what it refuses, and a
// daemon whose cache couldn't open.
func TestTheMethodsOverTheSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := setup(t, "", nil, nil)
	var c *Cache
	r := ipc.NewRegistry()
	Register(r, func() *Cache { return c })
	srv := ipc.NewServer(r, ipc.NewBus())
	require.NoError(t, srv.Listen())
	go func() { _ = srv.Serve(ctx) }()
	conn, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(testenv.Wait)))
	rd := bufio.NewScanner(conn)
	rd.Buffer(nil, 1<<20)
	require.True(t, rd.Scan(), "handshake")
	call := func(method, params string) string {
		request := `{"id":1,"method":"` + method + `","params":` + strings.ReplaceAll(params, "LIB", e.lib) + "}\n"
		_, err := conn.Write([]byte(request))
		require.NoError(t, err)
		require.True(t, rd.Scan())
		var reply struct {
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rd.Bytes(), &reply))
		if reply.Error != "" {
			return "error: " + reply.Error
		}
		return string(reply.Result)
	}

	assert.Equal(t, "error: the track cache is not available", call("cache.status", "{}"))
	c = e.c
	e.c.limit = 1 << 30

	const ok = `{"ok":true}`
	// In order: later calls see what earlier ones did.
	for _, tt := range []struct{ method, params, want string }{
		{"cache.addRule", `{"library":"LIB","kind":"album","id":"A1"}`, ok},
		{"cache.addRule", `{"library":"LIB","kind":"album","id":"A1"}`, ok},
		{"cache.addRule", `{"library":"LIB","kind":"genre"}`, "error: "},
		{"cache.addRule", `{"library":"nope","kind":"album","id":"A1"}`, "isn't a working server source"},
		{"cache.addRule", `{"kind":"album","id":"A1"}`, "error: "},
		{"cache.addRule", `{"library":"LIB","kind":"played","limit":"{\"songs\":5}"}`, ok},
		{"cache.updateRule", `{"library":"LIB","kind":"played","limit":{"bytes":200000000}}`, ok},
		{"cache.updateRule", `{"library":"LIB","kind":"played","limit":"many"}`, "limit must be {songs:N} or {bytes:N}"},
		{"cache.updateRule", `{"library":"LIB","kind":"played","limit":{"songs":"x"}}`, "limit must be"},
		{"cache.updateRule", `{"library":"LIB","kind":"played","limit":{"songs":-1}}`, "error: "},
		{"cache.updateRule", `{"library":"LIB","kind":"played","scope":3}`, "scope must be a source id"},
		{"cache.updateRule", `{"library":"LIB","kind":"played"}`, "give a limit or a scope"},
		{"cache.updateRule", `{"library":"LIB","kind":"album","id":"A1","scope":""}`, "can't change its source"},
		{"cache.updateRule", `{"library":"LIB","kind":"album","id":"A1","limit":{"songs":1}}`, "has no limit"},
		{"cache.updateRule", `{"library":"LIB","kind":"favorites","limit":{"songs":1}}`, "there is no such rule"},
		{"cache.updateRule", `{"library":"LIB","kind":"played","scope":"nope"}`, "isn't a working server source"},
		{"cache.keep", `{"tracks":["LIB:c"],"keep":true}`, ok},
		{"cache.keep", `{"tracks":["LIB:c"]}`, "keep must be true or false"},
		{"cache.keep", `{"tracks":["c"],"keep":true}`, "is not library:id"},
		{"cache.keepState", `{"tracks":["LIB:c","LIB:d"]}`, `{"kept":1,"held":0}`},
		{"cache.state", `{"items":[{"library":"LIB","kind":"album","id":"A1"}]}`, `"total":2`},
		{"cache.state", `{"items":"A1"}`, "items must be a list"},
		{"cache.setLimit", `{"mb":200}`, ok},
		{"cache.setLimit", `{"mb":1}`, "at least 100 MB"},
		{"cache.setLimit", `{"mb":"x"}`, "error: "},
		{"cache.status", `{}`, `"limit":200000000`},
		{"cache.list", `{"library":"LIB"}`, `"id":"c"`},
		{"cache.tracks", `{"library":"LIB","limit":1}`, `"total":`},
		{"cache.tracks", `{}`, "library is required"},
		{"cache.tracks", `{"library":"LIB","offset":"x"}`, "error: "},
		{"cache.tracks", `{"library":"LIB","limit":"x"}`, "error: "},
		{"cache.tracks", `{"library":"LIB","excluded":"x"}`, "excluded must be true or false"},
		{"cache.delete", `{"track":"LIB:c","exclude":true}`, ok},
		{"cache.tracks", `{"library":"LIB","excluded":true}`, `"total":1`},
		{"cache.delete", `{"track":["LIB:a","LIB:b"]}`, "give exactly one track"},
		{"cache.delete", `{"track":"LIB:c","exclude":"x"}`, "exclude must be true or false"},
		{"cache.include", `{"track":"LIB:c"}`, ok},
		{"cache.tracks", `{"library":"LIB","excluded":true}`, `"total":0`},
		{"cache.removeRule", `{"library":"LIB","kind":"album","id":"A1"}`, ok},
		{"cache.clear", `{}`, ok},
		{"cache.list", `{}`, `[]`},
	} {
		got := call(tt.method, tt.params)
		// Downloads what the call queued.
		e.settle(t)
		assert.Contains(t, got, tt.want, "%s %s", tt.method, tt.params)
	}
}
