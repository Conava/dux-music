package player

import (
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	// quickEnd is how soon after its start a track that ends counts as one
	// without sound, once quickEnds of them came in a row.
	quickEnd  = 100 * time.Millisecond
	quickEnds = 3
	// failPause is kept between two tries once several tracks in a row failed.
	failPause = 100 * time.Millisecond
)

// failRun is the tracks in a row that couldn't be played, from the first one to
// the next second of sound. Each is tried once, and each kind of failure is
// told once.
type failRun struct {
	n    int
	told map[string]bool
	// quick is how many tracks in a row ended as soon as they began.
	quick int
}

// fail notes that the queue's current entry can't be played.
func (p *Player) fail() {
	p.queue.fail(p.queue.currentUID())
	p.fails.n++
}

// tellFailure publishes why a track failed, once per run and code.
func (p *Player) tellFailure(msg, code string) {
	if p.fails.told[code] {
		log.Debugf("playback: %s", msg)
		return
	}
	if p.fails.told == nil {
		p.fails.told = map[string]bool{}
	}
	p.fails.told[code] = true
	log.Warnf("playback: %s", msg)
	e := map[string]string{"message": msg}
	if code != "" {
		e["code"] = code
	}
	p.cfg.Publish(TopicError, e)
}

// forgetFailures lets everything be tried again: something was heard, or the
// user started a track.
func (p *Player) forgetFailures() {
	if p.fails.n > 1 {
		log.Warnf("playback: %d tracks in a row couldn't be played", p.fails.n)
	}
	p.fails, p.more.fails = failRun{}, 0
	p.toldPassed = false
	p.queue.forgetFailed()
}

// failing says that tracks fail one after the other, so the next one isn't
// lined up but loaded after a pause.
func (p *Player) failing() bool { return p.fails.n > 1 }

// endedAtOnce says the track that just ended had no sound, as an empty
// recording has none. A single short one is none of them.
func (p *Player) endedAtOnce() bool {
	if time.Since(p.openedAt) >= quickEnd {
		p.fails.quick = 0
		return false
	}
	p.fails.quick++
	return p.fails.quick > quickEnds
}
