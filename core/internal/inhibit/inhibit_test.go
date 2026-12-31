package inhibit

import (
	"context"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestWanted(t *testing.T) {
	for _, tc := range []struct {
		name           string
		on             bool
		state          player.State
		casting, feeds bool
		want           bool
	}{
		{"playing here", true, player.StatePlaying, false, false, true},
		{"setting off", false, player.StatePlaying, false, false, false},
		{"paused", true, player.StatePaused, false, false, false},
		{"stopped", true, player.StateStopped, false, false, false},
		{"cast device fetches itself", true, player.StatePlaying, true, false, false},
		{"cast device is fed from here", true, player.StatePlaying, true, true, true},
		{"cast paused", true, player.StatePaused, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Wanted(tc.on, player.Status{State: tc.state, Casting: tc.casting}, tc.feeds))
		})
	}
}

func TestKeeper(t *testing.T) {
	held, taken := 0, 0
	k := NewKeeper(func(context.Context) (func(), error) {
		held++
		taken++
		return func() { held-- }, nil
	})
	k.Set(true)
	k.Set(true)
	assert.Equal(t, 1, held, "one lock however often playing is reported")
	assert.Equal(t, 1, taken)
	k.Set(false)
	assert.Equal(t, 0, held)
	k.Set(true)
	k.Close()
	assert.Equal(t, 0, held, "quitting releases")
	k.Set(true)
	assert.Equal(t, 0, held, "nothing is taken after quitting")
}

type fakeLogind struct {
	mu    sync.Mutex
	args  []string
	ends  []*os.File
	given []*os.File
}

func (f *fakeLogind) Inhibit(what, who, why, mode string) (dbus.UnixFD, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	f.args = []string{what, who, why, mode}
	f.ends, f.given = append(f.ends, r), append(f.given, w)
	return dbus.UnixFD(w.Fd()), nil
}

func connect(t *testing.T, addr string) *dbus.Conn {
	c, err := dbus.Connect(addr)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func own(t *testing.T, c *dbus.Conn, name string) {
	reply, err := c.RequestName(name, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
}

func TestLogindLock(t *testing.T) {
	addr := testenv.PrivateBus(t)
	server, fake := connect(t, addr), &fakeLogind{}
	require.NoError(t, server.Export(fake, logindPath, logindManager))
	own(t, server, logindName)

	lock, err := Find(context.Background(), false, connect(t, addr), nil)
	require.NoError(t, err)
	release, err := lock(context.Background())
	require.NoError(t, err)

	fake.mu.Lock()
	assert.Equal(t, []string{"sleep", "Dux Music", "Playing music", "block"}, fake.args, "suspend only, the screen may turn off")
	require.NoError(t, fake.given[0].Close())
	end := fake.ends[0]
	fake.mu.Unlock()
	require.NoError(t, syscall.SetNonblock(int(end.Fd()), true))
	require.NoError(t, end.SetReadDeadline(time.Now().Add(100*time.Millisecond)))
	_, err = end.Read(make([]byte, 1))
	require.ErrorIs(t, err, os.ErrDeadlineExceeded, "held until released")
	release()
	require.NoError(t, end.SetReadDeadline(time.Now().Add(testenv.Wait)))
	_, err = end.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}

type fakePortal struct {
	mu     sync.Mutex
	flags  uint32
	closed int
}

type fakeRequest struct{ p *fakePortal }

func (r fakeRequest) Close() *dbus.Error {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	r.p.closed++
	return nil
}

type fakeInhibit struct {
	p    *fakePortal
	conn *dbus.Conn
}

func (f fakeInhibit) Inhibit(window string, flags uint32, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.p.mu.Lock()
	defer f.p.mu.Unlock()
	f.p.flags = flags
	const path = dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1/a")
	if err := f.conn.Export(fakeRequest{f.p}, path, requestIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return path, nil
}

type fakeProps struct{}

func (fakeProps) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(uint32(3)), nil
}

func TestPortalLock(t *testing.T) {
	for _, flatpak := range []bool{true, false} {
		addr := testenv.PrivateBus(t)
		server, fake := connect(t, addr), &fakePortal{}
		require.NoError(t, server.Export(fakeInhibit{fake, server}, portalPath, portalInhibit))
		require.NoError(t, server.Export(fakeProps{}, portalPath, "org.freedesktop.DBus.Properties"))
		own(t, server, portalName)

		// outside a Flatpak the portal stands in only when logind is missing
		lock, err := Find(context.Background(), flatpak, connect(t, addr), connect(t, addr))
		require.NoError(t, err)
		release, err := lock(context.Background())
		require.NoError(t, err)
		release()
		fake.mu.Lock()
		assert.Equal(t, uint32(4), fake.flags, "the suspend flag only")
		assert.Equal(t, 1, fake.closed)
		fake.mu.Unlock()
	}
}

func TestNeitherService(t *testing.T) {
	addr := testenv.PrivateBus(t)
	_, err := Find(context.Background(), false, connect(t, addr), connect(t, addr))
	require.Error(t, err)
	_, err = Find(context.Background(), false, nil, nil)
	require.Error(t, err)
}
