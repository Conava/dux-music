package cast

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return path
}

func TestFindHelper(t *testing.T) {
	onPath, home, empty := t.TempDir(), t.TempDir(), t.TempDir()
	inPath := script(t, onPath, "cast-helper", "exit 0")
	plugin := filepath.Join(home, ".local", "share", "dms", "cast", "bin")
	installed := script(t, plugin, "cast-helper", "exit 0")
	for _, tc := range []struct {
		name, path, home, off, want string
	}{
		{name: "on PATH", path: onPath, home: home, want: inPath},
		{name: "where the shell's plugin puts it", path: empty, home: home, want: installed},
		{name: "not installed", path: empty, home: empty},
		{name: "turned off", path: onPath, home: home, off: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.path)
			t.Setenv("HOME", tc.home)
			t.Setenv("DMUSIC_CAST", tc.off)
			assert.Equal(t, tc.want, New(Config{}).cfg.Find())
		})
	}
}

type refusingPlayer struct{ *fakePlayer }

func (refusingPlayer) SetRemote(context.Context, player.Remote, bool) error {
	return errors.New("nothing to cast")
}

func TestACastThatCannotStart(t *testing.T) {
	dir := t.TempDir()
	quits := script(t, dir, "quits", "exit 0")
	silent := script(t, dir, "silent", "exec cat >/dev/null")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name, device, helper string
		ctx                  context.Context
		refuse               bool
		want                 string
	}{
		{name: "no device", want: "device is required"},
		{name: "not installed", device: "tv1", helper: "none", want: ErrNotInstalled.Error()},
		{name: "the helper quits", device: "tv1", helper: quits, want: "exited before it answered"},
		{name: "given up on", device: "tv1", helper: silent, ctx: ended, want: context.Canceled.Error()},
		{name: "the player refuses", device: "tv1", refuse: true, want: "nothing to cast"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, pl, commands := newBridge(t, "3")
			switch tc.helper {
			case "":
			case "none":
				b.cfg.Find = func() string { return "" }
			default:
				b.cfg.Find = func() string { return tc.helper }
			}
			if tc.refuse {
				b.cfg.Player = refusingPlayer{pl}
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			assert.ErrorContains(t, b.Play(ctx, tc.device), tc.want)
			assert.False(t, b.Status().Casting)
			assert.Empty(t, cmdsOf(commands, "queue"))
		})
	}
}

// coverLibs has a cover for every track of one library.
type coverLibs struct{ fakeLibs }

type coverSource struct{ source.Source }

func (coverSource) Cover(_ context.Context, id string, _ int) (string, error) {
	if id == "broken" {
		return "", errors.New("no image")
	}
	return "/covers/" + id, nil
}

func (coverLibs) Get(id string) (source.Source, error) {
	if id == "loc" {
		return coverSource{}, nil
	}
	return nil, errors.New("no such library")
}

// The receiver gets covers where there are some, the volume within its range,
// repeat as it changes and the position while it plays.
func TestWhatARunningCastIsTold(t *testing.T) {
	s := testenv.NewSteps(t)
	b, pl, commands := newBridge(s.T, "3")
	b.cfg.Libraries = coverLibs{}
	pl.items = []player.Item{
		{UID: 7, Track: source.Track{Library: "loc", ID: "a", CoverID: "c1"}},
		{UID: 8, Track: source.Track{Library: "loc", ID: "b", CoverID: "broken"}},
		{UID: 9, Track: source.Track{Library: "gone", ID: "c", CoverID: "c3"}},
	}
	require.NoError(s, b.Play(context.Background(), "tv1"))
	following(s, pl)

	s.Step("covers")
	require.Eventually(s, func() bool { return len(cmdsOf(commands, "queue")) == 1 }, testenv.Wait, 10*time.Millisecond)
	items := cmdsOf(commands, "queue")[0]["items"].([]any)
	require.Len(s, items, 3)
	assert.Equal(s, "/covers/c1", items[0].(map[string]any)["art"])
	assert.NotContains(s, items[1], "art")
	assert.NotContains(s, items[2], "art")

	s.Step("the position moves on between the helper's reports")
	n, _ := pl.seen()
	require.Eventually(s, func() bool { u, _ := pl.seen(); return len(u) > len(n) }, testenv.Wait, 10*time.Millisecond)

	s.Step("volume and repeat")
	b.SetVolume(150)
	b.SetLoop(true)
	b.SetLoop(true)
	require.Eventually(s, func() bool { return len(cmdsOf(commands, "edit")) == 1 }, testenv.Wait, 10*time.Millisecond)
	assert.Equal(s, 1.0, cmdsOf(commands, "volume")[0]["level"])
	reps := cmdsOf(commands, "repeat")
	require.Len(s, reps, 1)
	assert.Equal(s, "show", reps[0]["repeat"])
}

// What is asked while the cast changes devices reaches the new one.
func TestASkipAndSeekWhileTheCastChangesDevices(t *testing.T) {
	b, pl, _ := newBridge(t, "9")
	p := &proc{out: make(chan []byte, 64), done: make(chan struct{})}
	b.mu.Lock()
	b.proc, b.ready, b.protocol = p, make(chan struct{}), 9
	close(b.ready)
	b.mu.Unlock()
	sent := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.sent) > 0 }
	state := func(device string) event {
		return event{Event: "state", Session: &session{Device: device, Phase: "casting", PlayerState: "PLAYING", Owner: &owner{ID: clientID}}}
	}
	require.NoError(t, b.Play(context.Background(), "chromecast:1"))
	require.Eventually(t, sent, testenv.Wait, time.Millisecond)
	b.onEvent(p, state("chromecast:1"))
	require.NoError(t, b.Play(context.Background(), "dlna:3"))
	queuedCommands(p)

	b.Load(pl.items, 1, 0, false)
	b.Seek(42)
	assert.Empty(t, queuedCommands(p), "nothing goes to the device being left")
	b.onEvent(p, event{Event: "state"})
	require.Eventually(t, sent, testenv.Wait, time.Millisecond)
	got := queuedCommands(p)
	require.Len(t, got, 1)
	assert.Equal(t, "queue", got[0]["cmd"])
	assert.Len(t, got[0]["items"], 1, "from the entry skipped to")
	b.onEvent(p, state("dlna:3"))
	got = queuedCommands(p)
	require.NotEmpty(t, got)
	assert.Equal(t, map[string]any{"cmd": "seek", "position": 42.0}, got[0])
}

// The helper's own diagnostics are read to the end, however many there are.
func TestAChattyHelperIsStillHeard(t *testing.T) {
	b, pl, _ := newBridge(t, "3")
	helper := script(t, t.TempDir(), "chatty", `i=0
while [ $i -lt 5000 ]; do echo "trace https://server/x?t=secret $i" >&2; i=$((i+1)); done
echo '{"event":"check","protocol":3}'
exec cat >/dev/null`)
	b.cfg.Find = func() string { return helper }
	require.NoError(t, b.Play(context.Background(), "tv1"))
	following := func() bool { pl.mu.Lock(); defer pl.mu.Unlock(); return pl.remote != nil }
	assert.True(t, following())
	require.NoError(t, b.StopCast(context.Background(), false))
}
