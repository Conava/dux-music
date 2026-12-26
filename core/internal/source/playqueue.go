package source

import (
	"context"
	"time"
)

// CapPlayQueue is a QueueStore.
const CapPlayQueue = "playQueue"

// ConfigSyncQueue is the library config key (bool, true when absent) that
// keeps the play queue on the server.
const ConfigSyncQueue = "syncQueue"

// SavedQueue is the play queue a server keeps for the account; it is empty
// when none was saved.
type SavedQueue struct {
	Tracks []Track
	// Current is the index of the track the queue stood at.
	Current  int
	Position time.Duration
	// Changed is when it was saved, zero when the server doesn't say.
	Changed time.Time
}

// QueueStore is a server that keeps one play queue for the account, so
// another device can go on with it.
type QueueStore interface {
	SavedQueue(ctx context.Context) (SavedQueue, error)
	// SaveQueue replaces the server's queue; current indexes ids. A long one
	// is cut to a stretch around current.
	SaveQueue(ctx context.Context, ids []string, current int, position time.Duration) error
}
