package tray

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// watcherBus makes the test binary run as a tray watcher on that bus, so the
// watcher is a process that starts when the test says.
const watcherBus = "DMUSIC_TEST_WATCHER_BUS"

func TestMain(m *testing.M) {
	if addr := os.Getenv(watcherBus); addr != "" {
		runWatcher(addr)
		return
	}
	testenv.Main(m)
}

type watcher struct{}

func (watcher) RegisterStatusNotifierItem(string) *dbus.Error { return nil }

func runWatcher(addr string) {
	conn, err := dbus.Connect(addr)
	if err != nil {
		os.Exit(1)
	}
	if err := conn.Export(watcher{}, "/StatusNotifierWatcher", watcherName); err != nil {
		os.Exit(1)
	}
	if _, err := conn.RequestName(watcherName, dbus.NameFlagDoNotQueue); err != nil {
		os.Exit(1)
	}
	os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func startWatcher(t *testing.T, addr string) (stop func()) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), watcherBus+"="+addr)
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	stop = func() { _ = in.Close(); _ = cmd.Wait() }
	t.Cleanup(stop)
	_, err = bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	return stop
}

// A host keeps the icon theme it loaded and shows a name it doesn't know as a
// missing image, so the name goes only to a host that started after the icon
// arrived.
func TestTheIconGoesByNameOnlyToAHostThatKnowsIt(t *testing.T) {
	s := testenv.NewSteps(t)
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	icon := filepath.Join(data, "icons/hicolor/scalable/apps", iconName+".svg")
	require.NoError(s, os.MkdirAll(filepath.Dir(icon), 0o755))
	// File times and process start times are only good to a few milliseconds.
	tick := func() { time.Sleep(50 * time.Millisecond) }

	addr := testenv.PrivateBus(t)
	connect := func() *dbus.Conn {
		conn, err := dbus.Connect(addr)
		require.NoError(s, err)
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tr, err := Start(ctx, connect(), Config{})
	require.NoError(s, err)
	reader := connect()
	name := func() string {
		v, err := reader.Object(tr.name, itemPath).GetProperty(ifaceItem + ".IconName")
		if err != nil {
			return err.Error()
		}
		got, _ := v.Value().(string)
		return got
	}
	follows := func(want string) {
		assert.Eventually(s, func() bool { return name() == want }, testenv.Wait, 10*time.Millisecond, "IconName %q", want)
	}

	s.Step("no watcher gets the pixmap alone")
	require.NoError(s, os.WriteFile(icon, []byte("<svg/>"), 0o644))
	tr.SetEnabled(true)
	assert.Empty(s, name())

	s.Step("a watcher started after the install gets the name")
	tick()
	stop := startWatcher(t, addr)
	follows(iconName)

	s.Step("an icon installed under a running watcher goes as a pixmap")
	stop()
	require.NoError(s, os.Remove(icon))
	stop = startWatcher(t, addr)
	follows("")
	tick()
	require.NoError(s, os.WriteFile(icon, []byte("<svg/>"), 0o644))
	tr.SetEnabled(false)
	tr.SetEnabled(true)
	assert.Empty(s, name())

	s.Step("the watcher that replaces it gets the name")
	stop()
	tick()
	startWatcher(t, addr)
	follows(iconName)
}

type fakePlayer struct{ calls chan string }

func (f fakePlayer) Toggle(context.Context) error   { f.calls <- "toggle"; return nil }
func (f fakePlayer) Next(context.Context) error     { f.calls <- "next"; return nil }
func (f fakePlayer) Previous(context.Context) error { f.calls <- "previous"; return nil }
func (f fakePlayer) SetVolume(_ context.Context, v float64, rel bool) error {
	f.calls <- "volume"
	return nil
}

func newTestTray() (*Tray, chan string) {
	calls := make(chan string, 4)
	t := &Tray{ctx: context.Background(), cfg: Config{
		Player: fakePlayer{calls},
		Show:   func() { calls <- "show" },
		Quit:   func() { calls <- "quit" },
	}}
	return t, calls
}

func labels(root menuItem) []string {
	var out []string
	for _, c := range root.Children {
		it := c.Value().(menuItem)
		if l, ok := it.Props["label"]; ok {
			out = append(out, l.Value().(string))
		} else {
			out = append(out, "--")
		}
	}
	return out
}

func TestLayoutFollowsPlayState(t *testing.T) {
	tr, _ := newTestTray()
	m := menuMethods{tr}
	_, root, err := m.GetLayout(0, -1, nil)
	require.Nil(t, err)
	assert.Equal(t, []string{"Open Dux Music", "Play", "Next", "Previous", "--", "Quit Dux Music"}, labels(root))

	tr.playing = true
	_, root, _ = m.GetLayout(0, -1, nil)
	assert.Equal(t, "Pause", labels(root)[1])

	_, root, _ = m.GetLayout(0, 0, nil)
	assert.Empty(t, root.Children)
}

func TestMenuEventDispatch(t *testing.T) {
	for _, tc := range []struct {
		id   int32
		want string
	}{{idOpen, "show"}, {idToggle, "toggle"}, {idNext, "next"}, {idPrevious, "previous"}, {idQuit, "quit"}} {
		tr, calls := newTestTray()
		require.Nil(t, menuMethods{tr}.Event(tc.id, "clicked", dbus.MakeVariant(""), 0))
		select {
		case got := <-calls:
			assert.Equal(t, tc.want, got)
		case <-time.After(time.Second):
			t.Fatalf("item %d: nothing happened", tc.id)
		}
	}
}

// A desktop may render the tooltip as markup, so a tag or a server can't put
// any in it.
func TestTheTooltipShowsMarkupAsText(t *testing.T) {
	got := tooltipText(player.Status{Track: &source.Track{Title: `Song <img src="http://host/x.png">`, Artist: "A & B"}})
	assert.Equal(t, `Song &lt;img src="http://host/x.png"&gt; — A &amp; B`, got)
	assert.Empty(t, tooltipText(player.Status{}))
}
