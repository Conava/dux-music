package window

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/qtruntime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A log that passes its limit while the UI runs moves to .1 and the new
// output starts a fresh file.
func TestRotatingLogRotatesWhileRunning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.log")
	l, err := newRotatingLog(path, 10)
	require.NoError(t, err)
	defer l.Close()

	for _, s := range []string{"123456", "789012", "tail"} {
		_, err := l.Write([]byte(s))
		require.NoError(t, err)
	}

	cur, err := os.ReadFile(path)
	require.NoError(t, err)
	old, err := os.ReadFile(path + ".1")
	require.NoError(t, err)
	assert.Equal(t, "789012tail", string(cur))
	assert.Equal(t, "123456", string(old))
}

// The UI starts through the daemon's own binary (the qs subcommand), never a
// bare qs on PATH.
func TestStartRunsTheUIThroughTheQtRuntimeCommand(t *testing.T) {
	tree := t.TempDir()
	for _, f := range []string{"shell.qml", "DCommon/Widgets/DIcon.qml"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(tree, f)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(tree, f), nil, 0o644))
	}
	l := New(Config{LogPath: filepath.Join(t.TempDir(), "ui.log")})

	started, err := l.Start(tree)

	assert.False(t, started)
	assert.ErrorIs(t, err, qtruntime.ErrTestReexec)
}

// A Start while the UI closes opens it again once it has ended.
func TestStartWhileTheUIClosesOpensItAgain(t *testing.T) {
	start := func(l *Launcher, tree string) { _, _ = l.Start(tree) }
	for _, tc := range []struct {
		name   string
		before func(l *Launcher, tree string)
		exit   string
		reopen bool
	}{
		{name: "normal close", before: func(l *Launcher, _ string) { l.Closing() }},
		{name: "show on an open window", before: start},
		{name: "asked for while closing", before: func(l *Launcher, tree string) { l.Closing(); start(l, tree); start(l, tree) }, reopen: true},
		{name: "asked for before it closes", before: func(l *Launcher, tree string) { start(l, tree); l.Closing() }},
		{name: "crash", before: func(l *Launcher, tree string) { l.Closing(); start(l, tree) }, exit: "1"},
		{name: "daemon quits after the wish", before: func(l *Launcher, tree string) { l.Closing(); start(l, tree); l.NoReopen() }},
		{name: "daemon quits before the wish", before: func(l *Launcher, tree string) { l.NoReopen(); l.Closing(); start(l, tree) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := t.TempDir()
			for _, f := range []string{"shell.qml", "DCommon/Widgets/DIcon.qml"} {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(tree, f)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(tree, f), nil, 0o644))
			}
			exited := make(chan struct{}, 2)
			l := New(Config{LogPath: filepath.Join(t.TempDir(), "ui.log"), OnExit: func() { exited <- struct{}{} }})
			// Each UI runs until its gate file appears and exits with the status in it.
			gates := make(chan string, 2)
			l.command = func(ctx context.Context, _ ...string) *exec.Cmd {
				gate := filepath.Join(t.TempDir(), "gate")
				gates <- gate
				return exec.CommandContext(ctx, "sh", "-c", `while [ ! -s "$0" ]; do sleep 0.01; done; exit "$(cat "$0")"`, gate)
			}
			end := func(gate, status string) { require.NoError(t, os.WriteFile(gate, []byte(status), 0o600)) }

			start(l, tree)
			first := <-gates
			tc.before(l, tree)
			end(first, cmp.Or(tc.exit, "0"))

			select {
			case second := <-gates:
				assert.True(t, tc.reopen, "started again")
				// It was opened once: closing the new one ends it for good.
				l.Closing()
				end(second, "0")
				<-exited
				assert.Empty(t, gates)
			case <-exited:
				assert.False(t, tc.reopen, "not started again")
			case <-time.After(10 * time.Second):
				t.Fatal("the UI didn't end")
			}
		})
	}
}
