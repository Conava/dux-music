package player

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// continueMode is how the queue continues when it runs out; "" is not at
// all.
func (p *Player) continueMode() string {
	if p.contMode == ContinueOff {
		return ""
	}
	if p.contMode != "" {
		return p.contMode
	}
	if p.opts.AutoContinue == ContinueOff {
		return ""
	}
	return p.opts.AutoContinue
}

// continueTimeout bounds one continue, so a hung server can't hold off
// refills for good.
const continueTimeout = 30 * time.Second

// maybeContinue extends a queue that is about to run out with what
// continuing picks, off the loop like a feed refill.
func (p *Player) maybeContinue() {
	if p.cfg.Continue == nil || p.continueMode() == "" || p.feeding || !p.active && !p.waiting() {
		return
	}
	// Nothing added would be reached with repeat on.
	// Held tracks alone don't count: the queue has run out of what plays.
	if next, more := p.queue.Peek(); more && !p.isHeld(next) || p.queue.Repeat() != RepeatOff {
		return
	}
	items := p.queue.items
	if len(items) == 0 || items[len(items)-1].UID == p.contTried && (!p.waiting() || p.contStamp == p.queue.stamped()) {
		return
	}
	p.startContinue(nil)
}

// startContinue fetches tracks to follow the queue's last item, off the
// loop, and appends those not queued yet. If goOn is still set then, the track
// after the current one starts. done, when set, gets the result.
func (p *Player) startContinue(done chan<- error) { p.tryContinue(done, 1) }

// continueTries is how often a Next asks again when the queue moved on while
// tracks were fetched for its old end.
const continueTries = 3

func (p *Player) tryContinue(done chan<- error, try int) {
	wanted := p.goOn
	finish := func(err error) {
		switch {
		case done != nil:
			done <- err
		case wanted && err != nil && !errors.Is(err, errLoading):
			p.publishFailure(err)
		}
	}
	items := p.queue.Items()
	mode := p.continueMode()
	if len(items) == 0 || mode == "" {
		p.goOn = false
		finish(errors.New("end of queue"))
		return
	}
	last := items[len(items)-1]
	gen := p.queueGen
	p.noteSession()
	seeds := slices.Clone(p.session)
	stamp := p.queue.stamped()
	p.feeding, p.more.at = true, time.Time{}
	p.continues++
	go func() {
		cctx, cancel := context.WithTimeout(p.runCtx, continueTimeout)
		avoid := queuedRefs
		tracks, why, err := p.cfg.Continue(cctx, mode, seeds, avoid(items))
		if allIn(tracks, avoid(items)) {
			// Everything that could be asked has been queued: what was heard a
			// while ago comes round again.
			avoid = heardRefs
			tracks, why, err = p.cfg.Continue(cctx, mode, seeds, avoid(items))
		}
		cancel()
		var again atomic.Bool
		got := p.doPlay(p.runCtx, func(ctx context.Context) error {
			p.continues--
			p.feeding = false
			if p.queueGen != gen {
				// the new queue's own refill was skipped while this one ran
				p.maybeFeed()
				p.endWait()
				return nil
			}
			if p.continueMode() == "" && (!p.goOn || done == nil) {
				// continuing was turned off while this batch was fetched
				p.goOn = p.goOn && !p.waiting()
				p.publishStatus()
				return nil
			}
			if err != nil {
				log.Warnf("continue the queue: %v", err)
			}
			grew, stale := false, true
			now := p.queue.Items()
			if n := len(now); n > 0 && now[n-1].UID == last.UID {
				queued := avoid(now)
				fresh := slices.DeleteFunc(tracks, func(t source.Track) bool { return queued[t.Ref()] || p.feedDropped[t.Library] })
				stale = len(fresh) < len(tracks)
				switch {
				case len(fresh) > 0:
					p.queue.ExtendAuto(fresh, why)
					grew = true
					// More held ones would be asked for without end.
					if p.onlyHeld() {
						p.contTried, p.contStamp = p.queue.items[p.queue.Len()-1].UID, stamp
					}
				case err == nil:
					// Asking again after the same track would find the same.
					p.contTried, p.contStamp = last.UID, stamp
				}
			}
			if p.goOn {
				// Next skips also a refused track.
				forward := p.goForward
				if done != nil {
					forward = p.queue.Advance
				}
				// only now is the track before it left for good
				left, skipped := p.leftAtOnce()
				if !forward() {
					if err == nil && stale && try < continueTries {
						again.Store(true)
						p.tryContinue(done, try+1)
						return nil
					}
					switch {
					case p.continues > 0:
						// The other fetch decides.
					case err != nil && p.waiting():
						// The caller of a Next is told, but the wait goes on.
						p.broughtNothing(err)
						if done == nil {
							return nil
						}
					case len(p.checking) == 0:
						p.goOn = false
					}
					p.publishStatus()
					return cmp.Or(err, errors.New("found nothing to continue the queue with"))
				}
				p.goOn = false
				if done != nil && skipped {
					p.turnDown(left)
				}
				p.turn = turnPlayed
				if done != nil {
					p.turn = turnNext
				}
				return p.loadNext(ctx)
			}
			if err != nil && !grew {
				// Nothing changed; publishing would ask again at once.
				p.broughtNothing(err)
				return nil
			}
			p.syncNext(ctx)
			p.publishQueue()
			p.publishStatus()
			return nil
		})
		if !again.Load() {
			finish(got)
		}
	}()
}

func allIn(tracks []source.Track, refs map[source.Ref]bool) bool {
	return !slices.ContainsFunc(tracks, func(t source.Track) bool { return !refs[t.Ref()] })
}

// justHeard is the most tracks kept out of a queue that starts over.
const justHeard = 50

// heardRefs is the newest half of the queue's different tracks, at most
// justHeard.
func heardRefs(items []Item) map[source.Ref]bool {
	keep := min(justHeard, len(queuedRefs(items))/2)
	out := make(map[source.Ref]bool, keep)
	for i := len(items) - 1; i >= 0 && len(out) < keep; i-- {
		out[items[i].Track.Ref()] = true
	}
	return out
}

func queuedRefs(items []Item) map[source.Ref]bool {
	out := make(map[source.Ref]bool, len(items))
	for _, it := range items {
		out[it.Track.Ref()] = true
	}
	return out
}
