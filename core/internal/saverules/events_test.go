package saverules

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

func TestTheRunnerSaysOnlyWhatIsHeardAndStillTrue(t *testing.T) {
	e := setup(t)
	e.r.progress() // a cancel may report its progress after its run has ended
	assert.Empty(t, e.events)
	var listening bool
	e.r.cfg.HasSubscriber = func(topic string) bool { return listening && topic == TopicState }
	items := []transfer.Ref{{Library: e.lib, Kind: KindAlbum, ID: "A1"}}
	told := func() int {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(e.states)
	}

	e.r.report(items, []source.Ref{{Library: e.lib, ID: "a"}}, false)
	assert.Zero(t, told())

	listening = true
	e.r.report(items, nil, false)
	assert.Equal(t, 1, told())
}
