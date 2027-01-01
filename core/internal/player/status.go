package player

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

// Snapshot calls fn on the loop with the current status and queue, so no
// event the loop publishes afterwards can arrive before what fn sends.
func (p *Player) Snapshot(ctx context.Context, fn func(Status, QueueSnapshot)) error {
	return p.do(ctx, func(context.Context) error {
		fn(p.status(), p.queueSnapshot())
		return nil
	})
}

func (p *Player) Status(ctx context.Context) (Status, error) {
	var st Status
	err := p.do(ctx, func(context.Context) error {
		st = p.status()
		return nil
	})
	return st, err
}

func (p *Player) Queue(ctx context.Context) (QueueSnapshot, error) {
	var q QueueSnapshot
	err := p.do(ctx, func(context.Context) error {
		q = p.queueSnapshot()
		return nil
	})
	return q, err
}

func (p *Player) status() Status {
	st := Status{
		State:  StateStopped,
		Volume: p.shownVolume(),
		Muted:  p.muted,

		VolumeTarget: VolumeApp,
		SystemVolume: p.cfg.System != nil,
		Sleep:        p.sleep,
		Index:        p.queue.Index(),
		Length:       p.queue.Len(),
		Shuffle:      p.queue.Shuffle(),
		Repeat:       p.queue.Repeat(),

		Continuing: p.cfg.Continue != nil && p.continueMode() != "",
		Ended:      p.ended && !p.waiting(),
		Fresh:      !p.everQueued(),
		Casting:    p.remote != nil,

		Backend:          p.backend,
		CanCrossfade:     !p.builtin(),
		CanRoute:         !p.builtin(),
		CanPreservePitch: !p.builtin(),
		Speed:            p.speed(),
		VolumeMax:        p.opts.VolumeMax,
		Seekable:         !p.noSeek || p.remote != nil,
		CanFade:          !p.noGain,
	}
	if p.remote != nil {
		st.Speed = remoteSpeed
	}
	if p.system() {
		st.Volume, st.Muted, st.VolumeTarget = p.sysVolume, p.sysMuted, VolumeSystem
	}
	if p.procErr != nil {
		st.Error = p.procErr.Error()
	}
	if it, ok := p.queue.Current(); ok {
		t := it.Track
		st.Track = &t
		st.Duration = t.Duration
	}
	if !p.active && p.loading == nil && !p.waiting() {
		st.Position = p.pos
		return st
	}
	if it, ok := p.queue.Current(); ok && p.remote == nil {
		if s, kept := p.streams[it.UID]; kept {
			st.PlaysFrom = s.track(it.Track).Library
		}
	}
	st.State = StatePlaying
	st.Waiting = p.waiting()
	st.Loading = p.loading != nil || st.Waiting
	if p.halted() {
		st.State = StatePaused
	}
	st.Position = p.pos
	if p.dur > 0 {
		st.Duration = p.dur
	}
	if st.State == StatePlaying && !st.Loading && p.remote == nil && p.timePos.pos == p.pos && time.Since(p.timePos.at) < posFresh {
		st.At = p.timePos.at.UnixMilli()
	}
	return st
}

// remoteSpeed is what a receiver plays at, whatever speed is saved.
const remoteSpeed = 1.0

// placeAt sets where playback starts or stands, which no earlier time-pos dates.
func (p *Player) placeAt(pos, last float64) {
	p.pos, p.lastPos = pos, last
	p.timePos = posStamp{}
}

// posFresh is how long after its arrival a time-pos still dates the position;
// both backends report at least four times a second while playing.
const posFresh = 2 * time.Second

// posStamp is a time-pos and when it arrived. The zero value dates nothing.
type posStamp struct {
	pos float64
	at  time.Time
}

func (p *Player) queueSnapshot() QueueSnapshot {
	return QueueSnapshot{Index: p.queue.Index(), Items: p.queue.Items(), Origin: p.queue.Origin(),
		Shuffle: p.queue.Shuffle(), Repeat: p.queue.Repeat(), Blocked: p.queue.blocked}
}

func (p *Player) publishStatus() {
	st := p.status()
	if reflect.DeepEqual(st, p.published) {
		return
	}
	p.published = st
	p.cfg.Publish(TopicStatus, st)
	p.markDirty()
}

// ruleGone says the stop rule's entry left the queue, or lies behind the
// current track where it can't fire any more (repeat all comes back to it).
func (p *Player) ruleGone(uid uint64) bool {
	if !p.queue.Has(uid) {
		return true
	}
	if p.queue.Repeat() == RepeatAll {
		return false
	}
	for i, it := range p.queue.items {
		if it.UID == uid {
			return i < p.queue.Index()
		}
	}
	return false
}

func (p *Player) publishQueue() {
	if p.sleep.Mode == SleepAfterEntry && p.ruleGone(p.sleep.Entry) {
		p.setSleep(Sleep{Mode: SleepOff})
		if p.proc != nil {
			p.applyRepeat(context.Background())
		}
		p.publishStatus()
	}
	// Whatever took the listen's item out of the queue ends it.
	if p.listen.open && !p.queue.Has(p.playUID) {
		p.endListen(EndRemoved)
	}
	p.noteSession()
	snap := p.queueSnapshot()
	// A func never compares equal, so it stays out of the comparison.
	same := snap
	same.Blocked = nil
	if !reflect.DeepEqual(same, p.publishedQueue) {
		p.publishedQueue = same
		p.cfg.Publish(TopicQueue, snap)
	}
	p.markDirty()
	p.maybeFeed()
}

func (p *Player) publishPosition() {
	p.lastPos = p.pos
	pos := Position{Position: p.pos, Duration: p.dur, Playing: p.active && p.loaded && !p.paused,
		Speed: p.speed(), At: time.Now().UnixMilli()}
	if p.remote != nil {
		pos.Speed = remoteSpeed
	}
	p.cfg.Publish(TopicPosition, pos)
}

// publishFailure is publishError that keeps the code of a failure the UI
// words itself.
func (p *Player) publishFailure(err error) {
	code := CodeNoOutput
	var coded errorCoder
	switch {
	case errors.As(err, &coded):
		code = coded.ErrorCode()
	case !errors.Is(err, errNoSound):
		p.publishError(err.Error())
		return
	}
	log.Warnf("playback: %v", err)
	e := map[string]string{"message": err.Error(), "code": code}
	if library := namedLibrary(err); library != "" {
		e["library"] = library
	}
	p.cfg.Publish(TopicError, e)
}

// errorCoder is an error that names itself for the UI (source.CodeError).
type errorCoder interface{ ErrorCode() string }

func (p *Player) publishError(msg string) {
	log.Warnf("playback: %s", msg)
	p.cfg.Publish(TopicError, map[string]string{"message": msg})
}
