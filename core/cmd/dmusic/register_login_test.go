package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/autostart"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/settings"
)

func TestTheSettingFollowsTheEntryAtStart(t *testing.T) {
	for _, tc := range []struct {
		name          string
		setting, file bool
		want          bool
	}{{"both on", true, true, true}, {"entry removed by hand", true, false, false}, {"off stays off", false, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := settings.Open(t.TempDir())
			require.NoError(t, err)
			_, err = store.Set(map[string]any{"startAtLogin": tc.setting})
			require.NoError(t, err)
			entry := autostart.Entry{Dir: t.TempDir(), Exec: "/usr/bin/dmusic"}
			require.NoError(t, entry.Set(tc.file))
			followLoginEntry(&daemon{Deps: ipc.Deps{Settings: store}}, entry)
			assert.Equal(t, tc.want, store.Get().StartAtLogin)
			assert.Equal(t, tc.file, entry.Present())
		})
	}
}
