package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-player/core/internal/source"
)

// Only a track's heart or rating reaches the tag writer; the reset sent when
// Sync favorites switches has no item and must not crash the listener. A
// sync's batch comes from a server library, whose tags are never written.
func TestTrackMarkIgnoresEventsWithoutATrack(t *testing.T) {
	for name, tt := range map[string]struct {
		event                any
		ok, favorite, rating bool
	}{
		"heart":          {map[string]any{"library": "l", "kind": "track", "id": "t", "favorite": true}, true, true, false},
		"rating":         {map[string]any{"library": "l", "kind": "track", "id": "t", "rating": 4}, true, false, true},
		"album":          {map[string]any{"library": "l", "kind": "album", "id": "a", "favorite": true}, false, false, false},
		"a sync's batch": {map[string]any{"library": "l", "kind": "track", "ids": []string{"t"}, "favorite": true}, false, false, false},
		"reset":          {map[string]any{"library": "l", "reset": true}, false, false, false},
		"track, no id":   {map[string]any{"library": "l", "kind": "track", "favorite": true}, false, false, false},
		"another shape":  {"marks", false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			var ref source.Ref
			var fav, rating, ok bool
			assert.NotPanics(t, func() { ref, fav, rating, ok = trackMark(tt.event) })
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.favorite, fav)
			assert.Equal(t, tt.rating, rating)
			if tt.ok {
				assert.Equal(t, source.Ref{Library: "l", ID: "t"}, ref)
			}
		})
	}
}
