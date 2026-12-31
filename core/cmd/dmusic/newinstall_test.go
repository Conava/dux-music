package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/legacy"
)

// Only a first start gets the default rule: nothing of an earlier one is in
// the config folder, the library index or the player's state.
func TestNewInstall(t *testing.T) {
	const rule = `"kind": "played"`
	for _, tt := range []struct {
		name string
		// files are there before the start, by XDG base.
		files map[string]string
		asked bool
		seed  bool
	}{
		{name: "first start", seed: true},
		{name: "used before", files: map[string]string{"data/dmusic/library.db": ""}},
		{name: "moved from the old name", files: map[string]string{"data/dplayer/library.db": ""}}, // legacy name
		{name: "data folder deleted", files: map[string]string{"config/dmusic/settings.json": "{}"}},
		{name: "only the window's settings left", files: map[string]string{"config/dmusic/ui-settings.json": "{}"}},
		{name: "only player state left", files: map[string]string{"state/dmusic/player-state.json": "{}"}},
		{name: "unreadable cache.json", files: map[string]string{"config/dmusic/cache.json": `{"rules`}},
		{name: "cache.json without rules", files: map[string]string{"config/dmusic/cache.json": `{"limitBytes": 2e8}`}},
		{name: "a dev run asks for it", files: map[string]string{"data/dmusic/library.db": ""}, asked: true, seed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, base := range []string{"config", "data", "state", "cache"} {
				t.Setenv("XDG_"+map[string]string{"config": "CONFIG", "data": "DATA", "state": "STATE", "cache": "CACHE"}[base]+"_HOME", filepath.Join(root, base))
			}
			if tt.asked {
				t.Setenv("DMUSIC_NEW_INSTALL", "1")
			} else {
				t.Setenv("DMUSIC_NEW_INSTALL", "")
			}
			for name, content := range tt.files {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
			}
			require.NoError(t, legacy.MigrateDirs("dplayer", "dmusic", t.TempDir())) // legacy name
			config := filepath.Join(root, "config", "dmusic")
			require.NoError(t, os.MkdirAll(config, 0o700))

			seedNewInstall(config, filepath.Join(root, "data", "dmusic"), filepath.Join(root, "state", "dmusic"))

			got, err := os.ReadFile(filepath.Join(config, "cache.json"))
			was, had := tt.files["config/dmusic/cache.json"]
			switch {
			case tt.seed:
				require.NoError(t, err)
				assert.Contains(t, string(got), rule)
			case had:
				assert.Equal(t, was, string(got), "the file is left as it was")
			default:
				assert.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}
