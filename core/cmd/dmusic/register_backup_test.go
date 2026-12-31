package main

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
)

func TestWhatARestoreFromTheCLITakes(t *testing.T) {
	info := backup.Info{Parts: []backup.Part{
		{ID: "settings", Count: 2, Current: 2},
		{ID: "playlists", Count: 0, Current: 4, Addable: true},
		{ID: "history", Count: 9, Current: 1, Addable: true},
		{ID: "rules", Count: 0, Current: 0},
		{ID: "scrobbles", Count: 3, Current: 1, Addable: true},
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
		{name: "unsent scrobbles only when named", only: []string{"scrobbles"}, add: true, want: map[string]string{"scrobbles": "add"}},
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

func TestARestoreThatDidNotRunIsNoSuccess(t *testing.T) {
	for name, c := range map[string]struct {
		result *backup.Result
		ok     bool
	}{
		"applied":        {&backup.Result{At: 100}, true},
		"failed":         {&backup.Result{At: 100, Error: "no"}, false},
		"an older one":   {&backup.Result{At: 99}, false},
		"none was noted": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.ok, restoreOutcome(c.result, 100) == nil)
		})
	}
}

func TestAHangingBackupDoesNotHoldUpQuitting(t *testing.T) {
	changed, started, hang := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	defer close(hang)
	stop := backUpOn(context.Background(), changed, func(context.Context) {
		close(started)
		<-hang
	})
	changed <- struct{}{}
	<-started
	begun := time.Now()
	stop()
	assert.Less(t, time.Since(begun), 2*stopWait)
}
