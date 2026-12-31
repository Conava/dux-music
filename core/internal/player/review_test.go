package player

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// castPlayer runs a player without mpv, playing on a fake remote.
func castPlayer(t *testing.T, cfg Config) (*Player, context.Context) {
	t.Helper()
	cfg.Binary = filepath.Join(t.TempDir(), "no-mpv")
	p := New(cfg)
	ctx := run(t, context.Background(), p)
	require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
	return p, ctx
}

// run runs the player's loop until the test ends. The player saves its state
// and stops mpv as it stops; that finishes before the test's temp dirs go and
// before a test restores the variables it changed.
func run(t *testing.T, ctx context.Context, p *Player) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return ctx
}

// Real mpv: mute set during a cast holds once playback is local again.
func TestMuteDuringACastHoldsAfterIt(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	res := pathResolver{"long": filepath.Join(dir, "long.wav")}
	writeWAV(t, res["long"], 30)
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	require.NoError(t, p.Play(ctx, tracks("long"), 0, Origin{}))
	require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
	require.NoError(t, p.SetMute(ctx, true))
	require.NoError(t, p.SetRemote(ctx, nil, true))
	var muted string
	require.NoError(t, p.do(ctx, func(ctx context.Context) error {
		data, err := p.cmd(ctx, "get_property_string", "mute")
		muted = string(data)
		return err
	}))
	assert.Equal(t, `"yes"`, muted)
}

// Real mpv: with nothing playing, mpv goes after IdleExit; the next play
// brings it back.
func TestIdleMPVStopsAndComesBack(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	// b still plays when its status is read, however late.
	res := pathResolver{"a": filepath.Join(dir, "a.wav"), "b": filepath.Join(dir, "b.wav")}
	writeWAV(t, res["a"], 0.3)
	writeWAV(t, res["b"], 30)
	opts := DefaultOptions()
	opts.IdleExit = 300 * time.Millisecond
	codes := make(chan string, 8)
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: opts,
		Publish: func(topic string, data any) {
			if topic == TopicError {
				codes <- data.(map[string]string)["code"]
			}
		}})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)

	running := func() bool {
		var up bool
		_ = p.do(ctx, func(context.Context) error { up = p.proc != nil; return nil })
		return up
	}
	assert.False(t, running(), "mpv starts with the first play")
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.Eventually(t, func() bool { return !running() }, testenv.Wait, 20*time.Millisecond, "idle mpv was kept")
	devices, err := p.AudioDevices(ctx)
	require.NoError(t, err)
	assert.JSONEq(t, `[]`, string(devices), "no sound server, no list")
	require.NoError(t, p.Play(ctx, tracks("b"), 0, Origin{}))
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePlaying, st.State)

	// Another output's environment only reaches a new mpv, which goes on there.
	proc := func() (pr *process) {
		_ = p.do(ctx, func(context.Context) error { pr = p.proc; return nil })
		return pr
	}
	first := proc()
	require.NoError(t, p.SetAudioOutput(ctx, "auto", nil))
	assert.Same(t, first, proc())
	require.NoError(t, p.SetAudioOutput(ctx, "auto", []string{"DMUSIC_TEST=1"}))
	assert.NotSame(t, first, proc())

	require.NoError(t, p.PauseDisconnected(ctx))
	st, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatePaused, st.State)
	assert.Equal(t, "b", st.Track.ID)
	assert.Equal(t, CodeOutputGone, <-codes)
}

// A shuffle over whole libraries goes on after a restart: the feed is
// rebuilt from the saved origin.
func TestRestoredFeedQueueKeepsGrowing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, writeState(path, savedState{Version: stateVersion, Feed: true,
		Queue: QueueState{Items: []Item{{UID: 1, Track: source.Track{Library: "l", ID: "a"}}}, Index: 0, Origin: Origin{Kind: "tracks"}}}))
	refeed := func(context.Context, Origin) (Feed, error) {
		return &fakeFeed{batches: [][]source.Track{tracks("b", "c")}}, nil
	}
	p, ctx := castPlayer(t, Config{StatePath: path, Refeed: refeed})
	require.NoError(t, p.Resume(ctx))
	require.Eventually(t, func() bool {
		q, _ := p.Queue(ctx)
		return len(q.Items) == 3
	}, testenv.Wait, 10*time.Millisecond)
}

// A new track reports its first position at once, never the old track's.
func TestPositionAtTrackStart(t *testing.T) {
	var got []Position
	p := New(Config{Publish: func(topic string, d any) {
		if topic == TopicPosition {
			got = append(got, d.(Position))
		}
	}})
	p.active, p.pos, p.lastPos = true, 200, 200
	// What the gapless handover leaves behind: a new track not loaded yet.
	p.pos, p.lastPos, p.loaded = 0, -1, false
	p.onProperty("time-pos", []byte("201.5"))
	assert.Empty(t, got, "a time-pos before file-loaded is the old track's")
	p.handle(message{Event: "file-loaded"})
	p.onProperty("time-pos", []byte("0.02"))
	require.Len(t, got, 1, "the first time-pos is reported, not the one a second in")
	assert.InDelta(t, 0.02, got[0].Position, 0.001)
	assert.True(t, got[0].Playing)
	assert.Equal(t, 1.0, got[0].Speed)
	assert.InDelta(t, time.Now().UnixMilli(), got[0].At, 1000)
}
