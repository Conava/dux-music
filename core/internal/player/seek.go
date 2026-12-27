package player

import (
	"context"
	"errors"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

func (p *Player) Seek(ctx context.Context, pos float64, relative bool) error {
	if !finite(pos) {
		return errors.New("the position isn't a number")
	}
	return p.do(ctx, func(ctx context.Context) error {
		to := pos
		if relative {
			to += p.pos
		}
		p.cut.at = max(to, 0)
		if p.active && p.loaded {
			// Before the seek: an end set at an outro would act on it.
			p.keepSought(ctx, max(to, 0))
		}
		err := p.seek(ctx, pos, relative, false)
		// Again from the new position: back before an outro, it ends there.
		p.applyEnd(ctx)
		return err
	})
}

// seek moves to pos. jump is a seek of the player's own, which leaves a
// running crossfade to finish.
func (p *Player) seek(ctx context.Context, pos float64, relative, jump bool) error {
	if l := p.loading; l != nil {
		if relative {
			pos += l.start
		}
		l.start = max(pos, 0)
		p.pos = l.start
		return nil
	}
	if !p.active {
		// Stopped with a current track (a restored queue): keep the position
		// for play to start from, without starting anything.
		it, ok := p.queue.Current()
		if !ok {
			return errors.New("nothing is playing")
		}
		if relative {
			pos += p.pos
		}
		pos = max(pos, 0)
		if d := it.Track.Duration; d > 0 {
			pos = min(pos, d*stoppedSeekEnd)
		}
		p.pos = pos
		p.publishStatus()
		return nil
	}
	p.settle(ctx)
	if !jump || p.xf == nil || p.xf.out == nil {
		p.stopFade()
	}
	if p.loaded {
		p.endGlide(ctx)
	}
	if !p.loaded {
		if relative {
			pos += max(p.pos, 0)
		}
		p.dropSeek()
		p.pendingSeek = max(pos, 0)
		p.pos = p.pendingSeek
		return nil
	}
	if p.remote != nil {
		if relative {
			pos += p.pos
		}
		p.placeAt(max(pos, 0), -1)
		p.castSeek, p.castSeeking = p.pos, true
		p.remote.Seek(p.pos)
		return nil
	}
	// Relative seeks go out as absolute ones from the position shown, so a
	// seek still waiting to go out counts.
	if relative {
		pos += p.pos
	}
	pos = max(pos, 0)
	switch {
	case p.noSeek:
		if _, err := p.cmd(ctx, "seek", pos, "absolute"); err != nil {
			return err
		}
	case p.sentSeek >= 0 && time.Since(p.sentAt) < seekLost:
		p.pendingSeek = pos
	default:
		p.pendingSeek = pos
		if err := p.sendSeek(ctx); err != nil {
			return err
		}
	}
	p.placeAt(pos, -1)
	return nil
}

// sendSeek sends pendingSeek as the seek in flight.
func (p *Player) sendSeek(ctx context.Context) error {
	if _, err := p.cmd(ctx, "seek", p.pendingSeek, "absolute"); err != nil {
		p.dropSeek()
		return err
	}
	p.sentSeek, p.sentAt = p.pendingSeek, time.Now()
	return nil
}

// seekLanded follows the seek in flight landing: a target asked for since
// goes out now; otherwise the backend's position counts again.
func (p *Player) seekLanded() {
	if p.pendingSeek < 0 || p.pendingSeek == p.sentSeek {
		p.dropSeek()
		return
	}
	if err := p.sendSeek(context.Background()); err != nil {
		log.Warnf("%s seek: %v", p.backendName(), err)
	}
}

// dropSeek forgets the seek target and the seek in flight.
func (p *Player) dropSeek() {
	p.pendingSeek, p.sentSeek = -1, -1
}
