package mpris

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type fakePlayer struct {
	mu    sync.Mutex
	calls []string
	// hold, when set, runs before a call is recorded.
	hold func(ctx context.Context, call string)
}

func (f *fakePlayer) rec(c string) error { return f.recCtx(context.Background(), c) }

func (f *fakePlayer) recCtx(ctx context.Context, c string) error {
	if f.hold != nil {
		f.hold(ctx, c)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return nil
}

func (f *fakePlayer) has(c string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.calls {
		if x == c {
			return true
		}
	}
	return false
}

func (f *fakePlayer) Resume(context.Context) error   { return f.rec("resume") }
func (f *fakePlayer) Pause(context.Context) error    { return f.rec("pause") }
func (f *fakePlayer) Toggle(context.Context) error   { return f.rec("toggle") }
func (f *fakePlayer) Stop(context.Context) error     { return f.rec("stop") }
func (f *fakePlayer) Next(ctx context.Context) error { return f.recCtx(ctx, "next") }
func (f *fakePlayer) Previous(context.Context) error { return f.rec("previous") }
func (f *fakePlayer) Seek(_ context.Context, pos float64, rel bool) error {
	if rel {
		return f.rec("seek+" + ftoa(pos))
	}
	return f.rec("seek=" + ftoa(pos))
}
func (f *fakePlayer) SetVolume(_ context.Context, v float64, _ bool) error {
	return f.rec("volume=" + ftoa(v))
}
func (f *fakePlayer) SetShuffle(_ context.Context, on bool) error {
	return f.rec(fmt.Sprintf("shuffle=%t", on))
}
func (f *fakePlayer) SetRepeat(_ context.Context, m string) error { return f.rec("repeat=" + m) }

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func connect(t *testing.T, addr string) *dbus.Conn {
	c, err := dbus.Connect(addr)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestMpris(t *testing.T) {
	addr := testenv.PrivateBus(t)
	fp := &fakePlayer{}
	raised, quit := make(chan struct{}, 1), make(chan struct{}, 1)
	srv, err := Start(context.Background(), connect(t, addr), Config{Player: fp,
		Raise: func() { raised <- struct{}{} }, Quit: func() { quit <- struct{}{} },
		Cover: func(context.Context, source.Track) (string, error) { return "/tmp/cover art.jpg", nil }})
	require.NoError(t, err)

	client := connect(t, addr)
	obj := client.Object(BusName, path)
	get := func(name string) any {
		v, err := obj.GetProperty(ifacePlayer + "." + name)
		require.NoError(t, err)
		return v.Value()
	}
	require.NoError(t, client.AddMatchSignal(dbus.WithMatchInterface(ifacePlayer), dbus.WithMatchMember("Seeked")))
	signals := make(chan *dbus.Signal, 10)
	client.Signal(signals)

	track := &source.Track{Library: "lib", ID: "1", Title: "Dawn", Artist: "Alpha", Album: "Day", TrackNo: 2, Duration: 200, CoverID: "c1"}
	srv.Update(player.Status{State: player.StatePlaying, Position: 10, Duration: 200, Volume: 40, Index: 0, Length: 2,
		Track: track, Shuffle: false, Repeat: player.RepeatOne})

	assert.Equal(t, "Playing", get("PlaybackStatus"))
	assert.Equal(t, "Track", get("LoopStatus"))
	assert.Equal(t, false, get("Shuffle"))
	assert.InDelta(t, 0.4, get("Volume"), 1e-9)
	assert.Equal(t, true, get("CanGoNext"))
	assert.Equal(t, int64(10e6), get("Position"))
	require.Eventually(t, func() bool {
		md := get("Metadata").(map[string]dbus.Variant)
		return md["mpris:artUrl"].Value() == "file:///tmp/cover%20art.jpg"
	}, testenv.Wait, 10*time.Millisecond)
	md := get("Metadata").(map[string]dbus.Variant)
	assert.Equal(t, "Dawn", md["xesam:title"].Value())
	assert.Equal(t, []string{"Alpha"}, md["xesam:artist"].Value())
	assert.Equal(t, int64(200e6), md["mpris:length"].Value())
	id := md["mpris:trackid"].Value().(dbus.ObjectPath)

	// Steady progress is not a seek; a jump is.
	srv.UpdatePosition(10.5, 1)
	srv.UpdatePosition(120, 1)
	select {
	case sig := <-signals:
		assert.Equal(t, int64(120e6), sig.Body[0])
	case <-time.After(testenv.Wait):
		t.Fatal("no Seeked signal")
	}
	assert.Empty(t, signals)

	call := func(m string, args ...any) { require.NoError(t, obj.Call(ifacePlayer+"."+m, 0, args...).Err) }
	call("PlayPause")
	call("Seek", int64(-5e6))
	call("SetPosition", id, int64(30e6))
	call("SetPosition", dbus.ObjectPath("/stale"), int64(40e6))
	call("SetPosition", id, int64(300e6))
	require.NoError(t, obj.SetProperty(ifacePlayer+".LoopStatus", dbus.MakeVariant("Playlist")))
	require.NoError(t, obj.SetProperty(ifacePlayer+".Shuffle", dbus.MakeVariant(true)))
	require.NoError(t, obj.SetProperty(ifacePlayer+".Volume", dbus.MakeVariant(0.25)))
	for _, c := range []string{"toggle", "seek+-5", "seek=30", "repeat=all", "shuffle=true", "volume=25"} {
		assert.Eventually(t, func() bool { return fp.has(c) }, testenv.Wait, 5*time.Millisecond, c)
	}
	assert.False(t, fp.has("seek=40"), "stale track id")
	assert.False(t, fp.has("seek=300"), "past the end")

	for _, m := range []string{"Play", "Pause", "Stop", "Next", "Previous"} {
		call(m)
	}
	for _, c := range []string{"resume", "pause", "stop", "next", "previous"} {
		assert.Eventually(t, func() bool { return fp.has(c) }, testenv.Wait, 5*time.Millisecond, c)
	}
	assert.Error(t, obj.Call(ifacePlayer+".OpenUri", 0, "file:///x").Err)
	for method, done := range map[string]chan struct{}{"Raise": raised, "Quit": quit} {
		require.NoError(t, obj.Call("org.mpris.MediaPlayer2."+method, 0).Err)
		select {
		case <-done:
		case <-time.After(testenv.Wait):
			t.Fatal(method + " did nothing")
		}
	}
}

func TestSeekedFollowsRate(t *testing.T) {
	cases := []struct {
		name   string
		rate   float64
		to     float64
		seeked bool
	}{
		{"steady at 1.5x", 1.5, 25, false},
		{"5 s off at 1.5x", 1.5, 20, true},
		{"steady at 2x", 2, 30, false},
		{"1x would call 2x steady a seek", 1, 30, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{rate: c.rate, pos: 10, posAt: time.Now().Add(-10 * time.Second), playing: true}
			assert.Equal(t, c.seeked, s.moveTo(c.to, true, true, c.rate))
		})
	}
}

func TestRateFollowsSpeedAndWritesGoThrough(t *testing.T) {
	addr := testenv.PrivateBus(t)
	fp := &fakePlayer{}
	var mu sync.Mutex
	var rates []float64
	srv, err := Start(context.Background(), connect(t, addr), Config{Player: fp, SetRate: func(_ context.Context, r float64) error {
		mu.Lock()
		defer mu.Unlock()
		rates = append(rates, r)
		return nil
	}})
	require.NoError(t, err)
	obj := connect(t, addr).Object(BusName, path)
	get := func(name string) any {
		v, err := obj.GetProperty(ifacePlayer + "." + name)
		require.NoError(t, err)
		return v.Value()
	}
	setRate := func(v float64) error { return obj.SetProperty(ifacePlayer+".Rate", dbus.MakeVariant(v)) }

	srv.Update(player.Status{State: player.StatePlaying, Speed: 1.5, CanChangeSpeed: true})
	assert.Equal(t, 1.5, get("Rate"))
	assert.Equal(t, 0.5, get("MinimumRate"))
	assert.Equal(t, 2.0, get("MaximumRate"))

	require.NoError(t, setRate(3))
	require.NoError(t, setRate(1.5))
	require.NoError(t, setRate(0))
	assert.Eventually(t, func() bool { return fp.has("pause") }, testenv.Wait, 5*time.Millisecond)
	assert.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(rates) == 2 }, testenv.Wait, 5*time.Millisecond)
	mu.Lock()
	assert.Equal(t, []float64{2, 1.5}, rates)
	mu.Unlock()
	assert.Eventually(t, func() bool { return get("Rate") == 1.5 }, testenv.Wait, 5*time.Millisecond, "a write is replaced by the speed in effect")

	srv.Update(player.Status{State: player.StatePlaying, Speed: 1, CanChangeSpeed: false})
	assert.Equal(t, 1.0, get("MinimumRate"))
	assert.Equal(t, 1.0, get("MaximumRate"))
	assert.Error(t, setRate(1.5))
	assert.NoError(t, setRate(1))
}

