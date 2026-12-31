package sandbox

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/duxlabs-dev/dux-go/portal"
	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// fakeChooser answers every file dialog with the response it is given.
type fakeChooser struct {
	conn    *dbus.Conn
	code    atomic.Uint32
	uris    atomic.Pointer[[]string]
	options atomic.Pointer[map[string]dbus.Variant]
}

func (f *fakeChooser) OpenFile(sender dbus.Sender, _, _ string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.options.Store(&options)
	token, _ := options["handle_token"].Value().(string)
	path := dbus.ObjectPath(desktopPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	code, uris := f.code.Load(), *f.uris.Load()
	go func() {
		_ = f.conn.Emit(path, requestInterface+".Response", code, map[string]dbus.Variant{"uris": dbus.MakeVariant(uris)})
	}()
	return path, nil
}

type fakeDocuments struct{}

func (fakeDocuments) GetHostPaths(ids []string) (map[string][]byte, *dbus.Error) {
	out := map[string][]byte{}
	for _, id := range ids {
		if id == "known" {
			out[id] = []byte("/home/ada/Music\x00")
		}
	}
	return out, nil
}

func TestFilesPickedThroughThePortal(t *testing.T) {
	s := testenv.NewSteps(t)
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	addr := testenv.PrivateBus(t)
	connect := func() *dbus.Conn {
		conn, err := dbus.Connect(addr)
		require.NoError(s, err)
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	ctx, cancel := context.WithTimeout(context.Background(), testenv.Wait)
	defer cancel()
	client := connect()

	s.Step("without a portal that is said")
	_, err := PickFile(ctx, client, "Choose", nil)
	assert.ErrorIs(s, err, portal.ErrNoPortal)
	_, err = HostPaths(ctx, client, []string{filepath.Join(runtimeDir, "doc", "known", "Music")})
	assert.Error(s, err)

	server := connect()
	chooser := &fakeChooser{conn: server}
	require.NoError(s, server.Export(chooser, desktopPath, fileChooserInterface))
	require.NoError(s, server.Export(fakeDocuments{}, documentsPath, documentsInterface))
	for _, name := range []string{desktopBus, documentsBus} {
		_, err := server.RequestName(name, dbus.NameFlagDoNotQueue)
		require.NoError(s, err)
	}
	answer := func(code uint32, uris ...string) { chooser.code.Store(code); chooser.uris.Store(&uris) }

	s.Step("a picked file is the first local one, asked for with the filter")
	answer(0, "https://example.org/x.json", "file:///tmp/a%20b.json")
	path, err := PickFile(ctx, client, "Choose", []string{"*.json"})
	require.NoError(s, err)
	assert.Equal(s, "/tmp/a b.json", path)
	assert.Contains(s, *chooser.options.Load(), "filters")

	s.Step("a folder is asked for where the last one was")
	answer(0, "file:///srv/music")
	path, err = PickFolder(ctx, client, "Choose", "/srv")
	require.NoError(s, err)
	assert.Equal(s, "/srv/music", path)
	assert.Equal(s, []byte("/srv\x00"), (*chooser.options.Load())["current_folder"].Value())

	s.Step("closing the dialog and picking nothing usable are told apart")
	answer(1)
	_, err = PickFolder(ctx, client, "Choose", "")
	assert.ErrorIs(s, err, portal.ErrCancelled)
	answer(0, "smb://host/share")
	_, err = PickFolder(ctx, client, "Choose", "")
	assert.ErrorContains(s, err, "no local folder")
	_, err = PickFile(ctx, client, "Choose", nil)
	assert.ErrorContains(s, err, "no local file")

	s.Step("a document portal path shows where it really is")
	inside := filepath.Join(runtimeDir, "doc", "known", "Music", "a.flac")
	hosts, err := HostPaths(ctx, client, []string{inside, "/srv/music"})
	require.NoError(s, err)
	assert.Equal(s, "/home/ada/Music/a.flac", hosts[inside])
	assert.Equal(s, "/srv/music", hosts["/srv/music"])
}
