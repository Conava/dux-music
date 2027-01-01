package player

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func (p *Player) resetPlay(pos float64) {
	p.askedDuring = 0
	// A track that stands in says so as it starts.
	if p.playUID == p.queue.stoodIn {
		if passed, ok := p.queue.heldBack(); ok {
			p.tellPassed(passed.Track.Library)
		}
	}
	p.heard, p.heardPos, p.counted, p.startedAt = 0, pos, false, time.Now()
	p.castSeeking = false
}

// beginPlay starts a listen of uid with its file at position at, unless it
// goes on with one: a reload of the same item (mpv restart, new output, cast,
// resume) or a load of it mid-track (start is where it was asked from) is the
// same listen and must not count twice.
func (p *Player) beginPlay(uid uint64, start, at float64) {
	p.notePlayed(uid)
	p.askOfftopic(uid)
	reload := p.reloading == uid
	if uid == p.refused {
		p.refused = 0
	}
	p.reloading = 0
	if uid == p.playUID && (start > 0 || reload) {
		// A counted track taken back to its start while nothing played.
		if p.counted && start < p.musicStart()+maxHeardStep && p.heardPos-start > p.replayStep() {
			p.startOver(at, turnPrevious)
			return
		}
		p.heardPos = at
		p.listen.halt = ""
		p.listen.Cast = p.listen.Cast || p.remote != nil
		return
	}
	p.endListen(p.turn.end)
	p.playUID = uid
	p.resetPlay(at)
	p.openListen(at)
}

// startOver begins another listen of the running item: repeat one came round,
// or a counted track was taken back to its start.
func (p *Player) startOver(pos float64, t turn) {
	uid := p.playUID
	p.endListen(t.end)
	p.turn, p.playUID = t, uid
	p.resetPlay(pos)
	p.openListen(pos)
}

// replayStep is how far a counted track must be taken back to its start to be
// another listen: half the music of a short one.
func (p *Player) replayStep() float64 {
	if p.dur > 0 {
		return min((p.dur-p.cutLength())/2, maxReplayStep)
	}
	return maxReplayStep
}

func (p *Player) countPlay(pos float64) {
	prev := p.heardPos
	step := pos - prev
	p.heardPos = pos
	// Repeat one loops inside mpv without a new start-file, and a receiver
	// repeating a queue of one never changes its entry. A receiver's reports
	// are sparse and jitter, and one can show the player's own seek.
	end := p.playEnd()
	loops, slack, jumped := p.queue.Repeat() == RepeatOne, maxHeardStep, true
	if p.remote != nil {
		sought := p.castSeeking && math.Abs(pos-p.castSeek) <= castEndSlack
		p.castSeeking = p.castSeeking && !sought
		loops = loops || p.queue.Repeat() == RepeatAll && p.queue.Len() == 1
		slack = castEndSlack
		jumped = !sought && -step >= end/2
	}
	from := p.musicStart()
	if step < 0 && pos < from+slack {
		switch {
		case loops && jumped && end > 0 && prev >= end-slack:
			p.startOver(pos, turnPlayed)
			return
		case p.counted && pos < from+maxHeardStep && step < -p.replayStep():
			p.startOver(pos, turnPrevious)
			return
		}
	}
	if !p.paused && step > 0 && step <= maxHeardStep {
		// The listen starts when it is first heard, which may be hours after
		// its track was loaded paused.
		if p.heard == 0 {
			p.startedAt = time.Now()
			p.listen.Start = p.startedAt.Unix()
		}
		silent := p.heard < 1
		p.heard += step
		if silent && p.heard >= 1 {
			p.sounded()
		}
		if p.heard >= 1 {
			if it, ok := p.queue.Current(); ok && it.Auto && !it.Heard && it.UID == p.playUID {
				p.queue.mark(it.UID, func(q *Item) { q.Heard = true })
				p.markDirty()
			}
		}
	}
	if p.listen.open {
		p.listen.To, p.listen.end = pos, p.playEnd()
		if p.dur > 0 {
			p.listen.Duration = p.dur
		}
	}
	it, ok := p.queue.Current()
	if p.counted || !ok {
		return
	}
	need := maxNeeded
	if p.dur > 0 {
		need = min((p.dur-p.cutLength())/2, maxNeeded)
	}
	if p.heard < need {
		return
	}
	p.counted = true
	t := it.Track
	if p.dur > 0 {
		t.Duration = p.dur
	}
	p.cfg.Publish(TopicPlayed, Played{Track: t, PlayedAt: p.startedAt.Unix()})
	if p.listen.open {
		p.listen.Counted = true
		p.publishListen()
	}
}

// sessionMax bounds the session tracks that seed a continue.
const sessionMax = 200

// noteSession adds the queue items put in since the last call to the
// session, in the order they were added; a track already there moves to the
// newest end.
func (p *Player) noteSession() {
	var added []Item
	for _, it := range p.queue.items {
		if it.UID > p.sessionUID {
			added = append(added, it)
		}
	}
	if len(added) == 0 {
		return
	}
	slices.SortFunc(added, func(a, b Item) int { return cmp.Compare(a.UID, b.UID) })
	p.sessionUID = added[len(added)-1].UID
	for _, it := range added[max(0, len(added)-sessionMax):] {
		r := it.Track.Ref()
		p.session = slices.DeleteFunc(p.session, func(t source.Track) bool { return t.Ref() == r })
		p.session = append(p.session, it.Track)
	}
	p.session = p.session[max(0, len(p.session)-sessionMax):]
}

// notePlayed moves uid's track to the session's newest end, so the newest
// seeds are the tracks played last, also while shuffled.
func (p *Player) notePlayed(uid uint64) {
	p.noteSession()
	i := slices.IndexFunc(p.queue.items, func(it Item) bool { return it.UID == uid })
	if i < 0 {
		return
	}
	t := p.queue.items[i].Track
	p.session = slices.DeleteFunc(p.session, func(s source.Track) bool { return s.Ref() == t.Ref() })
	p.session = append(p.session, t)[max(0, len(p.session)+1-sessionMax):]
}

// A play counts at half the track or 4 minutes. Position steps above
// maxHeardStep are seeks, not listening.
const (
	maxNeeded     = 240.0
	maxHeardStep  = 3.0
	maxReplayStep = 15.0
)
