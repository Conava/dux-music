package ipc

import (
	"sync"
	"time"
)

// TopicQuitting tells an open window the daemon is about to stop. It is not in
// the default subscription: whoever subscribes is waited for.
const TopicQuitting = "quitting"

// QuitAfterWindow returns a quit that stops the daemon once an open window has
// sent what it holds, which it says by unsubscribing, or after limit. It
// returns at once: daemon.quit holds back the rest of its connection while it
// runs.
func QuitAfterWindow(bus *Bus, limit time.Duration, stop func()) func() {
	return sync.OnceFunc(func() {
		if !bus.HasSubscriber(TopicQuitting) {
			stop()
			return
		}
		bus.Publish(TopicQuitting, struct{}{})
		go func() {
			defer stop()
			for deadline := time.Now().Add(limit); bus.HasSubscriber(TopicQuitting) && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
		}()
	})
}
