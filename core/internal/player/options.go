package player

import (
	"context"
	"fmt"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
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
			p.lastPos = -1 // see trySetProp
		}
		unproxied := o.HTTPProxy == "" && p.opts.HTTPProxy != ""
		if o.AutoContinue != p.opts.AutoContinue {
			p.followSetting()
		}
		p.opts = o
		p.idleTimer = nil
		if sysErr == nil {
			p.sysVolume, p.sysMuted = vol, muted
		}
		if p.proc != nil {
			p.applyOptions(ctx)
			if unproxied && !p.builtin() {
				p.setProp(ctx, "http-proxy", "")
			}
			p.setProp(ctx, "mute", p.mpvMuted())
		}
		if regain {
			p.regain(ctx)
		}
		p.askOfftopic(p.playUID)
		p.syncNext(ctx)
		switch {
		case wasOff && p.continueMode() != "" && p.ended:
			p.goOn = true
			p.startContinue(nil)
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
			p.tellRepeat()
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}
