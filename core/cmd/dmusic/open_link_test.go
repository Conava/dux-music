package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOpenReadsAWebLinkAndWhatToDoWithIt(t *testing.T) {
	const link = "https://youtu.be/dQw4w9WgXcQ"
	for _, tt := range []struct {
		args          []string
		play, queue   bool
		action, fails string
	}{
		{args: []string{link}, action: "open"},
		{args: []string{link}, play: true, action: "play"},
		{args: []string{link}, queue: true, action: "queue"},
		{args: []string{"HTTP://youtube.com/watch?v=dQw4w9WgXcQ"}, action: "open"},
		{args: []string{"/music/a.flac"}},
		{args: []string{"file:///music/a.flac"}},
		{args: nil},
		{args: []string{link}, play: true, queue: true, fails: "not both"},
		{args: []string{link, link}, fails: "one link"},
		{args: []string{"/music/a.flac"}, queue: true, fails: "need a link"},
	} {
		action, err := linkAction(tt.args, tt.play, tt.queue)
		if tt.fails != "" {
			assert.ErrorContains(t, err, tt.fails, tt.args)
			continue
		}
		assert.NoError(t, err, tt.args)
		assert.Equal(t, tt.action, action, tt.args)
	}
}
