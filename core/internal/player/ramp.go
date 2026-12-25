package player

// Short fades around pause and resume, and a long one before the sleep timer
// stops. Both move mpv's volume-gain, never the volume, which is the saved one.

import (
	"context"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	rampFloor    = -40.0 // dB, where a fade ends
	rampSteps    = 10
	sleepFadeFor = time.Minute
)

// Variables so tests can shorten them.
var (
	rampStep  = 25 * time.Millisecond
	sleepStep = time.Second
)

const propGain = "volume-gain"

// canRamp says a pause or resume can fade: there is something audible here
// that mpv can turn down.
func (p *Player) canRamp() bool {
	return p.opts.FadePause && !p.noGain && p.proc != nil && p.remote == nil && p.active && p.loaded && p.loading == nil &&
		(p.xf == nil || p.xf.out == nil)
}

// softPause pauses, after a fade out when that is on. Playback counts as
// paused from the start of the fade.
func (p *Player) softPause(ctx context.Context) error {
	if p.rampDir < 0 {
		return nil
	}
	if p.paused || !p.canRamp() {
		p.settle(ctx)
		return p.trySetProp(ctx, "pause", true)
	}
	p.rampDir, p.rampTick = -1, time.After(rampStep)
	p.publishStatus()
	return nil
}

// softResume plays on, fading in when that is on; during a fade out it turns
// the fade around.
func (p *Player) softResume(ctx context.Context) error {
	switch {
	case p.rampDir < 0:
		p.rampDir = 1
		p.publishStatus()
		return nil
	case p.paused && p.canRamp():
		p.rampDB = rampFloor
		p.writeVolumeGain(ctx)
		if err := p.trySetProp(ctx, "pause", false); err != nil {
			p.settle(ctx)
			return err
		}
		p.rampDir, p.rampTick = 1, time.After(rampStep)
		return nil
	}
	return p.trySetProp(ctx, "pause", false)
}

func (p *Player) stepRamp(ctx context.Context) {
	p.rampDB += float64(p.rampDir) * -rampFloor / rampSteps
	switch {
	case p.rampDir == 0:
		return
	case p.rampDir < 0 && p.rampDB <= rampFloor, p.rampDir > 0 && p.rampDB >= 0:
		p.settle(ctx)
		p.publishStatus()
		return
	}
	p.writeVolumeGain(ctx)
	p.rampTick = time.After(rampStep)
}

// settle ends a pause fade at once, in the state it was heading for. Whatever
// changes what plays calls it first.
func (p *Player) settle(ctx context.Context) {
	dir := p.rampDir
	if dir == 0 && p.rampDB == 0 {
		return
	}
	p.rampDir, p.rampTick = 0, nil
	if dir < 0 && p.proc != nil {
		p.setProp(ctx, "pause", true)
	}
	p.rampDB = 0
	p.writeVolumeGain(ctx)
}

// dropRamp is settle for a backend that goes away: the next one starts at full
// level.
func (p *Player) dropRamp() {
	if p.rampDir < 0 {
		p.paused = true
	}
	p.rampDir, p.rampTick, p.rampDB = 0, nil, 0
}

// writeVolumeGain sets the level of both fades. An mpv without volume-gain
// has no fades from then on; the way back to 0 is always tried.
func (p *Player) writeVolumeGain(ctx context.Context) {
	gain := p.rampDB + p.sleepDB
	if p.proc == nil || p.noGain && gain != 0 {
		return
	}
	err := p.trySetProp(ctx, propGain, gain)
	if err == nil || ctx.Err() != nil {
		return
	}
	log.Warnf("%s set %s: %v", p.backendName(), propGain, err)
	if !p.noGain && strings.Contains(err.Error(), "property not found") {
		p.noGain = true
		p.publishStatus()
	}
}

// armSleepFade starts over with the fade of the sleep timer sl; other modes
// have none.
func (p *Player) armSleepFade(sl Sleep) {
	p.sleepTick = nil
	if p.sleepDB != 0 {
		p.sleepDB = 0
		p.writeVolumeGain(p.runCtx)
	}
	if sl.Mode != SleepTimer {
		return
	}
	p.sleepEnd = time.Unix(sl.At, 0)
	p.sleepSpan = max(min(time.Until(p.sleepEnd), sleepFadeFor), time.Millisecond)
	p.sleepTick = time.After(time.Until(p.sleepEnd.Add(-p.sleepSpan)))
}

func (p *Player) stepSleepFade(ctx context.Context) {
	left := max(time.Until(p.sleepEnd), 0)
	p.sleepDB = rampFloor * min(max(1-float64(left)/float64(p.sleepSpan), 0), 1)
	p.writeVolumeGain(ctx)
	if left > 0 {
		p.sleepTick = time.After(sleepStep)
	}
}

// endSleepFade gives the level back once the timer has paused.
func (p *Player) endSleepFade(ctx context.Context) {
	p.sleepTick = nil
	if p.sleepDB != 0 {
		p.sleepDB = 0
		p.writeVolumeGain(ctx)
	}
}
