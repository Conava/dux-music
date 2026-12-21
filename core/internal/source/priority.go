package source

import "context"

// Priority orders requests that wait for a service's rate limit. Background
// is the default; a request the user is waiting for goes ahead of it, and one
// that only warms a cache goes behind.
type Priority int

const (
	// PriorityBackground is shelves, syncs and anything nobody waits for.
	PriorityBackground Priority = iota
	// PriorityForeground is a page the user opened.
	PriorityForeground
	// PriorityPrefetch is a guess at the next page, served only when nothing else waits.
	PriorityPrefetch
)

type priorityKey struct{}

// WithPriority marks the requests made under ctx.
func WithPriority(ctx context.Context, p Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, p)
}

// WithPriorityFunc is WithPriority for a read that can become more urgent
// while it runs; each request asks f when it queues.
func WithPriorityFunc(ctx context.Context, f func() Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, f)
}

// PriorityOf is the priority set on ctx, PriorityBackground without one.
func PriorityOf(ctx context.Context) Priority {
	switch p := ctx.Value(priorityKey{}).(type) {
	case Priority:
		return p
	case func() Priority:
		return p()
	}
	return PriorityBackground
}
