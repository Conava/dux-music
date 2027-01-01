package player

// Where playback goes. Features outside the player steer it only through
// this file (audio device and env, a Remote, restart), and only this file
// knows a crossfade runs a second mpv.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// restart replaces mpv (after a crash, or for a new environment) and resumes
// the current track where it was, paused or playing. A remote keeps playing.
func (p *Player) restart(ctx context.Context) error {
	p.dropProc()
	if err := p.ensureProc(ctx); err != nil {
		p.active = false
		// A receiver keeps playing.
		if p.remote == nil {
			p.haltListen(EndFailed)
		}
		return err
	}
	if !p.active || p.remote != nil {
		return nil
	}
	if err := p.reloadCurrent(ctx, p.pos, false); err != nil && !errors.Is(err, errLoading) {
		p.active = false
		p.haltListen(EndFailed)
		return err
	}
	return nil
}

func (p *Player) dropProc() {
	p.stopFade()
	p.dropGlide()
	p.dropRamp()
	if p.proc != nil {
		p.retire(p.proc)
	}
	p.proc = nil
	p.curEntry, p.nextEntry, p.nextUID = 0, 0, 0
}

// retire ends a backend without holding up the loop: an mpv that hangs takes
// two seconds to kill. Run waits for them before it returns.
func (p *Player) retire(proc *process) {
	proc.release()
	p.retiring.Go(proc.wait)
}

// AudioDevices returns mpv's audio-device-list; changes arrive as
// TopicAudioDevices events. While mpv is stopped for being idle, it is the
// list mpv last reported.
func (p *Player) AudioDevices(ctx context.Context) (json.RawMessage, error) {
	var list json.RawMessage
	err := p.do(ctx, func(ctx context.Context) error {
		if p.proc == nil && p.deviceList != nil {
			list = p.deviceList
			return nil
		}
		if err := p.ensureProc(ctx); err != nil {
			return err
		}
		if !p.devices {
			list = json.RawMessage("[]")
			return nil
		}
		var err error
		list, err = p.cmd(ctx, "get_property", "audio-device-list")
		return err
	})
	return list, err
}

// SetAudioOutput sends playback to an mpv audio device. A different env
// only reaches a new mpv, so mpv restarts and resumes where it was.
func (p *Player) SetAudioOutput(ctx context.Context, device string, env []string) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		p.audioDevice = device
		// A fading mpv would stay on the old device.
		p.stopFade()
		if p.proc == nil || slices.Equal(env, p.audioEnv) {
			p.audioEnv = env
			if p.proc != nil {
				p.setProp(ctx, "audio-device", device)
			}
			return nil
		}
		p.audioEnv = env
		return p.restart(ctx)
	})
}

// Remote plays the queue on another device (a cast receiver). While one is
// attached, mpv stays idle and every transport command goes to the remote.
// Its methods are called on the player loop and must not block.
type Remote interface {
	// Load plays items[index] from start seconds; items is the queue, cut
	// after the entry a stop rule ends at (final is then set: the remote
	// ends there and doesn't loop). start < 0 is a queue edit while
	// items[index] plays on.
	Load(items []Item, index int, start float64, final bool)
	SetPaused(paused bool)
	Seek(pos float64)
	SetVolume(level float64)
	// SetLoop mirrors repeat all: the remote starts over after the last item.
	SetLoop(on bool)
	// NextDue names the entry that starts within dueAhead, 0 for none: the
	// remote asks again for its stream if it couldn't get it ahead.
	NextDue(uid uint64)
	Stop()
}

