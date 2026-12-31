package saverules

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

func TestSaveOverIPC(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	var runner *Runner
	reg := ipc.NewRegistry()
	Register(reg, func() *Runner { return runner })
	call := dialSave(t, reg)
	album := map[string]any{"library": e.lib, "kind": source.ItemAlbum, "id": "A1"}

	s.Step("without a runner every method says so")
	assert.Equal(s, "saving files is not available", call("save.status", nil).Error)
	runner = e.r

	s.Step("opening a folder holds up no later request")
	open, ok := reg.Find("save.open")
	require.True(s, ok)
	assert.True(s, open.Read)

	s.Step("the format and the location are set, bad ones refused")
	assert.Empty(s, call("save.setFormat", map[string]any{"format": "aac"}).Error)
	assert.NotEmpty(s, call("save.setFormat", map[string]any{"format": "mp3"}).Error)
	assert.Equal(s, "mode must be text", call("save.setLocation", map[string]any{"mode": 1}).Error)
	assert.Empty(s, call("save.setLocation", map[string]any{"mode": LocationFolder, "folder": e.folder}).Error)
	status := call("save.status", nil).Result
	assert.Equal(s, "aac", status["format"])

	s.Step("an item is saved, opened and asked about")
	var opened string
	e.r.cfg.OpenFolder = func(_ context.Context, dir string) error { opened = dir; return nil }
	assert.Empty(s, call("save.item", album).Error)
	e.idle(s.T)
	assert.Empty(s, call("save.open", album).Error)
	assert.Equal(s, filepath.Join(e.folder, "Band", "Record"), opened)
	assert.Empty(s, call("save.open", nil).Error)
	assert.Equal(s, e.folder, opened)
	state := call("save.state", map[string]any{"items": []any{album}}).Result
	assert.Equal(s, transfer.Done, state["items"].([]any)[0].(map[string]any)["state"])
	assert.NotEmpty(s, call("save.state", map[string]any{"items": "A1"}).Error)

	s.Step("what can't be saved is refused")
	for name, ref := range map[string]map[string]any{
		"no id":                  {"library": e.lib, "kind": source.ItemAlbum},
		"unknown kind":           {"library": e.lib, "kind": "shelf", "id": "A1"},
		"unknown library":        {"library": "nope", "kind": source.ItemAlbum, "id": "A1"},
		"a library that can't":   {"library": e.plain, "kind": source.ItemAlbum, "id": "A1"},
		"a control character id": {"library": e.lib, "kind": source.ItemAlbum, "id": "A\x00"},
	} {
		assert.NotEmpty(s, call("save.item", ref).Error, name)
	}
	assert.NotEmpty(s, call("save.tracks", map[string]any{"tracks": []any{"nope:a"}}).Error)
	assert.NotEmpty(s, call("save.tracks", map[string]any{"tracks": []any{e.plain + ":a"}}).Error)

	s.Step("tracks and items that wait are canceled")
	e.refuse(source.ErrBotCheck, time.Hour)
	other := t.TempDir()
	ref := e.lib + ":c"
	assert.Equal(s, float64(1), call("save.tracks", map[string]any{"tracks": []any{ref}, "folder": other}).Result["queued"])
	assert.NotEmpty(s, call("save.tracks", map[string]any{"tracks": 1}).Error)
	assert.Equal(s, float64(1), call("save.cancel", map[string]any{"folder": other}).Result["canceled"])
	e.idle(s.T)
	assert.Contains(s, call("save.cancel", album).Result, "canceled")

	s.Step("a rule is added and removed")
	added := call("save.addRule", map[string]any{"library": e.lib, "kind": KindAlbum, "id": "A1", "folder": other})
	require.Empty(s, added.Error)
	assert.Len(s, e.r.Status().Rules, 1)
	assert.Empty(s, call("save.removeRule", map[string]any{"id": added.Result["id"]}).Error)
	assert.Empty(s, e.r.Status().Rules)
}

type saveReply struct {
	ID     int            `json:"id"`
	Error  string         `json:"error"`
	Result map[string]any `json:"result"`
}

// dialSave serves reg and returns what calls a method of it.
func dialSave(t *testing.T, reg *ipc.Registry) func(method string, params map[string]any) saveReply {
	t.Helper()
	srv := ipc.NewServer(reg, ipc.NewBus())
	require.NoError(t, srv.Listen())
	go func() { assert.NoError(t, srv.Serve(t.Context())) }()
	conn, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close(); srv.Close() })
	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, 1<<20)
	require.True(t, lines.Scan(), "the greeting")
	id := 0
	return func(method string, params map[string]any) saveReply {
		t.Helper()
		id++
		require.NoError(t, conn.SetDeadline(time.Now().Add(testenv.Wait)))
		require.NoError(t, json.NewEncoder(conn).Encode(map[string]any{"id": id, "method": method, "params": params}))
		require.True(t, lines.Scan(), "%s: %v", method, lines.Err())
		var got saveReply
		require.NoError(t, json.Unmarshal(lines.Bytes(), &got))
		require.Equal(t, id, got.ID)
		return got
	}
}