// The write-back of a client's rate must not replace a speed the player
// reported while it was on its way.
func TestARateWriteBackNeverUndoesANewerSpeed(t *testing.T) {
	addr := testenv.PrivateBus(t)
	entered := make(chan struct{})
	var srv *Server
	srv, err := Start(context.Background(), connect(t, addr), Config{Player: &fakePlayer{}, SetRate: func(context.Context, float64) error {
		srv.setMu.Lock()
		close(entered)
		return nil
	}})
	require.NoError(t, err)
	obj := connect(t, addr).Object(BusName, path)
	get := func() any {
		v, err := obj.GetProperty(ifacePlayer + ".Rate")
		require.NoError(t, err)
		return v.Value()
	}
	srv.Update(player.Status{State: player.StatePlaying, Speed: 1.5, CanChangeSpeed: true})

	require.NoError(t, obj.SetProperty(ifacePlayer+".Rate", dbus.MakeVariant(1.25)))
	<-entered
	// Long enough for the write-back to read the speed it would restore.
	time.Sleep(50 * time.Millisecond)
	srv.mu.Lock()
	srv.rate = 2
	srv.mu.Unlock()
	srv.props.SetMust(ifacePlayer, "Rate", 2.0)
	srv.setMu.Unlock()

	for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		require.Equal(t, 2.0, get())
	}
}