// SetRemote hands playback to r at the current track and position, playing,
// or with r nil takes it back: local playback continues at the last
// reported position, playing when resume is set.
func (p *Player) SetRemote(ctx context.Context, r Remote, resume bool) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		if r == nil {
			if p.remote == nil {
				return nil
			}
			p.remote = nil
			p.active = false
			if !resume {
				p.haltListen(EndStopped)
				p.tellDue()
				p.publishStatus()
				return nil
			}
			return p.resume(ctx)
		}
		pos := p.pos
		if p.remote == nil {
			p.before.held = p.active || p.loading != nil
			p.before.paused = p.before.held && p.halted()
			p.castVolume = -1
			p.stop(ctx)
		}
		p.remote = r
		p.goOn = false
		if _, ok := p.queue.Current(); !ok {
			p.publishStatus()
			return nil
		}
		// The remote starts playing on load.
		p.paused = false
		return p.reloadCurrent(ctx, pos, false)
	})
}

// RemoteFailed takes playback back from a remote that never played: the song
// and position stay, playing or paused as before it was picked. When the cast
// had played on another device until then (played), paused decides instead. It
// doesn't wait for a stream being looked up.
func (p *Player) RemoteFailed(ctx context.Context, played, paused bool) error {
	return p.do(ctx, func(ctx context.Context) error {
		if p.remote == nil {
			return nil
		}
		held := p.before.held || played
		if !played {
			paused = p.before.paused
		}
		paused = paused || p.paused
		p.remote = nil
		p.active = false
		switch {
		case !held:
			p.haltListen(EndStopped)
			p.tellDue()
			p.publishStatus()
			return nil
		}
		start := p.resume
		if paused {
			start = p.cuePaused
		}
		if err := start(ctx); !errors.Is(err, errLoading) {
			return err
		}
		return nil
	})
}

// RemoteRanOut is the remote reporting that it stopped after the entry uid.
// It is honored only when a stop rule really ends the current entry: the cast
// ends stopped, the next track is lined up and the rule cleared, as on mpv.
// Otherwise the cast goes on.
func (p *Player) RemoteRanOut(ctx context.Context, uid uint64) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		if p.remote == nil || uid != p.queue.currentUID() || !p.stopsAtEnd() {
			return nil
		}
		_, more := p.queue.Peek()
		p.ended = !more
		p.placeAt(0, 0)
		p.endListen(EndPlayed)
		p.stop(ctx)
		p.finishAtStop()
		p.publishStatus()
		return nil
	})
}

// RemoteUpdate is what the remote reports: the queue entry it plays (0 when
// unknown), its position, whether it is paused and its volume (negative
// when unknown).
func (p *Player) RemoteUpdate(ctx context.Context, uid uint64, pos float64, paused bool, volume float64) error {
	return p.do(ctx, func(ctx context.Context) error {
		if p.remote == nil {
			return nil
		}
		if uid != p.queue.currentUID() && p.queue.Has(uid) {
			at, moved := p.queue.Index(), false
			// The receiver went on to what is next, past held tracks it lacks.
			next, _ := p.queue.Peek()
			if next.UID == uid {
				moved = p.queue.advanceTo(uid)
			} else {
				p.queue.selectUID(uid)
			}
			p.goOn = false
			// Near the end the receiver moved on by itself, else someone at it did.
			switch {
			case p.listen.Duration > 0 && p.listen.To >= p.listen.Duration-castEndSlack:
				p.turn = turnPlayed
			case next.UID != uid && p.queue.Index() < at:
				p.turn = turnPrevious
			default:
				p.turn = turnNext
			}
			if it, ok := p.queue.Current(); ok {
				p.tellDue(it)
				p.dur = it.Track.Duration
			}
			p.lastPos = -1
			p.beginPlay(uid, 0, 0)
			if moved {
				p.syncNext(ctx)
			}
			p.publishQueue()
		}
		p.paused = paused
		// Muting is a volume of 0 to a receiver.
		if volume > 0 || volume == 0 && !p.muted {
			p.castVolume = volume
		}
		p.pos = max(pos, 0)
		p.countPlay(p.pos)
		p.lastCall()
		if math.Abs(p.pos-p.lastPos) >= 1 {
			p.publishPosition()
		}
		p.publishStatus()
		return nil
	})
}

