package player

import (
	"context"
)

// SystemVolume is the default audio output's volume in percent and its
// mute. Each call runs a command, so the player never calls it on its loop.
type SystemVolume interface {
	Get(ctx context.Context) (percent float64, muted bool, err error)
	SetVolume(ctx context.Context, percent float64) error
	SetMute(ctx context.Context, muted bool) error
}

func (p *Player) SetVolume(ctx context.Context, v float64, relative bool) error {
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
		cur := max(p.volume, 0)
		if relative {
			v += cur
		}
		v = min(max(v, 0), p.opts.VolumeMax)
		if p.remote != nil {
			p.remote.SetVolume(v)
			p.volume = v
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
			p.remote.SetVolume(map[bool]float64{true: 0, false: p.volume}[muted])
		}
		// mpv keeps it too, so taking playback back from a remote is muted
		// the same; a new mpv gets it from ensureProc.
		if p.proc != nil {
			if _, err := p.proc.conn.command(ctx, "set_property", "mute", muted); err != nil && p.remote == nil {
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
