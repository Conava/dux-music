package testenv

import (
	"testing"
	"time"
)

// Wait is how long to wait for something that should happen, as in
// assert.Eventually. A passing test never takes it, so it is generous enough
// for a loaded machine under the race detector.
const Wait = 10 * time.Second

// NotUnderRace skips t in a race build. Only for a test whose code starts no
// goroutine and shares nothing, or whose goroutines another named test runs
// under the race detector; reason says which.
func NotUnderRace(t testing.TB, reason string) {
	t.Helper()
	if raceEnabled {
		t.Skip("not under -race: " + reason)
	}
}