// remoteQueue is the queue the remote gets and the index it starts at: up to
// and including the entry a stop rule ends at, so the receiver ends there by
// itself. final says the queue was cut. With repeat all a rule behind the
// current track is reached again, so the queue wraps: current track to the
// end, then the start up to the entry.
func (p *Player) remoteQueue() (items []Item, index int, final bool) {
	items, index, final = p.cutAtStop()
	return p.unblocked(items, index, final)
}

// unblocked leaves out what a receiver must not move on to by itself.
func (p *Player) unblocked(items []Item, index int, final bool) ([]Item, int, bool) {
	if p.queue.blocked == nil {
		return items, index, final
	}
	out, at := make([]Item, 0, len(items)), index
	for i, it := range items {
		switch {
		case i == index:
			at = len(out)
		case p.queue.blocked(it):
			continue
		}
		out = append(out, it)
	}
	return out, at, final
}

// cutAtStop is the queue up to where a stop rule ends it.
func (p *Player) cutAtStop() (items []Item, index int, final bool) {
	items, index = p.queue.Items(), p.queue.Index()
	var stop uint64
	switch p.sleep.Mode {
	case SleepEndOfTrack:
		stop = p.queue.currentUID()
	case SleepAfterEntry:
		stop = p.sleep.Entry
	default:
		return items, index, false
	}
	cur := max(index, 0)
	for i := cur; i < len(items); i++ {
		if items[i].UID == stop {
			return items[:i+1], index, true
		}
	}
	if p.queue.Repeat() == RepeatAll && index >= 0 {
		for i := 0; i < cur; i++ {
			if items[i].UID == stop {
				return append(slices.Clone(items[cur:]), items[:i+1]...), 0, true
			}
		}
	}
	return items, index, false
}

func (p *Player) loadRemote(start float64) {
	p.active = true
	p.loaded = true
	p.dropSeek()
	p.placeAt(start, -1)
	p.beginPlay(p.queue.currentUID(), start, start)
	if it, ok := p.queue.Current(); ok {
		p.dur = it.Track.Duration
	}
	p.tellRepeat()
	items, index, final := p.remoteQueue()
	p.remote.Load(items, index, start, final)
	p.publishQueue()
	p.publishStatus()
}

// tellRepeat mirrors repeat to the remote.
func (p *Player) tellRepeat() {
	mode := p.queue.Repeat()
	p.remote.SetLoop(mode == RepeatAll)
	if r, ok := p.remote.(interface{ SetRepeatOne(on bool) }); ok {
		r.SetRepeatOne(mode == RepeatOne)
	}
}

// castEndSlack is how close to the end a receiver's last report counts as
// played out; it reports only every so often.
const castEndSlack = 10.0

// A crossfade runs a second mpv: fadeLead seconds early it comes up paused
// with the next track and a per-file fade-in, and the main mpv gets the
// fade-out. At the fade it becomes the main mpv while the old one plays out.
// afade uses stream timestamps, so both ramps are sample-accurate.
const fadeLead = 2.0

// fadeHead starts the second mpv this much early: it takes about that long
// from unpausing to sound (measured 55 ms behind the fade-out without it).
const fadeHead = 0.05

type fade struct {
	uid uint64
	// at is where in the old track the fade starts; length is its duration.
	// start is where the next track starts.
	at, length, start float64
	// gain is the next track's fallback, as appliedGain.
	gain float64
	// in is the mpv lined up with the next track (entry), until it takes
	// over; out is the old one playing out the fade after that.
	in, out *process
	entry   int64
	// skip is set when the second mpv couldn't start: this change of track
	// stays gapless.
	skip bool
}

// fadeLinedUp is a fade that hasn't started yet and still needs the next
// track to stay the same.
func (p *Player) fadeLinedUp() bool {
	return p.xf != nil && p.xf.out == nil && !p.xf.skip
}

// The old mpv of a running fade is done at its end-file (or exit); every
// other change of track or position stops the fade before that.
func (p *Player) fadeChans() (notify, exited <-chan struct{}) {
	if p.xf == nil || p.xf.out == nil {
		return nil, nil
	}
	return p.xf.out.conn.notify, p.xf.out.exited
}

