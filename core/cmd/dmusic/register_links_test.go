package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/searches"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
)

func TestSearchFollowsThePrivacySwitchesAndDeleteLocalData(t *testing.T) {
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	d := &daemon{Deps: ipc.Deps{Bus: ipc.NewBus(), Settings: prefs}}
	d.Searches = searches.Open(filepath.Join(t.TempDir(), "searches.json"))
	s := searchDeps(d)
	assert.False(t, s.Online(), "a new installation that hasn't answered")
	_, err = prefs.Confirm()
	require.NoError(t, err)
	assert.True(t, s.Online())
	assert.True(t, s.Record())

	_, err = prefs.Set(map[string]any{"onlineSearch": false, "recordHistory": false})
	require.NoError(t, err)
	assert.False(t, s.Online())
	assert.False(t, s.Record())

	require.NoError(t, d.Searches.Add("one"))
	publishHistory(d)(history.Topic, map[string]any{"type": "cleared"})
	assert.Empty(t, d.Searches.List())
}
