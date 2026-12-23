package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/source"
)

// A heart resyncs the cache's favorites rule (lib set); a reset when Sync
// favorites switches also reruns the library's save rules (reset).
func TestFavoritesChangeTriggersTheRunners(t *testing.T) {
	for name, tt := range map[string]struct {
		event any
		lib   string
		reset bool
	}{
		"heart":          {map[string]any{"library": "srv", "kind": "track", "id": "t", "favorite": true}, "srv", false},
		"a sync's batch": {map[string]any{"library": "srv", "kind": "track", "ids": []string{"t", "u"}, "favorite": false}, "srv", false},
		"reset":          {map[string]any{"library": "srv", "reset": true}, "srv", true},
		"rating":         {map[string]any{"library": "srv", "kind": "track", "id": "t", "rating": 3}, "", false},
		"no library":     {map[string]any{"reset": true}, "", false},
		"another shape":  {"marks", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			lib, reset := favoritesChange(tt.event)
			assert.Equal(t, tt.lib, lib)
			assert.Equal(t, tt.reset, reset)
		})
	}
}

// The cache takes an empty answer as an empty list and deletes copies for it,
// so a service that isn't there must answer with an error.
func TestTheCacheHearsOfAMissingServiceAsAnError(t *testing.T) {
	lists, plays := localPlaylists.Swap(nil), historyStore.Swap(nil)
	t.Cleanup(func() {
		localPlaylists.Store(lists)
		historyStore.Store(plays)
	})
	_, err := localPlaylistTracks(context.Background(), "mix")
	assert.Error(t, err, "local playlists")
	_, err = mostPlayedTracks(context.Background())
	assert.Error(t, err, "play history")
}

// The history tells of a counted play with its track, and of new server counts
// with the library alone.
func TestAHistoryEventNamesItsLibrary(t *testing.T) {
	for name, tt := range map[string]struct {
		event any
		want  string
	}{
		"a play":        {map[string]any{"type": "played", "track": source.Track{Library: "srv", ID: "t"}}, "srv"},
		"server counts": {map[string]any{"type": "counts", "library": "srv"}, "srv"},
		"cleared":       {map[string]any{"type": "cleared"}, ""},
		"another shape": {"history", ""},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tt.want, countedIn(tt.event)) })
	}
}
