package player

import (
	"context"
	"strconv"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// syncNext makes mpv's playlist [current, next] for the queue as it is now, or
// plays its next track if playback waits for one.
func (p *Player) syncNext(ctx context.Context) {
	if p.takeUp(ctx) {
		return
	}
	next, _ := p.queue.Peek()
	if p.ahead.uid != next.UID && p.ahead.uid != p.queue.currentUID() {
		p.dropAhead()
	}
	if p.remote != nil && p.active {
		if p.dueNext != next.UID {
			p.remote.NextDue(0)
		}
		items, index, final := p.remoteQueue()
		p.remote.Load(items, index, -1, final)
		return
	}
	if !p.active {
		return
	}
	defer p.applyEnd(ctx)
	want, ok := p.queue.Peek()
	// The sleep timer's end of track stops mpv there instead of moving on.
	ok = ok && !p.stopsAtEnd() && !p.failing()
	if p.sleep.Mode == SleepAfterEntry && p.proc != nil {
		p.applyRepeat(ctx)
	}
	for uid := range p.streams {
		if uid != p.queue.currentUID() && (!ok || uid != want.UID) {
			delete(p.streams, uid)
		}
	}
	for uid, cancel := range p.probes {
		if _, kept := p.streams[uid]; !kept {
			cancel()
			delete(p.probes, uid)
		}
	}
	if p.fadeLinedUp() {
		if ok && want.UID == p.xf.uid && p.crossfadeNext() {
			return
		}
		p.stopFade()
	}
	if ok && p.nextEntry != 0 && want.UID == p.nextUID {
		return
	}
	if p.nextEntry != 0 {
		if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
			log.Warnf("mpv playlist-clear: %v", err)
		}
		p.nextEntry, p.nextUID = 0, 0
	}
	if !ok {
		return
	}
	st, resolved := p.stream(want.UID)
	if !resolved {
		p.prefetch(want)
		return
	}
	cur, _ := p.queue.Current()
	start, _ := trimmed(p.opts, st.Silence, joins(cur, want), false)
	start = p.pastIntro(want, start)
	// The current file may have ended meanwhile; plain "append" would leave mpv
	// idle then.
	id, err := p.loadfile(ctx, nil, want, st, "append-play", start)
	if err != nil {
		log.Warnf("prefetch next: %v", err)
		return
	}
	p.nextEntry, p.nextUID, p.nextStart = id, want.UID, start
	p.nextGain = p.appliedGain(want.Track, st)
}

// joins says the change from a to b stays gapless: neither a crossfade nor
// skipping silence cuts into one album.
func joins(a, b Item) bool {
	return sameAlbum(a.Track, b.Track)
}

// trimmed is the part of a file that plays when skipping silence: from
// start until end, 0 being the end of the file. A start or end that is one
// side of a gapless same-album change (joinsPrev, joinsNext) stays whole.
func trimmed(o Options, s loudness.Silence, joinsPrev, joinsNext bool) (start, end float64) {
	if o.SkipSilence && !joinsPrev {
		start = s.Start
	}
	if o.SkipSilence && !joinsNext {
		end = s.End
	}
	return start, end
}

// applyEnd ends the current file where skipping silence wants it to, which
// depends on the track after it, so it follows queue changes.
func (p *Player) applyEnd(ctx context.Context) {
	if p.remote != nil || !p.active || !p.loaded || p.proc == nil {
		return
	}
	want := p.trimEnd()
	if want == p.endAt {
		return
	}
	end := "none"
	if want > 0 {
		end = strconv.FormatFloat(want, 'f', 3, 64)
	}
	if _, err := p.cmd(ctx, "set_property", "file-local-options/end", end); err != nil {
		log.Warnf("mpv set end: %v", err)
		return
	}
	p.endAt = want
}

// trimEnd is where the current file should end, 0 being its end.
func (p *Player) trimEnd() float64 {
	cur, ok := p.queue.Current()
	if !ok {
		return 0
	}
	next, more := p.queue.Peek()
	_, end := trimmed(p.opts, p.streams[cur.UID].Silence, false, more && joins(cur, next))
	if at := p.outro(); at > 0 && (end == 0 || at < end) {
		end = at
	}
	return end
}

// playEnd is where the current track's music ends.
func (p *Player) playEnd() float64 {
	if p.endAt > 0 && p.endAt < p.dur {
		return p.endAt
	}
	return p.dur
}

// dueAhead is how long before the end of a track the next one is due.
const dueAhead = 60.0

