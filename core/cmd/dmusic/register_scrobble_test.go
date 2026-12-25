package main

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/source"
)

func TestOnlyHeartsOnTracksArePassedOn(t *testing.T) {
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
	assert.Equal(t, []string{"latrue", "lafalse"}, got)
}
