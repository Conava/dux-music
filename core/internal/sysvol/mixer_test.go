package sysvol

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheSystemVolumeThroughWpctl(t *testing.T) {
	s := testenv.NewSteps(t)
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	tool := func(name, body string) {
		require.NoError(s, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o700))
	}
	t.Setenv("PATH", bin)

	s.Step("without wpctl there is no mixer")
	assert.Nil(s, Find())

	s.Step("the volume is read and set")
	tool("wpctl", `echo "$@" >> `+calls+`
[ "$1" = get-volume ] && echo "Volume: 0.40 [MUTED]"`+"\nexit 0\n")
	tool("pw-dump", `printf '%s\n' '[`+defaultSink+`]'
exec /bin/sleep 60`+"\n")
	m := Find()
	require.NotNil(s, m)
	ctx := context.Background()
	volume, muted, err := m.Get(ctx)
	require.NoError(s, err)
	assert.Equal(s, 40.0, volume)
	assert.True(s, muted)
	require.NoError(s, m.SetVolume(ctx, 55))
	require.NoError(s, m.SetMute(ctx, true))
	require.NoError(s, m.SetMute(ctx, false))
	got, err := os.ReadFile(calls)
	require.NoError(s, err)
	assert.Equal(s, []string{
		"get-volume " + sink,
		"set-volume " + sink + " 0.550",
		"set-mute " + sink + " 1",
		"set-mute " + sink + " 0",
	}, strings.Split(strings.TrimSpace(string(got)), "\n"))

	s.Step("a change of the default output is reported until the watch ends")
	watching, stop := context.WithCancel(ctx)
	changed, done := make(chan struct{}, 8), make(chan struct{})
	go func() {
		m.Watch(watching, func() { changed <- struct{}{} })
		close(done)
	}()
	<-changed
	stop()
	<-done

	s.Step("a failing wpctl says why")
	tool("wpctl", "echo 'no such sink' >&2; exit 1\n")
	_, _, err = m.Get(ctx)
	assert.EqualError(s, err, "wpctl get-volume: no such sink")
	tool("wpctl", "exit 3\n")
	assert.ErrorContains(s, m.SetVolume(ctx, 1), "exit status 3")
}
