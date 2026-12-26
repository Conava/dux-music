package holdoff

import (
	"context"
	"sync"
	"time"
)

// Pause is the least time between two downloads from one service, so that a
// long queue doesn't look like a bot to it.
const Pause = 4 * time.Second

// Pacer spaces out the downloads from one library. Every one counts, whatever
// came of it. It is safe for concurrent use: the queues that share it take
// turns.
type Pacer struct {
	mu   sync.Mutex
	next time.Time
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

// Done notes that a download asked the service; every is the pause it starts.
func (p *Pacer) Done(every time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if next := time.Now().Add(every); next.After(p.next) {
		p.next = next
	}
}
