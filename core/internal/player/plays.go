package player

import (
	"cmp"
	"slices"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
)

func (p *Player) resetPlay(pos float64) {
	p.heard, p.heardPos, p.counted, p.startedAt = 0, pos, false, time.Now()
}

// beginPlay starts a listen of uid at start, unless it goes on with one: a
// reload of the same item mid-track (mpv restart, new output, cast) is the
// same listen and must not count twice.
func (p *Player) beginPlay(uid uint64, start float64) {
	p.notePlayed(uid)
	if uid == p.playUID && start > 0 {
		p.heardPos = start
		return
	}
	p.playUID = uid
	p.resetPlay(start)
}

func (p *Player) countPlay(pos float64) {
	step := pos - p.heardPos
	p.heardPos = pos
	// Repeat one loops inside mpv without a new start-file.
	if p.counted && pos < maxHeardStep && step < -minCountedTrack/2 {
		p.resetPlay(pos)
		return
	}
	if !p.paused && step > 0 && step <= maxHeardStep {
		p.heard += step
	}
	it, ok := p.queue.Current()
	if p.counted || !ok || (p.dur > 0 && p.dur < minCountedTrack) {
		return
	}
	need := maxNeeded
	if p.dur > 0 {
		need = min(p.dur/2, maxNeeded)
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

// Thresholds for a play that counts, as Last.fm defines a scrobble: half the
// track or 4 minutes, for tracks of 30 seconds or more. Position steps
// above maxHeardStep are seeks, not listening.
const (
	minCountedTrack = 30.0
	maxNeeded       = 240.0
	maxHeardStep    = 3.0
)