// lastCall says that the next track is due soon, and asks once more for one
// that couldn't be resolved ahead.
func (p *Player) lastCall() {
	end := p.playEnd()
	if p.remote != nil {
		end = p.dur // it plays the whole file
	}
	if end <= 0 || end-p.pos > dueAhead || p.stopsAtEnd() {
		return
	}
	p.askHeld()
	cur, _ := p.queue.Current()
	next, ok := p.queue.Upcoming()
	if !ok {
		return
	}
	if p.dueNext != next.UID {
		p.tellDue(cur, next)
		p.dueNext = next.UID
		p.warmOfftopic(next)
		if p.remote != nil {
			p.remote.NextDue(next.UID)
		}
	}
	if p.remote != nil {
		return
	}
	if _, resolved := p.stream(next.UID); resolved || p.calledFor == cur.UID || p.resolving[next.UID] || p.isHeld(next) {
		return
	}
	p.calledFor = cur.UID
	p.lookup(next, source.Due)
}

// askHeld asks once, late in a track, for the held one that would follow it. An
// answer ends the hold and that one plays next; a refusal is not told again. It
// leaves the lookup of the next track alone.
func (p *Player) askHeld() {
	cur, _ := p.queue.Current()
	if p.remote != nil || cur.UID == p.askedDuring {
		return
	}
	p.askedDuring = cur.UID
	if it, ok := p.queue.heldBack(); ok {
		p.askFor(it)
	}
}

// askFor looks a held track up to learn whether its service answers again.
func (p *Player) askFor(it Item) {
	h, can := p.cfg.Resolver.(StreamHolder)
	if !can || !h.CanAsk(it.Track.Ref()) {
		return
	}
	go func() {
		st, err := p.resolve(source.WithUrgency(p.runCtx, source.Due), it)
		_ = p.do(p.runCtx, func(ctx context.Context) error {
			if err != nil {
				log.Debugf("ask again: %v", err)
				return nil
			}
			if st.Copy == nil {
				p.streamWorked(it)
			}
			if next, more := p.queue.Peek(); more && next.UID == it.UID && p.active {
				p.keepStream(it, st)
			}
			p.syncNext(ctx)
			return nil
		})
	}()
}

// dueLookup is the lookup lastCall started for the next track.
type dueLookup struct {
	uid    uint64
	cancel context.CancelFunc
}

// dropAhead ends that lookup: the track isn't next any more, or nothing plays.
func (p *Player) dropAhead() {
	if p.ahead.cancel == nil {
		return
	}
	p.ahead.cancel()
	p.ahead = dueLookup{}
	p.calledFor = 0
}

// tellDue names what plays, and the next track in the last minute before it;
// nothing once playback has stopped.
func (p *Player) tellDue(items ...Item) {
	p.dueNext = 0
	if p.remote != nil && len(items) < 2 {
		p.remote.NextDue(0)
	}
	t, ok := p.cfg.Resolver.(DueTeller)
	if !ok {
		return
	}
	refs := make([]source.Ref, len(items))
	for i, it := range items {
		refs[i] = p.streams[it.UID].track(it.Track).Ref() // a copy's, once known
	}
	t.StreamsDue(refs)
}

// prefetch resolves it off the loop and lines it up once that's done.
func (p *Player) prefetch(it Item) {
	if !p.isHeld(it) {
		p.lookup(it, source.Queued)
	}
}

// isHeld says that it is tried only when nothing else can play, and not ahead.
func (p *Player) isHeld(it Item) bool { return p.queue.held != nil && p.queue.held(it) }

func (p *Player) lookup(it Item, urgency source.Urgency) {
	if p.resolving[it.UID] {
		return
	}
	p.resolving[it.UID] = true
	lctx, cancel := context.WithCancel(source.WithUrgency(p.runCtx, urgency))
	if urgency == source.Due {
		p.ahead = dueLookup{it.UID, cancel}
	}
	go func() {
		defer cancel()
		st, err := p.resolve(lctx, it)
		_ = p.do(p.runCtx, func(ctx context.Context) error {
			delete(p.resolving, it.UID)
			outdated := p.outdated[it.UID]
			delete(p.outdated, it.UID)
			if lctx.Err() != nil {
				return nil
			}
			if urgency == source.Due {
				p.ahead = dueLookup{}
			}
			if outdated {
				p.lookup(it, urgency)
				return nil
			}
			if err != nil {
				log.Warnf("prefetch next: %v", err)
				if h, ok := p.cfg.Resolver.(StreamHolder); ok && urgency == source.Due && h.StreamFailed(it.Track.Ref(), err) {
					p.refusals[it.Track.Library] = err
					p.syncNext(ctx)
					p.maybeFeed()
				}
				return nil
			}
			// Also ahead of time: a stream of a track that isn't held shows the service works.
			if st.Copy == nil && (urgency == source.Due || !p.isHeld(it)) {
				p.streamWorked(it)
			}
			p.keepStream(it, st)
			if st.Copy != nil && p.dueNext == it.UID {
				cur, _ := p.queue.Current()
				p.tellDue(cur, it)
				p.dueNext = it.UID
			}
			p.syncNext(ctx)
			return nil
		})
	}()
}
