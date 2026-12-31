package window

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAWindowFromItsTreeToItsEnd(t *testing.T) {
	s := testenv.NewSteps(t)
	tree := t.TempDir()
	t.Setenv("DMUSIC_SHELL_DIR", "")
	exited := make(chan struct{}, 1)
	logPath := filepath.Join(t.TempDir(), "ui.log")
	l := New(Config{LogPath: logPath, OnExit: func() { exited <- struct{}{} }, Command: func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sleep", "30")
	}})

	s.Step("only a whole UI tree is taken")
	_, _, err := l.ResolveDir("")
	assert.ErrorContains(s, err, "no embedded UI")
	_, err = l.Start(tree)
	assert.ErrorContains(s, err, "has no shell.qml")
	require.NoError(s, os.WriteFile(filepath.Join(tree, "shell.qml"), nil, 0o600))
	_, err = l.Start(tree)
	assert.ErrorContains(s, err, "no dux-qml-common")
	require.NoError(s, os.MkdirAll(filepath.Join(tree, "DCommon", "Widgets"), 0o700))
	require.NoError(s, os.WriteFile(filepath.Join(tree, "DCommon", "Widgets", "DIcon.qml"), nil, 0o600))

	s.Step("a log past its limit moves aside at the start")
	require.NoError(s, os.WriteFile(logPath, nil, 0o600))
	require.NoError(s, os.Truncate(logPath, maxLog+1))
	t.Setenv("DMUSIC_SHELL_DIR", tree)
	started, err := l.Start("")
	require.NoError(s, err)
	assert.True(s, started)
	assert.True(s, l.Running())
	assert.Equal(s, tree, l.Dir())
	assert.FileExists(s, logPath)
	l.SetMini(true)
	assert.True(s, l.Mini())

	s.Step("stopping ends it and forgets which window it showed")
	l.Stop()
	<-exited
	assert.False(s, l.Running())
	assert.False(s, l.Mini())
}