// crossfadeNext says whether the change to the next track should fade; the
// built-in player always plays it gapless.
func (p *Player) crossfadeNext() bool {
	if p.opts.Crossfade <= 0 || p.builtin() || p.remote != nil || !p.active || !p.loaded || p.dur <= 0 || p.proc == nil ||
		p.queue.Repeat() == RepeatOne || p.stopsAtEnd() {
		return false
	}
	cur, ok := p.queue.Current()
	next, more := p.queue.Upcoming()
	if !ok || !more || next.UID == cur.UID {
		return false
	}
	return !joins(cur, next)
}

func sameAlbum(a, b source.Track) bool {
	if a.Library != b.Library || a.Album == source.UnknownAlbum || b.Album == source.UnknownAlbum {
		return false
	}
	if a.AlbumID != "" || b.AlbumID != "" {
		return a.AlbumID == b.AlbumID
	}
	return a.Album != "" && a.Album == b.Album && a.AlbumArtist == b.AlbumArtist
}

// crossfade follows the main mpv's position: it lines up a fade near the end
// of the track and starts it on time.
func (p *Player) crossfade() {
	if p.xf != nil {
		if p.xf.in != nil && p.pos >= p.xf.at-fadeHead {
			p.startFade()
		}
		return
	}
	n, end := p.opts.Crossfade, p.playEnd()
	if p.pos < end-n-fadeLead || !p.crossfadeNext() {
		return
	}
	next, _ := p.queue.Upcoming()
	// A fade longer than half the next track would run into its own end.
	if next.Track.Duration > 0 {
		n = min(n, next.Track.Duration/2)
	}
	if p.pos < end-n-fadeLead {
		return
	}
	// The fade-out has to reach mpv before it decodes that far.
	at := max(end-n, p.pos+1)
	if end-at < 1 {
		return
	}
	xf := &fade{uid: next.UID, at: at, length: end - at}
	p.xf = xf
	socket := p.cfg.Socket + ".2"
	if p.proc.socket == socket {
		socket = p.cfg.Socket
	}
	ctx, env, args, start := p.runCtx, p.audioEnv, p.mpvArgs, p.start
	go func() {
		proc, err := start(ctx, p.cfg.Binary, socket, args, env)
		if p.do(ctx, func(ctx context.Context) error { p.fadeReady(ctx, xf, proc, err); return nil }) != nil && proc != nil {
			proc.kill()
		}
	}()
}

func (p *Player) fadeReady(ctx context.Context, xf *fade, proc *process, err error) {
	if p.xf != xf {
		if proc != nil {
			p.retire(proc)
		}
		return
	}
	next, ok := p.queue.Peek()
	if err == nil && (!ok || next.UID != xf.uid || !p.crossfadeNext()) {
		err = fmt.Errorf("the next track changed")
	}
	if err == nil {
		err = p.lineUp(ctx, xf, proc, next)
	}
	if err != nil {
		log.Warnf("crossfade: %v; playing gapless", err)
		if proc != nil {
			p.retire(proc)
		}
		xf.skip = true
		p.syncNext(ctx)
		return
	}
	xf.in = proc
}

