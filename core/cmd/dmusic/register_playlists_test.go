package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
)

// A second run with --yes finishes what the first one left, and nothing else.
func TestOnlyAWaitingImportOfTheSameFileIsFinished(t *testing.T) {
	running := errors.New(playlists.ErrImportRunning.Error())
	waiting := playlists.ImportState{State: playlists.ImportCheck, File: "/a/Playlist1.json"}
	for name, tt := range map[string]struct {
		err  error
		path string
		want bool
	}{
		"the same file":                 {running, "/a/Playlist1.json", true},
		"another file of the same name": {running, "/b/Playlist1.json", false},
		"a file that can't be read":     {errors.New("no such file or directory"), "/a/Playlist1.json", false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, leftBehind(tt.err, waiting, tt.path))
		})
	}
}
