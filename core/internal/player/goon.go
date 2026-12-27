package player

import (
	"context"
	"errors"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
)

// waiting says that nothing plays and the next track to arrive will. Clients
// see it as a track that is loading.
func (p *Player) waiting() bool { return p.goOn && !p.active && p.loading == nil }

const (
	// moreWait is how long after a failed fetch of more tracks the next one is
	// made; it doubles with each failure up to moreWaitMax.
	moreWait    = 5 * time.Second
	moreWaitMax = time.Minute
	// moreTries is how many failures in a row end playback that waits, so that
	// music doesn't start again long after it stopped.
	moreTries = 5
)

// moreTimer is when more tracks are asked for again.
type moreTimer struct {
	// fails is how many tries in a row brought nothing that played.
	fails int
	at    time.Time // zero: not at all
	tick  <-chan time.Time
}

// ranOut is playback out of tracks that can play. It goes on by itself once a
// library that is being checked turns out to be fine or more tracks arrive.
func (p *Player) ranOut() {
	p.goOn = !p.halted()
	p.ended = len(p.checking) == 0
	if !p.goOn || !p.ended {
		return
	}
	switch {
	case p.fails.n == 0:
		p.maybeFeed()
	case p.more.fails == 0:
		p.more.fails++
		p.maybeFeed()
	case !p.askAgainLater():
		// Nothing that came could be played, also what is being fetched may not.
		p.goOn = false
		return
	}
	p.goOn = p.feeding || !p.more.at.IsZero()
}

// askAgainLater plans the next try to get more tracks; false once playback has
// waited long enough.
func (p *Player) askAgainLater() bool {
	p.more.fails++
	if p.waiting() && p.more.fails > moreTries {
		p.more.at = time.Time{}
		return false
	}
	p.more.at = time.Now().Add(min(moreWait<<min(p.more.fails-1, 10), moreWaitMax))
	p.more.tick = nil
	return true
}

// armMore runs that timer only while something plays or waits for its result.
func (p *Player) armMore() {
	switch {
	case p.more.at.IsZero() || !p.waiting() && (!p.active || p.paused):
		p.more.tick = nil
	case p.more.tick == nil:
		p.more.tick = time.After(time.Until(p.more.at))
	}
}

func (p *Player) askAgain() {
	p.more.at, p.more.tick = time.Time{}, nil
	p.maybeFeed()
	if p.waiting() && !p.feeding && len(p.checking) == 0 {
		p.goOn = false
		p.publishStatus()
	}
}

// broughtNothing follows a fetch of more tracks that failed.
func (p *Player) broughtNothing(err error) {
	waited := p.waiting()
	if p.askAgainLater() || !waited || len(p.checking) > 0 {
		return
	}
	p.goOn = false
	p.publishFailure(err)
	p.publishStatus()
}

// takeUp starts the next track if playback waits for one.
func (p *Player) takeUp(ctx context.Context) bool {
	if !p.waiting() || !p.queue.Advance() {
		return false
	}
	p.goOn = false
	if p.failing() {
		p.passWait = failPause
	}
	if err := p.loadCurrent(ctx, 0, true); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
	return true
}

// check has the library of a track that failed checked.
func (p *Player) check(ref source.Ref) {
	a, ok := p.cfg.Resolver.(Availability)
	if !ok {
		return
	}
	recheck := func(ctx context.Context) error {
		delete(p.checking, ref.Library)
		return p.recheck(ctx)
	}
	if a.Failed(ref, func() { _ = p.do(p.runCtx, recheck) }) {
		p.checking[ref.Library] = true
	}
}
