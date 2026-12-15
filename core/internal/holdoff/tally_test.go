package holdoff

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestBackoffDoublesUpToItsMost(t *testing.T) {
	var got []time.Duration
	for n := 1; n <= 5; n++ {
		got = append(got, Backoff(n, time.Minute, 5*time.Minute))
	}
	assert.Equal(t, []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}, got)
	assert.Equal(t, time.Hour, Backoff(100, time.Minute, time.Hour))
}

// An outage ends nothing, however long. What fails while the rest gets through
// is out after a few tries, unless the server has gone away again.
func TestTallyTellsAnOutageFromABadItem(t *testing.T) {
	yes, no := func() bool { return true }, func() bool { return false }
	var tally Tally
	tally.Won("srv") // before the first failure, it says nothing
	for n := 1; n <= 100; n++ {
		v := tally.Failed("srv", "x", yes)
		assert.False(t, v.Out)
		assert.Equal(t, Backoff(n, time.Minute, 15*time.Minute), v.Wait)
	}
	tally.Won("other")
	assert.False(t, tally.Failed("srv", "x", yes).Out)
	tally.Won("srv")
	for range 100 {
		assert.False(t, tally.Failed("srv", "x", no).Out, "the second outage")
	}
	var out []bool
	for range 3 {
		out = append(out, tally.Failed("srv", "x", yes).Out)
	}
	assert.Equal(t, []bool{false, false, true}, out)
	tally.Forget("x")
	assert.Equal(t, Verdict{Count: 1, Wait: time.Minute}, tally.Failed("srv", "x", yes))
}
