package player

import (
	"context"
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-go/log"
)

// stop unloads the track but keeps the position, so resume continues from
// it; callers that end the track for good reset pos themselves.
func (p *Player) stop(ctx context.Context) {
	p.settle(ctx)
	p.stopFade()
	p.dropGlide()
	p.cancelLoad()
	p.dropAhead()
	p.tellDue()
	// A stream URL may carry a session token that expires; resolve again.
	clear(p.streams)
	for _, cancel := range p.probes {
		cancel()
	}
	clear(p.probes)
	if p.remote != nil {
		p.remote.Stop()
		p.remote = nil
	}
	if p.proc != nil {
		if _, err := p.cmd(ctx, "stop"); err != nil {
			log.Warnf("mpv stop: %v", err)
		}
	}
	p.active, p.cueing = false, false
	p.curEntry, p.nextEntry, p.nextUID, p.endedInto = 0, 0, 0, 0
	p.lastPos = 0
	p.loaded = false
	p.dropSeek()
}

// Resume plays from where playback is, or restarts the current item once the
// queue has finished.
func (p *Player) Resume(ctx context.Context) error {
	return p.doPlay(ctx, p.resume)
}

func (p *Player) resume(ctx context.Context) error {
	p.cueing = false
	p.wake()
	if p.waiting() {
		return nil
	}
	if l := p.loading; l != nil {
		l.play = true
		p.publishStatus()
		return nil
	}
	if !p.active {
		p.pick()
		p.forgetFailures()
		p.goOn = false
		p.turn = turnPick
		return p.reloadCurrent(ctx, p.pos, true)
	}
	return p.softResume(ctx)
}

// Cue loads the current item paused at the saved position, for a restart that
// brings back a paused player. It does nothing when something is loaded, and
// doesn't wait for the stream: a track that can't load stays stopped there.
func (p *Player) Cue(ctx context.Context) error {
	return p.do(ctx, func(ctx context.Context) error {
		it, ok := p.queue.Current()
		if !ok || p.active || p.loading != nil {
			return nil
		}
		if p.queue.skip != nil && p.queue.skip(it) {
			return fmt.Errorf("%q can't play right now", it.Track.Title)
		}
		if err := p.cuePaused(ctx); !errors.Is(err, errLoading) {
			return err
		}
		return nil
	})
}

// cuePaused loads the current item paused at the position. Like reloadCurrent
// it returns errLoading while the stream is looked up.
func (p *Player) cuePaused(ctx context.Context) error {
	if err := p.trySetProp(ctx, "pause", true); err != nil {
		return err
	}
	p.pick()
	p.turn = turnPick
	err := p.reloadCurrent(ctx, p.pos, false)
	if err == nil || errors.Is(err, errLoading) {
		p.cueing = true
	}
	return err
}

func (p *Player) Pause(ctx context.Context) error {
	return p.do(ctx, func(ctx context.Context) error {
		return p.silence(ctx, true)
	})
}

// PauseDisconnected pauses because the output went away, and says so when it
// stopped anything.
func (p *Player) PauseDisconnected(ctx context.Context) error {
	return p.do(ctx, func(ctx context.Context) error {
		if !p.hush() {
			p.settle(ctx) // ends a pause that is still fading out
			return nil
		}
		log.Infof("paused: the output disconnected")
		p.cfg.Publish(TopicError, map[string]string{"message": "paused: the output disconnected", "code": CodeOutputGone})
		return p.silence(ctx, false)
	})
}

// halted says playback is paused, and stays so once a loading track is in.
func (p *Player) halted() bool {
	return p.rampDir < 0 || p.paused && !p.waiting() && (p.loading == nil || !p.loading.play)
}

func (p *Player) Toggle(ctx context.Context) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.active && p.loading == nil && !p.waiting() || p.halted() {
			return p.resume(ctx)
		}
		return p.silence(ctx, true)
	})
}

func (p *Player) Stop(ctx context.Context) error {
	return p.do(ctx, func(ctx context.Context) error {
		p.hush()
		p.stop(ctx)
		p.haltListen(EndStopped)
		p.publishStatus()
		return nil
	})
}

