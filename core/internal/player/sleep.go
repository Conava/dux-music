package player

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// SetSleep sets the sleep timer: stop after d, at the end of the current
// track (endOfTrack), or off. It runs in the daemon, window or not.
func (p *Player) SetSleep(ctx context.Context, mode string, d time.Duration) error {
	switch mode {
	case SleepOff, SleepEndOfTrack:
	case SleepTimer:
		if d <= 0 || d > 24*time.Hour {
			return errors.New("sleep minutes must be between 1 and 1440")
		}
	default:
		return fmt.Errorf("sleep mode %q is not off, timer or endOfTrack", mode)
	}
	return p.do(ctx, func(ctx context.Context) error {
		sl := Sleep{Mode: mode}
		if mode == SleepTimer {
			sl.At = time.Now().Add(d).Unix()
		}
		p.setSleep(sl)
		p.syncNext(ctx)
		if p.proc != nil {
			p.applyRepeat(ctx)
		}
		p.publishStatus()
		return nil
	})
}

// SetSleepAfter stops when the queue entry at index ends, wherever edits
// move it; the rule goes with the entry.
func (p *Player) SetSleepAfter(ctx context.Context, index int) error {
	return p.do(ctx, func(ctx context.Context) error {
		items := p.queue.Items()
		if index < 0 || index >= len(items) {
			return fmt.Errorf("queue entry %d doesn't exist", index+1)
		}
		if p.ruleGone(items[index].UID) {
			return fmt.Errorf("queue entry %d is behind the current track", index+1)
		}
		p.setSleep(Sleep{Mode: SleepAfterEntry, Entry: items[index].UID})
		p.syncNext(ctx)
		if p.proc != nil {
			p.applyRepeat(ctx)
		}
		p.publishStatus()
		return nil
	})
}

// RestoreSleep sets the timer or rule an earlier run had: a timer to the same
// moment, a rule only while its entry is in the queue.
func (p *Player) RestoreSleep(ctx context.Context, sl Sleep) error {
	return p.do(ctx, func(ctx context.Context) error {
		if sl.Mode == SleepAfterEntry && p.ruleGone(sl.Entry) {
			return nil
		}
		p.setSleep(sl)
		p.syncNext(ctx)
		p.publishStatus()
		return nil
	})
}

// stopsAtEnd says whether playback stops when the current track ends: for
// the rule's entry, or when the queue would pass that entry over.
func (p *Player) stopsAtEnd() bool {
	return p.sleep.Mode == SleepEndOfTrack ||
		p.sleep.Mode == SleepAfterEntry && (p.sleep.Entry == p.queue.currentUID() || p.queue.PassesOver(p.sleep.Entry))
}

func (p *Player) setSleep(sl Sleep) {
	p.sleep, p.sleepTimer = sl, nil
	p.armSleepFade(sl)
	if sl.Mode == SleepTimer {
		p.sleepTimer = time.After(time.Until(time.Unix(sl.At, 0)))
	}
}
