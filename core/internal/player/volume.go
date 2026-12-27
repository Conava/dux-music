package player

import (
	"context"
	"errors"
	"math"
)

// defaultVolume is a new install's, which is also what mpv starts with.
const defaultVolume = 100.0

// SystemVolume is the default audio output's volume in percent and its
// mute. Each call runs a command, so the player never calls it on its loop.
type SystemVolume interface {
	Get(ctx context.Context) (percent float64, muted bool, err error)
	SetVolume(ctx context.Context, percent float64) error
	SetMute(ctx context.Context, muted bool) error
}

// finite says v is a number that can be shown, sent and saved as JSON.
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func (p *Player) SetVolume(ctx context.Context, v float64, relative bool) error {
	if !finite(v) {
		return errors.New("the volume isn't a number")
	}
	var sys bool
	var cur, top float64
	if err := p.do(ctx, func(context.Context) error {
		sys, cur, top = p.system(), p.sysVolume, p.opts.VolumeMax
		return nil
	}); err != nil {
		return err
	}
	if sys {
		if relative {
			if got, _, err := p.cfg.System.Get(ctx); err == nil {
				cur = got
			}
			v += cur
		}
		v = min(max(v, 0), top)
		if err := p.cfg.System.SetVolume(ctx, v); err != nil {
			return err
		}
		return p.do(ctx, func(context.Context) error {
			p.sysVolume = v
			p.publishStatus()
			return nil
		})
	}
	return p.do(ctx, func(ctx context.Context) error {
		cur := p.shownVolume()
		if relative {
			v += cur
		}
		v = min(max(v, 0), p.opts.VolumeMax)
		if p.remote != nil {
			p.remote.SetVolume(v)
			p.castVolume = v
			p.publishStatus()
			return nil
		}
		if p.proc == nil {
			// The next mpv starts with it (optionProps).
			p.volume = v
			p.publishStatus()
			return nil
		}
		if _, err := p.cmd(ctx, "set_property", "volume", v); err != nil {
			return err
		}
		p.mirror(ctx, "volume", v)
		p.volume = v
		return nil
	})
}

// shownVolume is the receiver's volume while casting, else the app's own.
func (p *Player) shownVolume() float64 {
	if p.remote != nil && p.castVolume >= 0 {
		return p.castVolume
	}
	return p.volume
}

// SetMute mutes mpv (or a remote, through its volume; it is saved) or,
// with the system target, the system output.
func (p *Player) SetMute(ctx context.Context, muted bool) error {
	var sys bool
	if err := p.do(ctx, func(context.Context) error { sys = p.system(); return nil }); err != nil {
		return err
	}
	if sys {
		if err := p.cfg.System.SetMute(ctx, muted); err != nil {
			return err
		}
		return p.SystemChanged(ctx, -1, muted)
	}
	return p.do(ctx, func(ctx context.Context) error {
		p.muted = muted
		if p.remote != nil {
			p.remote.SetVolume(map[bool]float64{true: 0, false: p.shownVolume()}[muted])
		}
		// mpv keeps it too, so taking playback back from a remote is muted
		// the same; a new mpv gets it from ensureProc.
		if p.proc != nil {
			if _, err := p.proc.conn.command(ctx, "set_property", "mute", p.mpvMuted()); err != nil && p.remote == nil {
				return err
			}
		}
		p.mirror(ctx, "mute", muted)
		p.publishStatus()
		return nil
	})
}

// SystemChanged follows the system output's volume (percent; negative
// leaves it) and mute, changed here or elsewhere.
func (p *Player) SystemChanged(ctx context.Context, volume float64, muted bool) error {
	return p.do(ctx, func(context.Context) error {
		if volume >= 0 {
			p.sysVolume = volume
		}
		p.sysMuted = muted
		p.publishStatus()
		return nil
	})
}

// SystemVolumeAvailable says whether the system volume target can work.
func (p *Player) SystemVolumeAvailable() bool { return p != nil && p.cfg.System != nil }
