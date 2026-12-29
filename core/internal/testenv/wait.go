package testenv

import (
	"testing"
	"time"
)

// Wait is how long to wait for something that should happen, as in
// assert.Eventually. A passing test never takes it, so it is generous enough
// for a loaded machine under the race detector or a slow CI runner. It is no
// limit for how fast something has to be.
const Wait = 30 * time.Second

// Poll waits Wait for ok, calling it on the caller's goroutine, and says whether
// it held. For an ok that writes what is read afterwards: assert.Eventually
// leaves it running when it gives up.
func Poll(ok func() bool) bool {
	for deadline := time.Now().Add(Wait); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

// NotUnderRace skips t in a race build. Only for a test whose code starts no
// goroutine and shares nothing, or whose goroutines another named test runs
// under the race detector; reason says which.
func NotUnderRace(t testing.TB, reason string) {
	t.Helper()
	if raceEnabled {
		t.Skip("not under -race: " + reason)
	}
}
