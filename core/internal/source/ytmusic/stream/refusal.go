package stream

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/link"
)

const (
	// refusalPeriod is how long a refused connection is left alone; a
	// Retry-After replaces it within the bounds.
	refusalPeriod = 15 * time.Minute
	refusalMin    = time.Minute
	refusalMax    = time.Hour
	// Meanwhile a track that is due may ask the player once per askEvery.
	askEvery = 10 * time.Second
)

// refused is the service turning this connection away, in its own words.
type refused struct {
	code   source.CodeError // source.ErrBotCheck or source.ErrTooManyRequests
	reason string
	after  time.Duration // what a 429 asked to wait, if it did
}

func (e *refused) Error() string { return e.reason }
func (e *refused) Unwrap() error { return e.code }

func tooManyRequests(resp *http.Response) error {
	after, _ := link.RetryAfter(resp.Header)
	return &refused{code: source.ErrTooManyRequests, reason: "HTTP error 429", after: after}
}

// refusal remembers that the service refuses this connection.
type refusal struct {
	mu  sync.Mutex
	now func() time.Time
	// err is why, nil when nothing is refused; until is when it is forgotten.
	err   error
	until time.Time
	// ask is when a due track may ask the player again.
	ask time.Time
}

// current is the refusal still in force, or nil.
func (f *refusal) current() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.currentLocked()
}

func (f *refusal) currentLocked() error {
	if f.err != nil && !f.now().Before(f.until) {
		f.err = nil
	}
	return f.err
}

// refusalTimes is how long err is remembered, and how long until the next
// ask.
func refusalTimes(err error) (period, ask time.Duration) {
	var said *refused
	if errors.As(err, &said) && said.after > 0 {
		return min(max(said.after, refusalMin), refusalMax), min(max(said.after, askEvery), refusalMin)
	}
	return refusalPeriod, askEvery
}

// begin starts a refusal for err, unless ctx has ended: the network is then
// another one than err came from.
func (f *refusal) begin(ctx context.Context, err error) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	period, ask := refusalTimes(err)
	now := f.now()
	f.err, f.until, f.ask = err, now.Add(period), now.Add(ask)
	return true
}

// mayAsk takes the turn of a due track to ask the player during a refusal.
func (f *refusal) mayAsk() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if now.Before(f.ask) {
		return false
	}
	f.ask = now.Add(askEvery)
	return true
}

// end forgets the refusal: the player answered with a stream, or the network
// changed.
func (f *refusal) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = nil
}

// remaining is how long downloads have to wait.
func (f *refusal) remaining() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.currentLocked() == nil {
		return 0
	}
	return max(f.until.Sub(f.now()), 0)
}

// StreamsWait is how long a download has to wait before it may ask again.
func (r *Resolver) StreamsWait() time.Duration {
	r.conn.Link.Check()
	return r.conn.refusal.remaining()
}
