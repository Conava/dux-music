package stream

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
)

// Conn is this machine's connection to the service and how the service treats
// it. It outlives the Resolvers that use it, so saving a library again, which
// builds a new one, forgets no refusal.
type Conn struct {
	Link    *link.Link
	refusal refusal
	now     func() time.Time

	mu sync.Mutex
	// network ends when the network changes, and the URLs and visitor
	// sessions made on it with it: they work only from its address.
	network context.Context
	leave   context.CancelCauseFunc
}

var errLeft = errors.New("the network changed")

// NewConn returns the connection that l carries.
func NewConn(l *link.Link) *Conn {
	c := &Conn{Link: l, now: time.Now}
	c.refusal.now = func() time.Time { return c.now() }
	c.network, c.leave = context.WithCancelCause(context.Background())
	l.HoldOn429()
	// The InnerTube calls that only read.
	l.ResendPosts("/youtubei/v1/browse", "/youtubei/v1/search", "/youtubei/v1/next", "/youtubei/v1/player", "/youtubei/v1/account/account_menu")
	l.OnChange(c.moved)
	return c
}

// moved starts over on a new network. What runs on the old one is cut off
// first, so that it can't bring a refusal back.
func (c *Conn) moved() {
	c.mu.Lock()
	leave := c.leave
	c.network, c.leave = context.WithCancelCause(context.Background())
	c.mu.Unlock()
	leave(errLeft)
	c.refusal.end()
}

func (c *Conn) current() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.network
}
