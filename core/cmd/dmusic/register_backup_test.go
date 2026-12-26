package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/backup"
)

func TestWhatARestoreFromTheCLITakes(t *testing.T) {
	info := backup.Info{Parts: []backup.Part{
		{ID: "settings", Count: 2, Current: 2},
		{ID: "playlists", Count: 0, Current: 4, Addable: true},
		{ID: "history", Count: 9, Current: 1, Addable: true},
		{ID: "rules", Count: 0, Current: 0},
	}}
	for _, c := range []struct {
		name string
		only []string
		add  bool
		want map[string]string
		err  string
	}{
		{name: "everything but what would only remove", want: map[string]string{"settings": "replace", "history": "replace", "rules": "replace"}},
		{name: "adding takes what can be added", add: true, want: map[string]string{"history": "add"}},
		{name: "a named part even when empty", only: []string{"playlists"}, want: map[string]string{"playlists": "replace"}},
		{name: "a part the file lacks", only: []string{"lyrics"}, err: `the backup holds no "lyrics"`},
		{name: "adding what can only be replaced", only: []string{"settings"}, add: true, err: "settings can only be replaced"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := restoreModes(info, c.only, c.add)
			if c.err != "" {
				require.EqualError(t, err, c.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}
