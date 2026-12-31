package autostart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "autostart")
	e := Entry{Dir: dir, Exec: "/usr/bin/dmusic"}
	path := filepath.Join(dir, FileName)
	require.NoFileExists(t, path)

	require.NoError(t, e.Set(true))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "\nExec=\"/usr/bin/dmusic\" daemon\n", "the daemon starts, no window")
	assert.FileExists(t, path)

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
	on, err := e.Refresh()
	require.NoError(t, err)
	assert.False(t, on, "not taken for ours")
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

func TestAnEntryAtStart(t *testing.T) {
	there := filepath.Join(t.TempDir(), "dmusic")
	require.NoError(t, os.WriteFile(there, nil, 0o700))
	gone := filepath.Join(t.TempDir(), "old")
	for _, tc := range []struct {
		name, exec, extra, want string
		on                      bool
	}{
		{"a present program stays", there, "", there, true},
		{"a gone program is replaced", gone, "X-Note=mine\n", "/new/dmusic", true},
		{"turned off by a desktop tool", gone, "Hidden=true\n", gone, false},
		{"turned off the GNOME way", there, "X-GNOME-Autostart-enabled=false\n", there, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, Entry{Dir: dir, Exec: tc.exec}.Set(true))
			path := filepath.Join(dir, FileName)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, append(data, tc.extra...), 0o600))

			on, err := Entry{Dir: dir, Exec: "/new/dmusic"}.Refresh()
			require.NoError(t, err)
			assert.Equal(t, tc.on, on)
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Contains(t, string(after), "\nExec=\""+tc.want+"\" daemon\n")
			assert.Contains(t, string(after), tc.extra, "edits stay")
		})
	}
}

func TestAnEntryUnderTheOldName(t *testing.T) {
	s := testenv.NewSteps(t)
	dir := t.TempDir()
	e := Entry{Dir: dir, Exec: "/bin/sh"}
	path, old := filepath.Join(dir, FileName), filepath.Join(dir, legacyFileName)
	plant := func() {
		require.NoError(s, e.Set(true))
		require.NoError(s, os.Rename(path, old))
	}

	s.Step("start at login stays on under the new name")
	plant()
	on, err := e.Refresh()
	require.NoError(s, err)
	assert.True(s, on)
	assert.FileExists(s, path)
	assert.NoFileExists(s, old)

	s.Step("turning it off removes the old entry")
	plant()
	require.NoError(s, e.Set(false))
	assert.NoFileExists(s, path)
	assert.NoFileExists(s, old)

	s.Step("two entries become one")
	plant()
	data, err := os.ReadFile(old)
	require.NoError(s, err)
	require.NoError(s, os.WriteFile(path, data, 0o600))
	on, err = e.Refresh()
	require.NoError(s, err)
	assert.True(s, on)
	assert.NoFileExists(s, old)

	s.Step("someone else's entry stays")
	require.NoError(s, os.WriteFile(old, []byte("[Desktop Entry]\nExec=dmusic show\n"), 0o600))
	require.NoError(s, e.Set(false))
	assert.FileExists(s, old)
}
