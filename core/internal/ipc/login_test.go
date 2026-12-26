package ipc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestThePortalQuestionDoesNotHoldPlayback(t *testing.T) {
	var o order
	o.enter("settings.set", map[string]any{"startAtLogin": true}, false)
	for _, method := range []string{"player.pause", "player.play", "settings.get"} {
		wait, release := o.enter(method, nil, false)
		assert.Empty(t, wait, method)
		release()
	}
	wait, _ := o.enter("settings.set", map[string]any{"startAtLogin": false}, false)
	assert.Len(t, wait, 1, "two answers keep their order")
}