// Next plays the next track. At the end of the queue it turns continuing
// on for the queue and plays the first track that continues it.
func (p *Player) Next(ctx context.Context) error {
	var done chan error
	err := p.doPlay(ctx, func(ctx context.Context) error {
		if p.awaitsRadio() {
			return nil
		}
		// with nowhere to go on to, the track stays
		if moved, err := p.advance(ctx); moved {
			return err
		}
		if p.waiting() && len(p.checking) > 0 {
			return nil // more may follow once that is over
		}
		if p.cfg.Continue == nil || p.queue.Len() == 0 {
			return errors.New("end of queue")
		}
		done = make(chan error, 1)
		p.continueNow(ctx, done)
		return nil
	})
	if err != nil || done == nil {
		return err
	}
	Applied(ctx)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// advance moves on to the next entry and loads it; false when there is none.
func (p *Player) advance(ctx context.Context) (bool, error) {
	left, skipped := p.leftAtOnce()
	if !p.queue.Advance() {
		return false, nil
	}
	if skipped {
		p.turnDown(left)
	}
	p.turn = turnNext
	return true, p.loadCurrentOrStop(ctx, p.startPending())
}

// continueNow continues the queue whatever its mode and goes on to what it
// brings.
func (p *Player) continueNow(ctx context.Context, done chan<- error) {
	if p.continueMode() == "" {
		p.contMode, p.cleared = ContinueSimilar, nil
	}
	p.goOn = p.mayStart(ctx)
	p.startContinue(done)
}

// Continue turns continuing on for the current queue with mode (random or
// similar) and extends it now, in the background; a queue that has ended
// plays on with the first new track. Off stops continuing for this queue
// even when autoContinue is on; tracks already added stay.
func (p *Player) Continue(ctx context.Context, mode string) error {
	if mode != ContinueRandom && mode != ContinueSimilar && mode != ContinueOff {
		return fmt.Errorf("mode must be %s, %s or %s", ContinueSimilar, ContinueRandom, ContinueOff)
	}
	return p.do(ctx, func(context.Context) error {
		if mode == ContinueOff {
			p.contMode, p.cleared = mode, nil
			if p.waiting() && p.feed == nil && len(p.checking) == 0 {
				p.goOn = false
			}
			p.markDirty()
			p.publishStatus()
			return nil
		}
		if p.cfg.Continue == nil {
			return errors.New("continuing is not available")
		}
		if p.queue.Len() == 0 {
			return errors.New("the queue is empty")
		}
		p.contMode, p.cleared = mode, nil
		p.markDirty()
		p.goOn = p.goOn || p.ended
		p.startContinue(nil)
		p.publishStatus()
		return nil
	})
}

// FollowSetting drops the queue's own choice, so it continues as the setting
// says. A queue that has ended plays on.
func (p *Player) FollowSetting(ctx context.Context) error {
	return p.do(ctx, func(context.Context) error {
		wasOff := p.continueMode() == ""
		p.followSetting()
		if wasOff && p.continueMode() != "" && p.ended {
			p.goOn = true
			p.startContinue(nil)
		}
		p.publishStatus()
		return nil
	})
}

func (p *Player) followSetting() {
	p.contMode, p.cleared, p.contTried = "", nil, 0
	p.markDirty()
}

func (p *Player) Previous(ctx context.Context) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		waited := p.waiting()
		p.goOn = false
		p.forgetSkip()
		left, skipped := p.leftAtOnce()
		if p.active && p.pos-p.musicStart() > previousThreshold || !p.queue.Back() {
			if waited {
				// The song is over, so there is nothing to seek in.
				p.choose()
				p.turn = turnPrevious
				return p.loadCurrentOrStop(ctx, true)
			}
			// A restart skips an intro again, also one that was sought into.
			p.offtopic.kept = -1
			err := p.seek(ctx, p.startAt, false, false)
			p.applyEnd(ctx)
			return err
		}
		if skipped {
			p.turnDown(left)
		}
		p.turn = turnPrevious
		return p.loadCurrentOrStop(ctx, p.startPending())
	})
}
