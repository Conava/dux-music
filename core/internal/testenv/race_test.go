package testenv

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var raced int

// lateRace races only after the test and Main's cleanup are over, so it is seen
// only if the exiting test process still waits for its goroutines.
func lateRace() {
	for range 2 {
		go func() {
			time.Sleep(300 * time.Millisecond)
			raced++
		}()
	}
}

func TestARaceAfterTheLastTestIsStillReported(t *testing.T) {
	if !raceEnabled {
		t.Skip("needs -race")
	}
	out, err := helper("race", false).CombinedOutput()
	require.Error(t, err, string(out))
	assert.Contains(t, string(out), "DATA RACE")
}

func TestNotUnderRace(t *testing.T) {
	skipped := false
	t.Run("sub", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		NotUnderRace(t, "only arithmetic")
	})
	assert.Equal(t, raceEnabled, skipped)
}
