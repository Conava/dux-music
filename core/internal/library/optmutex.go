package library

import "context"

// optMutex is a mutex a walk can stop waiting for: SetOptions holds it while
// it waits for the walk to end.
type optMutex chan struct{}

func (l optMutex) Lock()   { l <- struct{}{} }
func (l optMutex) Unlock() { <-l }

// LockLive locks unless ctx ends first.
func (l optMutex) LockLive(ctx context.Context) bool {
	select {
	case l <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}
