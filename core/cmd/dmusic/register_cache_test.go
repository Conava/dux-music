package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
