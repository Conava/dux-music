package player

import (
	"context"
	"fmt"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

// Configure applies new playback options, live.
func (p *Player) Configure(ctx context.Context, o Options) error {
	var vol float64
	var muted bool
	var sysErr error
	if o.VolumeTarget == VolumeSystem && p.cfg.System != nil {
		vol, muted, sysErr = p.cfg.System.Get(ctx)
		if sysErr != nil {
			log.Warnf("player: can't read the system volume: %v", sysErr)
		}
	}
	return p.do(ctx, func(ctx context.Context) error {
		wasOff := p.continueMode() == ""
		regain := o.ReplayGain != p.opts.ReplayGain
		if o.Speed != p.opts.Speed {
			p.timePos = posStamp{}
		}
		p.opts = o
		p.idleTimer = nil
		if sysErr == nil {
			p.sysVolume, p.sysMuted = vol, muted
		}
		if p.proc != nil {
			p.applyOptions(ctx)
			p.setProp(ctx, "mute", p.mpvMuted())
		}
		if regain {
			p.regain(ctx)
		}
		p.syncNext(ctx)
		switch {
		case wasOff && p.continueMode() != "" && p.ended:
			p.startContinue(true, nil)
		case wasOff:
			p.maybeFeed()
		}
		p.publishStatus()
		return nil
	})
}

func (p *Player) SetShuffle(ctx context.Context, on bool) error {
	return p.do(ctx, func(ctx context.Context) error {
		p.queue.SetShuffle(on)
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

func (p *Player) SetRepeat(ctx context.Context, mode string) error {
	return p.do(ctx, func(ctx context.Context) error {
		prev := p.queue.Repeat()
		if err := p.queue.SetRepeat(mode); err != nil {
			return err
		}
		if p.proc != nil {
			if err := p.trySetProp(ctx, "loop-file", p.loopFile()); err != nil && p.remote == nil {
				// A timed-out command may still be applied later, so queue the old value behind it.
				_ = p.queue.SetRepeat(prev)
				rctx, cancel := context.WithTimeout(context.Background(), time.Second)
				_ = p.trySetProp(rctx, "loop-file", p.loopFile())
				cancel()
				p.published = Status{} // MPRIS may hold the refused value
				p.publishStatus()
				return fmt.Errorf("couldn't change repeat: %w", err)
			}
		}
		if p.remote != nil {
			p.remote.SetLoop(mode == RepeatAll)
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

// Mark follows a favorite or rating set on a track, so the playing track and
// the saved queue don't keep the value they were queued with.
func (p *Player) Mark(ctx context.Context, ref source.Ref, favorite *bool, rating *int) error {
	return p.do(ctx, func(context.Context) error {
		if p.queue.Mark(ref, favorite, rating) {
			p.publishQueue()
			p.publishStatus()
		}
		return nil
	})
}
