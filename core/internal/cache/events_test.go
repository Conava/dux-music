package cache

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// published counts the events of each topic.
type published struct {
	mu sync.Mutex
	n  map[string]int
}

func (p *published) publish(topic string, _ any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n == nil {
		p.n = map[string]int{}
	}
	p.n[topic]++
}

func (p *published) count(topic string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n[topic]
}

// Every download and kept copy changes the cache, and each event has the app
// read its whole status. Progress is worked out only for a listener.
func TestEventsAreToldOnlyAsNeeded(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	var p published
	var listening bool
	e.c.cfg.Publish, e.c.cfg.HasSubscriber = p.publish, func(topic string) bool { return listening && topic == TopicState }

	s.Step("progress nobody listens to is not worked out")
	items := []transfer.Ref{{Library: e.lib, Kind: KindAlbum, ID: "A1"}}
	e.c.report(items, []source.Ref{{Library: e.lib, ID: "a"}}, false)
	assert.Zero(s, p.count(TopicState))
	listening = true
	e.c.report(items, nil, false)
	assert.Equal(s, 1, p.count(TopicState))

	s.Step("a hundred changes in a row are told a few times")
	assert.Equal(s, time.Second, e.c.status.Every)
	e.c.status.Every = 100 * time.Millisecond
	e.c.changed()
	assert.Eventually(s, func() bool { return p.count(Topic) == 1 }, testenv.Wait, time.Millisecond)
	for range 100 {
		e.c.changed()
	}
	assert.Eventually(s, func() bool { return p.count(Topic) >= 2 }, testenv.Wait, time.Millisecond, "one at once, one for the rest")
	time.Sleep(300 * time.Millisecond)
	// A loop the machine holds up past a window adds one, far from one each.
	assert.Less(s, p.count(Topic), 10)
}
