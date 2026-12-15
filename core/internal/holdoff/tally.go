package holdoff

import (
	"cmp"
	"sync"
	"time"
)

const (
	// tallyMost bounds how long something that met a server that is away is put
	// off, and so how long it takes to notice that the server is back.
	tallyMost = 15 * time.Minute
	// maxStrikes is how often something may fail on a server that works for the
	// rest.
	maxStrikes = 3
)

// Tally tells a server that is away from one that only fails for one file or
// one list. Both look the same at first, so whatever failed is put off longer
// each time and the rest goes first. It is safe for concurrent use.
type Tally struct {
	// First is the first wait, a minute when zero.
	First time.Duration

	mu    sync.Mutex
	wins  map[string]int
	fails map[any]*tallied
}

type tallied struct {
	count, strikes int
	// wins is the library's count at the first failure.
	wins int
}

// Verdict is what to do after a failure.
type Verdict struct {
	// Count is the number of failures so far, and Wait how long to put it off.
	Count int
	Wait  time.Duration
	// Out says that it isn't the server: others got through meanwhile.
	Out bool
}

// Won notes that a track of the library got through.
func (t *Tally) Won(library string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wins == nil {
		t.wins = map[string]int{}
	}
	t.wins[library]++
}

// Failed notes that key met a library whose server is away. up asks whether
// the server answers at all; it is only asked when that decides.
func (t *Tally) Failed(library string, key any, up func() bool) Verdict {
	t.mu.Lock()
	if t.fails == nil {
		t.fails = map[any]*tallied{}
	}
	f := t.fails[key]
	if f == nil {
		f = &tallied{wins: t.wins[library]}
		t.fails[key] = f
	}
	f.count++
	v := Verdict{Count: f.count, Wait: Backoff(f.count, cmp.Or(t.First, plainWait), tallyMost)}
	won := t.wins[library] > f.wins
	t.mu.Unlock()
	// A second outage after a good spell is an outage too.
	if !won || !up() {
		return v
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f.strikes++
	v.Out = f.strikes >= maxStrikes
	return v
}

// Forget drops what is known of key.
func (t *Tally) Forget(key any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}

// Backoff is how long to wait after a number of failures in a row: first, then
// twice as long each time, up to most.
func Backoff(failures int, first, most time.Duration) time.Duration {
	for range failures - 1 {
		if first *= 2; first >= most {
			return most
		}
	}
	return min(first, most)
}
