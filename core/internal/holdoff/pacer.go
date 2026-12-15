package holdoff

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Conava/dux-player/core/internal/source"
)

// Pause is the least time between two downloads from one service, so that a
// long queue doesn't look like a bot to it.
const Pause = 4 * time.Second

// maxStretch is how many times longer the pause gets at most while the service
// keeps answering with tracks that have to wait for their turn.
const maxStretch = 4

// Pacer spaces out the downloads from one library. Every one counts, whatever
// came of it. It is safe for concurrent use: the queues that share it take
// turns.
type Pacer struct {
	mu      sync.Mutex
	next    time.Time
	stretch time.Duration
}

// Wait returns when the caller may ask the service; the next one may not
// before every has passed.
func (p *Pacer) Wait(ctx context.Context, every time.Duration) error {
	for {
		p.mu.Lock()
		now := time.Now()
		d := p.next.Sub(now)
		if d <= 0 {
			p.next = now.Add(every)
			p.mu.Unlock()
			return ctx.Err()
		}
		p.mu.Unlock()
		t := time.NewTimer(d)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

// In is how long the turn of the next caller is away.
func (p *Pacer) In() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(0, time.Until(p.next))
}

// Done notes that a download asked the service and ended with err; every is the
// pause it starts.
func (p *Pacer) Done(every time.Duration, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, held := source.HeldFor(err); held && errors.Is(err, source.ErrAgeRestricted) {
		p.stretch = min(max(2*p.stretch, 1), maxStretch)
	} else {
		p.stretch = 1
	}
	if next := time.Now().Add(every * p.stretch); next.After(p.next) {
		p.next = next
	}
}
