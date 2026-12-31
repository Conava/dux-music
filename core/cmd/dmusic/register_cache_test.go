package main

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// What the daemon's listeners take from an event: which library to resync, which
// track's tags to write, which heart to hand on.
func TestWhatListenersTakeFromEvents(t *testing.T) {
	s := testenv.NewSteps(t)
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
		s.Run(name, func(s *testing.T) {
			lib, reset := favoritesChange(tt.event)
			assert.Equal(s, tt.lib, lib)
			assert.Equal(s, tt.reset, reset)
		})
	}

	s.Step("a history event names its library")
	{
		for name, tt := range map[string]struct {
			event any
			want  string
		}{
			"a play":        {map[string]any{"type": "played", "track": source.Track{Library: "srv", ID: "t"}}, "srv"},
			"server counts": {map[string]any{"type": "counts", "library": "srv"}, "srv"},
			"cleared":       {map[string]any{"type": "cleared"}, ""},
			"another shape": {"history", ""},
		} {
			s.Run(name, func(s *testing.T) { assert.Equal(s, tt.want, countedIn(tt.event)) })
		}
	}

	s.Step("only a track's heart or rating reaches the tag writer")
	{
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
			s.Run(name, func(s *testing.T) {
				var ref source.Ref
				var fav, rating, ok bool
				assert.NotPanics(s, func() { ref, fav, rating, ok = trackMark(tt.event) })
				assert.Equal(s, tt.ok, ok)
				assert.Equal(s, tt.favorite, fav)
				assert.Equal(s, tt.rating, rating)
				if tt.ok {
					assert.Equal(s, source.Ref{Library: "l", ID: "t"}, ref)
				}
			})
		}
	}

	s.Step("only hearts on tracks reach the scrobble accounts")
	{
		bus := ipc.NewBus()
		var got []string
		drain := heartReactions(bus, func(lib, id string, loved bool) { got = append(got, fmt.Sprint(lib, id, loved)) })
		yes, no, stars := true, false, 4
		for _, r := range []any{
			ipc.Reaction{Library: "l", Kind: source.ItemTrack, ID: "a", Favorite: &yes},
			ipc.Reaction{Library: "l", Kind: source.ItemArtist, ID: "x", Favorite: &yes},
			ipc.Reaction{Library: "l", Kind: source.ItemTrack, ID: "a", Rating: &stars},
			ipc.PlaylistChange{Added: true},
			ipc.Reaction{Library: "l", Kind: source.ItemTrack, ID: "a", Favorite: &no},
		} {
			bus.Publish(ipc.TopicReaction, r)
		}
		drain()
		assert.Equal(s, []string{"latrue", "lafalse"}, got)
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
