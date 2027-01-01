package mpris

import (
	"context"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestPositionReadsAndStartOfASong(t *testing.T) {
	addr := testenv.PrivateBus(t)
	srv, err := Start(context.Background(), connect(t, addr), Config{Player: &fakePlayer{}})
	require.NoError(t, err)
	client := connect(t, addr)
	obj := client.Object(BusName, path)
	require.NoError(t, client.AddMatchSignal(dbus.WithMatchInterface(ifacePlayer), dbus.WithMatchMember("Seeked")))
	signals := make(chan *dbus.Signal, 10)
	client.Signal(signals)
	s := testenv.NewSteps(t)
	read := func() float64 {
		v, err := obj.GetProperty(ifacePlayer + ".Position")
		require.NoError(s, err)
		var all map[string]dbus.Variant
		require.NoError(s, obj.Call("org.freedesktop.DBus.Properties.GetAll", 0, ifacePlayer).Store(&all))
		assert.InDelta(s, float64(v.Value().(int64))/1e6, float64(all["Position"].Value().(int64))/1e6, 0.1, "GetAll agrees")
		return float64(v.Value().(int64)) / 1e6
	}
	track := &source.Track{Library: "lib", ID: "1", Duration: 200}
	st := player.Status{State: player.StatePlaying, Loading: true, Track: track, Duration: 200}

	s.Step("a loading song stands still")
	srv.Update(st)
	time.Sleep(500 * time.Millisecond)
	assert.Zero(s, read())

	s.Step("its late start is announced")
	started := time.Now()
	st.Loading, st.At = false, started.UnixMilli()
	srv.Update(st)
	select {
	case sig := <-signals:
		assert.InDelta(s, time.Since(started).Seconds(), float64(sig.Body[0].(int64))/1e6, 0.1)
	case <-time.After(testenv.Wait):
		s.Fatal("no Seeked signal")
	}

	s.Step("a read gives the position at that moment")
	at := time.Now().Add(-800 * time.Millisecond)
	st.Position, st.At = 10, at.UnixMilli()
	srv.Update(st)
	assert.InDelta(s, 10+time.Since(at).Seconds(), read(), 0.1)
	time.Sleep(300 * time.Millisecond)
	assert.InDelta(s, 10+time.Since(at).Seconds(), read(), 0.1)

	s.Step("a paused song stands still")
	st.State, st.Position, st.At = player.StatePaused, 20, 0
	srv.Update(st)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(s, 20.0, read())
}

// Each step comes a second after the one before, unless it says otherwise.
func TestSeekedTellsClientsWhatTheyCannotCount(t *testing.T) {
	type step struct {
		after time.Duration
		// A status when state is set, else a position event.
		state  player.State
		pos    float64
		stands bool
		seeked bool
	}
	playing := step{state: player.StatePlaying, pos: 10}
	loading := step{state: player.StatePlaying, stands: true}
	for _, tt := range []struct {
		name    string
		rate    float64
		casting bool
		steps   []step
	}{
		{"steady playback", 1, false, []step{playing, {pos: 11}, {pos: 12}}},
		{"steady playback at 2x", 2, false, []step{playing, {pos: 12}, {pos: 14}}},
		{"5 s off at 1.5x", 1.5, false, []step{playing, {pos: 16.5, seeked: true}}},
		{"jitter", 1, false, []step{playing, {pos: 11.1}, {pos: 11.9}}},
		{"small delays add up", 1, false, []step{playing, {pos: 10.85}, {pos: 11.75}, {pos: 12.6, seeked: true}, {pos: 13.6}}},
		{"a song that starts late", 1, false, []step{loading, loading, {pos: 0.05, seeked: true}, {pos: 1.05}}},
		{"a song that starts at once", 1, false, []step{loading, {after: 100 * time.Millisecond, pos: 0}}},
		{"a seek while playing", 1, false, []step{playing, {state: player.StatePlaying, pos: 50, stands: true, seeked: true}, {after: 200 * time.Millisecond, pos: 50.2}}},
		{"a restart from pause", 1, false, []step{{state: player.StatePaused, pos: 50, stands: true}, {state: player.StatePlaying, stands: true, seeked: true}}},
		{"a seek while paused", 1, false, []step{{state: player.StatePaused, pos: 10, stands: true}, {state: player.StatePaused, pos: 11, stands: true, seeked: true}}},
		{"pause and resume", 1, false, []step{playing, {state: player.StatePaused, pos: 10.8, stands: true}, {state: player.StatePlaying, pos: 10.8, stands: true}, {after: time.Millisecond, pos: 10.8}}},
		{"a stall", 1, false, []step{playing, {after: 4 * time.Second, state: player.StatePlaying, pos: 10, stands: true}, {pos: 11, seeked: true}}},
		{"a receiver's rough reports", 1, true, []step{playing, {pos: 12}, {pos: 11}, {state: player.StatePlaying, pos: 11}, {pos: 13}}},
		{"a receiver that is far off", 1, true, []step{playing, {pos: 14, seeked: true}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{trackID: noTrack, rate: 1}
			track := &source.Track{Library: "lib", ID: "1"}
			for i, st := range tt.steps {
				after := st.after
				if after == 0 && i > 0 {
					after = time.Second
				}
				s.player.at, s.client.at = s.player.at.Add(-after), s.client.at.Add(-after)
				at := time.Now().UnixMilli()
				if st.stands || tt.casting {
					at = 0
				}
				var seeked bool
				if st.state != "" {
					_, _, _, seeked = s.take(player.Status{State: st.state, Position: st.pos, At: at, Speed: tt.rate, Casting: tt.casting, Track: track, Duration: 200})
				} else {
					_, seeked = s.takePosition(player.Position{Position: st.pos, Playing: true, Speed: tt.rate, At: at})
				}
				assert.Equal(t, st.seeked, seeked, "step %d", i+1)
			}
		})
	}
}

// A receiver takes a while to start a song and reports nothing until it has.
func TestAReceiverThatHasNotStartedStandsStill(t *testing.T) {
	s := &Server{trackID: noTrack, rate: 1}
	s.take(player.Status{State: player.StatePlaying, Casting: true, Track: &source.Track{Library: "lib", ID: "1"}, Duration: 200})
	s.player.at = s.player.at.Add(-3 * time.Second)
	assert.Zero(t, s.position())
}

// What the player's real order of events leaves behind a resume: a position
// while PlaybackStatus is still Paused, an undated status, then a time-pos.
func TestPositionMovesAfterAResume(t *testing.T) {
	s := &Server{trackID: noTrack, rate: 1}
	st := player.Status{State: player.StatePaused, Position: 10, Track: &source.Track{Library: "lib", ID: "1"}, Duration: 200}
	s.take(st)
	s.takePosition(player.Position{Position: 10, Playing: true, At: time.Now().UnixMilli()})
	st.State = player.StatePlaying
	s.take(st)
	s.takePosition(player.Position{Position: 10.1, Playing: true, At: time.Now().UnixMilli()})
	s.player.at = s.player.at.Add(-time.Second)
	assert.InDelta(t, 11.1, s.position(), 0.1)
}

// Reads run on from the last report only as far as the song can have got.
func TestPositionReadsHaveBounds(t *testing.T) {
	for _, tt := range []struct {
		name    string
		casting bool
		loading bool
		pos     float64
		want    float64
	}{
		{"a stalled song", false, false, 10, 12},
		{"the end of a cast song", true, false, 199, 200},
		{"a song longer than its tags say", false, false, 203, 203},
		{"a receiver while the stream is looked up", true, true, 30, 30},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{trackID: noTrack, rate: 1}
			var at int64
			if !tt.casting {
				at = time.Now().UnixMilli()
			}
			s.take(player.Status{State: player.StatePlaying, Position: tt.pos, At: at, Casting: tt.casting, Loading: tt.loading,
				Track: &source.Track{Library: "lib", ID: "1"}, Duration: 200})
			s.player.at = s.player.at.Add(-10 * time.Second)
			assert.InDelta(t, tt.want, s.position(), 0.01)
		})
	}
}