// lineUp loads next on proc, paused, and gives the main mpv its fade-out.
func (p *Player) lineUp(ctx context.Context, xf *fade, proc *process, next Item) error {
	logWarnings(ctx, proc)
	props := append(p.optionProps(), prop{"mute", p.mpvMuted()}, prop{"pause", true}, prop{"audio-device", p.audioDevice})
	for _, pr := range props {
		if pr.name == "audio-device" && p.audioDevice == "" {
			continue
		}
		if _, err := proc.conn.command(ctx, "set_property", pr.name, pr.value); err != nil {
			return fmt.Errorf("set %s: %w", pr.name, err)
		}
	}
	// After the options, as in ensureProc.
	p.observe(ctx, proc)
	st, ok := p.stream(next.UID)
	if !ok {
		return errors.New("the next track isn't resolved yet")
	}
	cur, _ := p.queue.Current()
	xf.start, _ = trimmed(p.opts, st.Silence, joins(cur, next), false)
	xf.start = p.pastIntro(next, xf.start)
	in := fmt.Sprintf("lavfi=[afade=t=in:curve=qsin:st=%.3f:d=%.3f]", xf.start, xf.length)
	entry, err := p.loadfile(ctx, proc, next, st, "replace", xf.start, fmt.Sprintf("af=%%%d%%%s", len(in), in))
	if err != nil {
		return err
	}
	// The main mpv must not move on to the next track by itself any more.
	if p.nextEntry != 0 {
		if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
			return err
		}
		p.nextEntry, p.nextUID = 0, 0
	}
	xf.entry, xf.gain = entry, p.appliedGain(next.Track, st)
	p.setProp(ctx, "af", fmt.Sprintf("lavfi=[afade=t=out:curve=qsin:st=%.3f:d=%.3f]", xf.at, xf.length))
	return nil
}

// startFade makes the lined-up mpv the main one and lets the old one fade
// out.
func (p *Player) startFade() {
	xf := p.xf
	xf.out, p.proc, xf.in = p.proc, xf.in, nil
	p.queue.advanceTo(xf.uid)
	p.goOn = false
	p.curEntry = xf.entry
	p.forcedEntry = 0
	p.nextEntry, p.nextUID = 0, 0
	p.dropGlide()
	p.gain, p.gainWritten = xf.gain, false
	p.placeAt(xf.start, -1)
	p.startAt, p.endAt = xf.start, 0
	p.turn = turnPlayed
	p.beginPlay(xf.uid, 0, xf.start)
	if it, ok := p.queue.Current(); ok {
		p.tellDue(it)
		p.dur = it.Track.Duration
	}
	p.loaded = false
	p.dropSeek()
	// What the new main mpv said while it waited (file loaded, duration). Its
	// pause was only for waiting, and its volume may be older than a change
	// made meanwhile.
	paused := p.paused
	for _, m := range p.proc.conn.takeEvents() {
		if m.Event != "property-change" || m.Name != "pause" && m.Name != "volume" {
			p.handle(m)
		}
	}
	ctx := context.Background()
	p.setProp(ctx, "pause", paused)
	p.syncNext(ctx)
	p.publishQueue()
	p.publishStatus()
}

// onFadeEvents ends the fade once the old mpv has played its track out.
func (p *Player) onFadeEvents() {
	for _, m := range p.xf.out.conn.takeEvents() {
		if m.Event == "end-file" || m.Event == "idle" {
			p.endFade()
			return
		}
	}
}

func (p *Player) endFade() {
	if p.xf != nil && p.xf.out != nil {
		p.retire(p.xf.out)
	}
	p.xf = nil
}

// stopFade ends any crossfade at once: a lined-up one is dropped and the
// main mpv loses its fade-out, a running one cuts the old track off.
func (p *Player) stopFade() {
	xf := p.xf
	if xf == nil {
		return
	}
	p.xf = nil
	if xf.in != nil {
		p.retire(xf.in)
		if p.proc != nil {
			p.setProp(context.Background(), "af", "")
		}
	}
	if xf.out != nil {
		p.retire(xf.out)
	}
}

// mirror sets a property on the other mpv of a crossfade too, so volume,
// mute, speed and pause act on both. The lined-up one stays paused.
func (p *Player) mirror(ctx context.Context, name string, value any) {
	if p.xf == nil {
		return
	}
	switch name {
	case "volume", "volume-max", "mute", "speed", "audio-pitch-correction", "replaygain", "gapless-audio", propGain:
	case "pause":
		if p.xf.out == nil {
			return
		}
	default:
		return
	}
	for _, proc := range []*process{p.xf.in, p.xf.out} {
		if proc == nil {
			continue
		}
		if _, err := proc.conn.command(ctx, "set_property", name, value); err != nil {
			log.Warnf("mpv set %s on the fading mpv: %v", name, err)
		}
	}
}
