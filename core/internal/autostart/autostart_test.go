package autostart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "autostart")
	e := Entry{Dir: dir, Exec: "/usr/bin/dmusic"}
	path := filepath.Join(dir, FileName)
	require.False(t, e.Present())

	require.NoError(t, e.Set(true))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "\nExec=\"/usr/bin/dmusic\" daemon\n", "the daemon starts, no window")
	assert.True(t, e.Present())

	other := filepath.Join(dir, "other.desktop")
	require.NoError(t, os.WriteFile(other, []byte("[Desktop Entry]\n"), 0o600))
	require.NoError(t, e.Set(false))
	assert.NoFileExists(t, path)
	assert.FileExists(t, other)
	require.NoError(t, e.Set(false), "nothing to remove")
}

func TestAnEntryWrittenBySomeoneElseStays(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	own := []byte("[Desktop Entry]\nExec=dmusic show\n")
	require.NoError(t, os.WriteFile(path, own, 0o600))
	e := Entry{Dir: dir, Exec: "/usr/bin/dmusic"}
	assert.False(t, e.Present())
	require.Error(t, e.Set(true))
	require.NoError(t, e.Set(false))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, own, data)
}

func TestExecQuoting(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/my apps/dmusic": `"/opt/my apps/dmusic"`,
		`/a"b$c`:              `"/a\\"b\\$c"`,
		"/100%/dmusic":        `"/100%%/dmusic"`,
	} {
		assert.Equal(t, want, quote(in), in)
	}
	require.Error(t, Entry{Dir: t.TempDir(), Exec: "/a\nExec=rm"}.Set(true))
}