func TestGenreSendsOneValuePerGenre(t *testing.T) {
	for _, tt := range []struct {
		field string
		want  any
	}{
		{"Rock; Pop", []string{"Rock", "Pop"}},
		{"R&B/Soul", []string{"R&B/Soul"}},
		{"Rock; rock ;Électro", []string{"Rock", "Électro"}},
		{" ; ", nil},
	} {
		v, ok := metadata(noTrack, &source.Track{Genre: tt.field}, 0, "")["xesam:genre"]
		if tt.want == nil {
			assert.False(t, ok, tt.field)
			continue
		}
		assert.Equal(t, tt.want, v.Value(), tt.field)
	}
}

// Metadata follows the playing track: a rating given or taken back, and
// nothing left over from the track before.
func TestMetadataIsOfThePlayingTrackOnly(t *testing.T) {
	addr := testenv.PrivateBus(t)
	srv, err := Start(context.Background(), connect(t, addr), Config{Player: &fakePlayer{}})
	require.NoError(t, err)
	obj := connect(t, addr).Object(BusName, path)
	s := testenv.NewSteps(t)
	read := func() map[string]any {
		v, err := obj.GetProperty(ifacePlayer + ".Metadata")
		require.NoError(s, err)
		out := map[string]any{}
		for k, v := range v.Value().(map[string]dbus.Variant) {
			out[k] = v.Value()
		}
		delete(out, "mpris:trackid")
		var all map[string]dbus.Variant
		require.NoError(s, obj.Call("org.freedesktop.DBus.Properties.GetAll", 0, ifacePlayer).Store(&all))
		assert.Len(s, all["Metadata"].Value(), len(out)+1, "GetAll agrees")
		return out
	}
	update := func(t source.Track) {
		srv.Update(player.Status{State: player.StatePlaying, Track: &t})
	}
	track := source.Track{Library: "lib", ID: "1", Title: "Dawn", Album: "Day"}

	s.Step("a rating given to the playing track shows")
	update(track)
	rated := track
	rated.Rating = 5
	update(rated)
	assert.Equal(s, map[string]any{"xesam:title": "Dawn", "xesam:album": "Day", "xesam:userRating": 1.0}, read())

	s.Step("a rating taken back goes")
	update(track)
	assert.Equal(s, map[string]any{"xesam:title": "Dawn", "xesam:album": "Day"}, read())

	s.Step("the next track brings none of the last one's fields")
	update(source.Track{Library: "lib", ID: "2", Title: "Dusk"})
	assert.Equal(s, map[string]any{"xesam:title": "Dusk"}, read())
}

// Commands reach the player in the order they came, and one that only waits
// for its track's stream doesn't hold up the next.
func TestCommandsApplyInOrder(t *testing.T) {
	addr := testenv.PrivateBus(t)
	s := testenv.NewSteps(t)
	release := make(chan struct{})
	fp := &fakePlayer{}
	fp.hold = func(ctx context.Context, call string) {
		if call != "next" {
			return
		}
		fp.mu.Lock()
		n := len(fp.calls)
		fp.mu.Unlock()
		if n == 0 {
			// A slow command: what follows it must still come after.
			time.Sleep(50 * time.Millisecond)
			return
		}
		player.Applied(ctx)
		<-release
	}
	_, err := Start(context.Background(), connect(t, addr), Config{Player: fp})
	require.NoError(t, err)
	obj := connect(t, addr).Object(BusName, path)
	call := func(m string) { require.NoError(s, obj.Call(ifacePlayer+"."+m, 0).Err) }
	calls := func() []string {
		fp.mu.Lock()
		defer fp.mu.Unlock()
		return slices.Clone(fp.calls)
	}

	s.Step("a slow command is applied before the one after it")
	call("Next")
	call("Pause")
	require.Eventually(s, func() bool { return len(calls()) == 2 }, testenv.Wait, time.Millisecond)
	assert.Equal(s, []string{"next", "pause"}, calls())

	s.Step("a command waiting for its stream lets the next one through")
	call("Next")
	call("Stop")
	require.Eventually(s, func() bool { return len(calls()) == 3 }, testenv.Wait, time.Millisecond)
	assert.Equal(s, []string{"next", "pause", "stop"}, calls())
	close(release)
}

func TestAStatusAfterTheBusIsGoneIsDropped(t *testing.T) {
	bus := connect(t, testenv.PrivateBus(t))
	srv, err := Start(context.Background(), bus, Config{Player: &fakePlayer{}})
	require.NoError(t, err)
	require.NoError(t, bus.Close())
	assert.NotPanics(t, func() { srv.Update(player.Status{State: player.StatePlaying, Position: 5}) })
}
