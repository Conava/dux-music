package sandbox

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type fakeBackground struct {
	conn  *dbus.Conn
	grant bool
	mu    sync.Mutex
	asked []map[string]dbus.Variant
}

func (f *fakeBackground) RequestBackground(sender dbus.Sender, window string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	f.asked = append(f.asked, options)
	f.mu.Unlock()
	token, _ := options["handle_token"].Value().(string)
	path := dbus.ObjectPath(desktopPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	autostart, _ := options["autostart"].Value().(bool)
	go func() {
		_ = f.conn.Emit(path, requestInterface+".Response", uint32(0),
			map[string]dbus.Variant{"autostart": dbus.MakeVariant(autostart && f.grant)})
	}()
	return path, nil
}

func TestAutostartThroughThePortal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		on, grant bool
		fails     bool
	}{{"on", true, true, false}, {"off", false, true, false}, {"refused", true, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			addr := testenv.PrivateBus(t)
			server, err := dbus.Connect(addr)
			require.NoError(t, err)
			defer server.Close()
			fake := &fakeBackground{conn: server, grant: tc.grant}
			require.NoError(t, server.Export(fake, desktopPath, "org.freedesktop.portal.Background"))
			_, err = server.RequestName(desktopBus, dbus.NameFlagDoNotQueue)
			require.NoError(t, err)
			client, err := dbus.Connect(addr)
			require.NoError(t, err)
			defer client.Close()

			ctx, cancel := context.WithTimeout(context.Background(), testenv.Wait)
			defer cancel()
			err = SetAutostart(ctx, client, tc.on)
			assert.Equal(t, tc.fails, err != nil, "%v", err)
			fake.mu.Lock()
			defer fake.mu.Unlock()
			require.Len(t, fake.asked, 1)
			assert.Equal(t, tc.on, fake.asked[0]["autostart"].Value())
			assert.Equal(t, []string{"dmusic", "daemon"}, fake.asked[0]["commandline"].Value())
		})
	}
}

func TestMain(m *testing.M) { testenv.Main(m) }
