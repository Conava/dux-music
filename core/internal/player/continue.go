package player

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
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
	if p.cfg.Continue == nil || p.continueMode() == "" || p.feeding || !p.active {
		return
	}
	// Nothing added would be reached with repeat on.
	if _, more := p.queue.Peek(); more || p.queue.Repeat() != RepeatOff {
		return
	}
	if items := p.queue.Items(); len(items) == 0 || items[len(items)-1].UID == p.contTried {
		return
	}
	p.startContinue(false, nil)
}

// startContinue fetches tracks to follow the queue's last item, off the
// loop, and appends those not queued yet. With play, the track after the
// current one then starts. done, when set, gets the result.
func (p *Player) startContinue(play bool, done chan<- error) { p.tryContinue(play, done, 1) }

// continueTries is how often a Next asks again when the queue moved on while
// tracks were fetched for its old end.
const continueTries = 3

func (p *Player) tryContinue(play bool, done chan<- error, try int) {
	finish := func(err error) {
		switch {
		case done != nil:
			done <- err
		case play && err != nil && !errors.Is(err, errLoading):
			p.publishFailure(err)
		}
	}
	items := p.queue.Items()
	mode := p.continueMode()
	if len(items) == 0 || mode == "" {
		finish(errors.New("end of queue"))
		return
	}
	last := items[len(items)-1]
	gen := p.queueGen
	p.noteSession()
	seeds := slices.Clone(p.session)
	p.feeding = true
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
			p.feeding = false
			if p.queueGen != gen {
				// the new queue's own refill was skipped while this one ran
				p.maybeFeed()
				return nil
			}
			if !play && p.continueMode() == "" {
				// continuing was turned off while this batch was fetched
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
				case err == nil:
					// Asking again after the same track would find the same.
					p.contTried = last.UID
				}
			}
			if play {
				// only now is the track before it left for good
				left, skipped := p.leftAtOnce()
				if !p.queue.Advance() {
					if err == nil && stale && try < continueTries {
						again.Store(true)
						p.tryContinue(true, done, try+1)
						return nil
					}
					p.publishStatus()
					return cmp.Or(err, errors.New("found nothing to continue the queue with"))
				}
				if done != nil && skipped {
					p.turnDown(left)
				}
				p.turn = turnPlayed
				if done != nil {
					p.turn = turnNext
				}
				return p.loadCurrent(ctx, 0, true)
			}
			if err != nil && !grew {
				// Nothing changed; publishing would ask again at once. The
				// next queue change tries again.
				return err
			}
			p.syncNext(ctx)
			p.publishQueue()
			p.publishStatus()
			return err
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
