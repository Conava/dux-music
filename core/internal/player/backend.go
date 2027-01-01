package player

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

func (p *Player) ensureProc(ctx context.Context) error {
	if p.proc != nil {
		return nil
	}
	proc, err := p.startBackend(ctx)
	if err != nil {
		p.procErr = err
		log.Warnf("playback unavailable: %v", err)
		return err
	}
	p.proc = proc
	p.procErr, p.noGain = nil, false
	backend := BackendMPV
	if proc.builtin {
		backend = BackendBuiltin
	}
	p.setBackend(backend)
	p.devices = proc.builtin || pipewireReachable()
	logWarnings(ctx, proc)
	p.applyOptions(ctx)
	p.applyRepeat(ctx)
	p.setProp(ctx, "mute", p.mpvMuted())
	// A new mpv isn't paused, and a load without play leaves the pause as it
	// finds it, also one whose stream was still being looked up.
	if p.paused && p.remote == nil {
		p.setProp(ctx, "pause", true)
	}
	if p.audioDevice != "" {
		p.setProp(ctx, "audio-device", p.audioDevice)
	}
	// Last: observing reports the current values, and a new mpv's defaults
	// (volume 100) must not reach the status.
	p.observe(ctx, proc)
	return nil
}

// preferred is the backend to try first: mpv when it is installed.
func (p *Player) preferred() string {
	if p.cfg.Backend == BackendBuiltin {
		return BackendBuiltin
	}
	if _, err := exec.LookPath(p.cfg.Binary); err != nil {
		return BackendBuiltin
	}
	return BackendMPV
}

// startBackend starts mpv, once more if it fails, and the built-in engine
// when mpv is missing or won't start. The choice is made again on every
// start, so installing or removing mpv takes effect at the next one.
func (p *Player) startBackend(ctx context.Context) (*process, error) {
	if p.preferred() == BackendMPV {
		p.mpvArgs = append(p.scriptProbe.args(ctx, p.cfg.Binary), p.cfg.ExtraArgs...)
		proc, err := p.start(ctx, p.cfg.Binary, p.cfg.Socket, p.mpvArgs, p.audioEnv)
		if err != nil && ctx.Err() == nil {
			log.Warnf("mpv: %v; starting it again", err)
			proc, err = p.start(ctx, p.cfg.Binary, p.cfg.Socket, p.mpvArgs, p.audioEnv)
		}
		if err == nil || ctx.Err() != nil {
			return proc, err
		}
		log.Warnf("mpv unavailable: %v; using the built-in player", err)
	}
	return startBuiltin(ctx, p.audioEnv)
}

// setBackend notes which backend plays; a change is logged, told to
// Config.OnBackend and published.
func (p *Player) setBackend(b string) {
	if b == p.backend {
		return
	}
	switch {
	case b == BackendMPV:
		log.Infof("using mpv")
	case p.cfg.Backend == BackendBuiltin:
		log.Infof("using the built-in player (DMUSIC_BACKEND=builtin)")
	default:
		log.Infof("using the built-in player (mpv is missing or doesn't start)")
	}
	if p.backend != "" {
		// Server streams were asked for in the old backend's formats.
		clear(p.streams)
	}
	p.backend = b
	p.onBuiltin.Store(b == BackendBuiltin)
	if p.cfg.OnBackend != nil {
		p.cfg.OnBackend(b)
	}
	p.cfg.Publish(TopicBackend, b)
	p.publishStatus()
}

func (p *Player) builtin() bool { return p.backend == BackendBuiltin }

// Builtin says the built-in engine plays; safe from any goroutine.
func (p *Player) Builtin() bool { return p.onBuiltin.Load() }

func (p *Player) backendName() string {
	if p.builtin() {
		return "the built-in player"
	}
	return "mpv"
}

// speed is what the backend plays at.
func (p *Player) speed() float64 { return max(cmp.Or(p.opts.Speed, 1), 0.5) }

func (p *Player) observe(ctx context.Context, proc *process) {
	props := []string{"pause", "time-pos", "duration", "volume", "seekable"}
	if !proc.builtin {
		props = append(props, "demuxer-cache-idle")
	}
	if p.devices {
		props = append(props, "audio-device-list")
	}
	for i, name := range props {
		if _, err := proc.conn.command(ctx, "observe_property", i+1, name); err != nil {
			log.Warnf("mpv observe %s: %v", name, err)
		}
	}
}

func logWarnings(ctx context.Context, proc *process) {
	// --no-terminal keeps mpv quiet, so its warnings (no audio output, a file it can't open) come over IPC
	if _, err := proc.conn.command(ctx, "request_log_messages", "warn"); err != nil {
		log.Warnf("mpv request_log_messages: %v", err)
	}
}

type prop struct {
	name  string
	value any
}

