package player

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Span is a part of a track without music, in seconds. VideoDuration is how
// long the track was when the part was marked, 0 when unknown.
type Span struct {
	Start, End, VideoDuration float64
}

const (
	offtopicTimeout = 15 * time.Second
	// minSpan is the shortest part worth a jump, and how close to the end one
	// has to reach to end the track there.
	minSpan  = 1.0
	spanTail = 1.5
	// durationSlack is how far apart the lengths may be for parts marked on
	// one to fit the other.
	durationSlack = 3.0
)

// offtopic is what is known about the parts to leave out of one queue item.
type offtopic struct {
	uid   uint64
	spans []Span
	// kept is the start of a part the user sought into, which plays; -1: none.
	kept float64
}

// usable is what may be cut from a track of dur seconds: in order, merged,
// and nothing at all when it adds up to more than half of the track.
func usable(spans []Span, dur float64) []Span {
	if dur <= 0 {
		return nil
	}
	sorted := slices.SortedFunc(slices.Values(spans), func(a, b Span) int { return cmp.Compare(a.Start, b.Start) })
	var out []Span
	total := 0.0
	for _, s := range sorted {
		if s.VideoDuration > 0 && math.Abs(s.VideoDuration-dur) > durationSlack {
			continue
		}
		s.End = min(s.End, dur)
		if s.Start < 0 || s.End-s.Start < minSpan {
			continue
		}
		if n := len(out); n > 0 && s.Start <= out[n-1].End {
			total += max(s.End-out[n-1].End, 0)
			out[n-1].End = max(out[n-1].End, s.End)
			continue
		}
		total += s.End - s.Start
		out = append(out, s)
	}
	if total > dur/2 {
		return nil
	}
	return out
}

// askOfftopic asks, off the loop, for the parts to leave out of the current
// item.
func (p *Player) askOfftopic(uid uint64) {
	if !p.opts.SkipOfftopic || p.cfg.Offtopic == nil || p.remote != nil || p.offtopic.uid == uid {
		return
	}
	it, ok := p.queue.Current()
	if !ok || it.UID != uid {
		return
	}
	p.offtopic = offtopic{uid: uid, kept: -1}
	p.lookUpOfftopic(it.Track, func(ctx context.Context, spans []Span) {
		if p.offtopic.uid != uid {
			return
		}
		p.offtopic.spans = spans
		p.applyEnd(ctx)
		if p.loaded && p.pendingSeek < 0 {
			p.skipOfftopic(ctx)
		}
	})
}

// warmOfftopic asks about the next track early, so the parts are known when
// it starts.
func (p *Player) warmOfftopic(it Item) {
	if p.opts.SkipOfftopic && p.cfg.Offtopic != nil && p.remote == nil {
		p.lookUpOfftopic(it.Track, func(ctx context.Context, spans []Span) {
			p.warmed = offtopic{uid: it.UID, spans: spans}
			// Already lined up to follow gapless: line it up again.
			if p.nextUID == it.UID && p.pastIntro(it, p.nextStart) != p.nextStart {
				if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
					log.Warnf("mpv playlist-clear: %v", err)
					return
				}
				p.nextEntry, p.nextUID = 0, 0
				p.syncNext(ctx)
			}
		})
	}
}

// pastIntro is where a track starts from the top: after an intro already
// known, so none of it is heard and no fade-in is jumped over.
func (p *Player) pastIntro(it Item, start float64) float64 {
	if p.warmed.uid != it.UID || !p.opts.SkipOfftopic || p.streams[it.UID].Copy != nil {
		return start
	}
	for _, s := range usable(p.warmed.spans, it.Track.Duration) {
		if s.Start <= start+minSpan && s.End > start && s.End < it.Track.Duration-spanTail {
			return s.End
		}
	}
	return start
}

func (p *Player) lookUpOfftopic(t source.Track, then func(context.Context, []Span)) {
	parent := p.runCtx
	go func() {
		ctx, cancel := context.WithTimeout(parent, offtopicTimeout)
		defer cancel()
		spans := p.cfg.Offtopic(ctx, t)
		if len(spans) == 0 {
			return
		}
		_ = p.do(parent, func(ctx context.Context) error { then(ctx, spans); return nil })
	}()
}

// cuts are the parts of the current item that get left out now.
func (p *Player) cuts() []Span {
	it, ok := p.queue.Current()
	if !ok || it.UID != p.offtopic.uid || !p.opts.SkipOfftopic || p.streams[it.UID].Copy != nil || p.remote != nil || p.noSeek {
		return nil
	}
	return usable(p.offtopic.spans, p.dur)
}

// outro is where the current track ends early because nothing with music
// follows; 0 when it doesn't.
func (p *Player) outro() float64 {
	spans := p.cuts()
	if len(spans) == 0 {
		return 0
	}
	last := spans[len(spans)-1]
	if last.End < p.dur-spanTail || last.Start <= 0 || last.Start == p.offtopic.kept {
		return 0
	}
	// An end behind the position would stop the track on the spot.
	if p.pos >= last.Start && p.endAt != last.Start {
		return 0
	}
	return last.Start
}

// skipOfftopic jumps to the end of the part playback is in.
func (p *Player) skipOfftopic(ctx context.Context) {
	if p.paused || !p.active {
		return
	}
	for _, s := range p.cuts() {
		if s.Start == p.offtopic.kept || p.pos < s.Start || p.pos >= s.End-minSpan/2 || s.End >= p.dur-spanTail {
			continue
		}
		// The jump is not listening.
		p.heardPos = s.End
		if err := p.seek(ctx, s.End, false, true); err != nil {
			log.Warnf("skip a part without music: %v", err)
		}
		return
	}
}

// musicStart is where the current track's music begins, past a skipped intro.
// Previous and a listen taken back to its start count from there.
func (p *Player) musicStart() float64 {
	if p.remote != nil {
		return 0
	}
	if cuts := p.cuts(); len(cuts) > 0 {
		s := cuts[0]
		// An intro that was sought into plays, so the track counts from the top.
		if s.Start == p.offtopic.kept {
			return 0
		}
		if s.Start <= p.startAt+minSpan && s.End < p.dur-spanTail {
			return max(p.startAt, s.End)
		}
	}
	return p.startAt
}

// keepSought lets a part play that the user seeks into, until a seek to
// somewhere else. A seek to the very start is a restart, not a wish to hear
// the intro.
func (p *Player) keepSought(ctx context.Context, to float64) {
	p.offtopic.kept = -1
	for _, s := range p.cuts() {
		if to > 0 && to >= s.Start && to < s.End {
			p.offtopic.kept = s.Start
		}
	}
	p.applyEnd(ctx)
}

// cutLength is how much of the current track gets left out.
func (p *Player) cutLength() (total float64) {
	for _, s := range p.cuts() {
		total += s.End - s.Start
	}
	return total
}
