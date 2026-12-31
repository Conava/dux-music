package player

// A track with no known gain opens at an estimate (Stream.GuessDB). Once the
// track is measured, the playing file moves to the measured gain in steps too
// small to hear, about 1 dB a second.

import (
	"context"
	"math"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const glideStep = 0.1

// glideEvery is a variable so tests can shorten it.
var glideEvery = 100 * time.Millisecond

const propFallback = "file-local-options/replaygain-fallback"

// glide is a move to gain to of the file entry that proc plays.
type glide struct {
	proc  *process
	entry int64
	to    float64
}

// loadGain is the fallback a file is opened with, nil for none. mpv applies a
// fallback even while ReplayGain is off, so none is given then.
func (p *Player) loadGain(t source.Track, st Stream) *float64 {
	t = st.track(t)
	if p.opts.ReplayGain == "no" {
		return nil
	}
	if g := p.fallbackGain(t, st.GainDB); g != nil {
		return g
	}
	return st.GuessDB
}

// appliedGain is loadGain as the level a file without tags plays at.
func (p *Player) appliedGain(t source.Track, st Stream) float64 {
	if g := p.loadGain(t, st); g != nil {
		return *g
	}
	return 0
}

// writeGain changes the fallback of the file that is open on the main mpv.
func (p *Player) writeGain(ctx context.Context, gain float64) {
	p.gain, p.gainWritten = gain, true
	p.setProp(ctx, propFallback, gain)
}

// startGlide moves the current file to gain. One that isn't audible yet, or
// is paused, takes it as a whole, at once or when it has loaded.
func (p *Player) startGlide(ctx context.Context, gain float64) {
	if !p.active || p.remote != nil || p.proc == nil || p.opts.ReplayGain == "no" {
		return
	}
	p.glide = &glide{proc: p.proc, entry: p.curEntry, to: gain}
	switch {
	case !p.loaded:
		p.glideTick = nil
	case p.paused:
		p.endGlide(ctx)
	default:
		p.glideTick = time.After(glideEvery)
	}
}

// gliding says the file the glide is for still plays.
func (p *Player) gliding() bool {
	g := p.glide
	return g != nil && p.active && p.remote == nil && p.proc == g.proc && p.curEntry == g.entry
}

func (p *Player) stepGlide(ctx context.Context) {
	if !p.gliding() {
		p.dropGlide()
		return
	}
	if p.paused {
		p.endGlide(ctx)
		return
	}
	left := p.glide.to - p.gain
	if math.Abs(left) <= glideStep+1e-9 {
		p.endGlide(ctx)
		return
	}
	p.writeGain(ctx, p.gain+math.Copysign(glideStep, left))
	p.glideTick = time.After(glideEvery)
}

// endGlide gives the file its gain at once, for a moment where the jump can't
// be heard or the sound breaks off anyway.
func (p *Player) endGlide(ctx context.Context) {
	if p.gliding() {
		p.writeGain(ctx, p.glide.to)
	}
	p.dropGlide()
}

func (p *Player) dropGlide() { p.glide, p.glideTick = nil, nil }

// regain follows a changed ReplayGain mode: the open file gets the gain it
// would be opened with now, and the next one is lined up again. Switched on,
// what has no gain yet is measured now.
func (p *Player) regain(ctx context.Context) {
	p.dropGlide()
	if !p.active || p.remote != nil || p.proc == nil {
		return
	}
	// A lined-up fade was loaded with the old mode's gain.
	if p.fadeLinedUp() {
		p.stopFade()
	}
	if it, ok := p.queue.Current(); ok {
		st := p.streams[it.UID]
		p.writeGain(ctx, p.appliedGain(it.Track, st))
		if st.URL != "" {
			p.keepStream(it, st)
		}
	}
	p.dropNext(ctx)
}

// dropNext takes the lined-up next file out of mpv, so syncNext lines it up
// again.
func (p *Player) dropNext(ctx context.Context) {
	if p.nextEntry == 0 {
		return
	}
	if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
		log.Warnf("mpv playlist-clear: %v", err)
	}
	p.nextEntry, p.nextUID = 0, 0
}