func (p *Player) optionProps() []prop {
	if p.volume > p.opts.VolumeMax {
		p.volume = p.opts.VolumeMax
	}
	props := []prop{{"volume-max", p.opts.VolumeMax}, {"gapless-audio", p.opts.Gapless}, {"replaygain", p.opts.ReplayGain},
		{"speed", p.speed()}}
	// An mpv started in the middle of a fade, a crossfade's second one, joins it.
	if gain := p.rampDB + p.sleepDB; gain != 0 && !p.noGain {
		props = append(props, prop{propGain, gain})
	}
	if !p.builtin() {
		props = append(props, prop{"audio-pitch-correction", p.opts.PreservePitch})
	}
	if !p.builtin() && p.opts.HTTPProxy != "" {
		props = append(props, prop{"http-proxy", p.opts.HTTPProxy})
	}
	volume := p.volume
	if p.systemTarget() {
		volume = 100
	}
	return append(props, prop{"volume", volume})
}

// system says volume and mute act on the system output. A remote has its
// own volume.
func (p *Player) system() bool { return p.systemTarget() && p.remote == nil }

// systemTarget says the same of playback on this computer, also while a remote
// plays: mpv then stays at 100, unmuted.
func (p *Player) systemTarget() bool {
	return p.opts.VolumeTarget == VolumeSystem && p.cfg.System != nil
}

// mpvMuted is the mute mpv gets: with the system target the output mutes.
func (p *Player) mpvMuted() bool { return p.muted && !p.systemTarget() }

func (p *Player) applyOptions(ctx context.Context) {
	for _, pr := range p.optionProps() {
		p.setProp(ctx, pr.name, pr.value)
	}
}

// Repeat one loops inside mpv, so the track repeats without a gap.
func (p *Player) applyRepeat(ctx context.Context) {
	p.setProp(ctx, "loop-file", p.loopFile())
}

func (p *Player) loopFile() string {
	if p.queue.Repeat() == RepeatOne && !p.stopsAtEnd() {
		return "inf"
	}
	return "no"
}

func (p *Player) onCrash(ctx context.Context) {
	var exit, conn error
	if p.proc != nil {
		exit = p.proc.exitErr
		if p.proc.conn != nil {
			conn = p.proc.conn.cause()
		}
	}
	log.Warnf("%s exited unexpectedly (exit: %v, connection: %v)", p.backendName(), exit, conn)

	now := time.Now()
	recent := p.restarts[:0]
	for _, t := range p.restarts {
		if now.Sub(t) < restartWindow {
			recent = append(recent, t)
		}
	}
	p.restarts = append(recent, now)
	if len(p.restarts) > maxRestarts {
		p.dropProc()
		p.procErr = fmt.Errorf("%s keeps crashing; giving up until the next command", p.backendName())
		p.restarts = nil
		p.active = false
		p.haltListen(EndFailed)
		p.publishFailure(p.procErr)
		p.publishStatus()
		return
	}

	if err := p.restart(ctx); err != nil {
		p.publishFailure(err)
		p.publishStatus()
		return
	}
	log.Infof("%s restarted", p.backendName())
}

func (p *Player) cmd(ctx context.Context, args ...any) (json.RawMessage, error) {
	if err := p.ensureProc(ctx); err != nil {
		return nil, err
	}
	out, err := p.proc.conn.command(ctx, args...)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		p.killIfHung(ctx)
	}
	return out, err
}

// killIfHung ends an mpv that ignores a second command as well. Its core can
// stall for good when the sound server goes away, and only a new process
// recovers; the exit then takes the crash path, which resumes the track.
func (p *Player) killIfHung(ctx context.Context) {
	if p.proc.builtin {
		return
	}
	if _, err := p.proc.conn.command(ctx, "get_property", "mpv-version"); !errors.Is(err, context.DeadlineExceeded) {
		return
	}
	log.Warnf("mpv stopped answering; replacing it")
	_ = p.proc.signal(os.Kill)
}

func (p *Player) setProp(ctx context.Context, name string, value any) {
	if err := p.trySetProp(ctx, name, value); err != nil {
		log.Warnf("%s set %s: %v", p.backendName(), name, err)
	}
}

// trySetProp is setProp for a command whose caller reports the failure.
func (p *Player) trySetProp(ctx context.Context, name string, value any) error {
	if v, ok := value.(bool); ok && name == "pause" && p.remote != nil {
		p.remote.SetPaused(v)
		p.paused = v
		return nil
	}
	if _, err := p.cmd(ctx, "set_property", name, value); err != nil {
		return err
	}
	p.mirror(ctx, name, value)
	// The reply goes out before the property-change event; set it now so
	// the status in this reply is already right.
	if v, ok := value.(bool); ok && name == "pause" && v != p.paused {
		p.paused = v
		// the position stood still while paused
		p.timePos = posStamp{}
		if p.loaded {
			p.publishPosition()
		}
		// Readers count on from a dated position, so the next time-pos goes
		// out at once.
		p.lastPos = -1
	}
	return nil
}
