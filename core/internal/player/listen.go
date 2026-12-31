package player

import (
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// TopicListen carries a Listen when it counts as a play, and again when it
// ends. A listen that never counted is published only if a second of it was
// heard. Not in the default subscription; the history follows it.
const TopicListen = "listen"

// TopicTurnedDown carries a TurnedDown. Not in the default subscription; the
// history follows it.
const TopicTurnedDown = "turnedDown"

// TurnedDown is a track auto-continue added that the user removed or left
// before a second of it was heard.
type TurnedDown struct {
	Track source.Track
	Why   *Why
	// Undone takes back a removal told before: the track is in the queue again.
	Undone bool
	// Told is as in Listen.
	Told time.Time
}

// How a listen began.
const (
	BeganPicked   = "picked"
	BeganAuto     = "auto"
	BeganNext     = "next"
	BeganPrevious = "previous"
	BeganRestored = "restored"
)

// How a listen ended.
const (
	EndPlayed   = "played"
	EndNext     = "next"
	EndPrevious = "previous"
	EndPick     = "pick"
	EndRemoved  = "removed"
	EndStopped  = "stopped"
	EndFailed   = "failed"
	EndQuit     = "quit"
)

// Listen is one time through a track, counted or not.
type Listen struct {
	// Seq tells the listens of one run of the player apart.
	Seq   uint64       `json:"seq"`
	Track source.Track `json:"track"`
	// Start is in unix seconds.
	Start int64 `json:"start"`
	// Heard is how many seconds were listened to; seeking past adds none.
	Heard float64 `json:"heard"`
	// From and To are the positions where it began and was last.
	From     float64 `json:"from"`
	To       float64 `json:"to"`
	Duration float64 `json:"duration"`
	Began    string  `json:"began"`
	// End is empty while the listen runs.
	End    string `json:"end,omitempty"`
	Origin Origin `json:"origin"`
	// Auto marks a track auto-continue chose, Added one the user queued by
	// hand.
	Auto    bool `json:"auto,omitempty"`
	Added   bool `json:"added,omitempty"`
	Shuffle bool `json:"shuffle,omitempty"`
	Cast    bool `json:"cast,omitempty"`
	// Why is set with Auto.
	Why     *Why `json:"why,omitempty"`
	Counted bool `json:"counted"`
	// Told is when it was published: what was told before the history was
	// deleted is not to be stored after.
	Told time.Time `json:"-"`
}

// turn is how the next change of track ends the running listen and begins
// the new one.
type turn struct{ end, began string }

var (
	turnPick     = turn{EndPick, BeganPicked}
	turnNext     = turn{EndNext, BeganNext}
	turnPrevious = turn{EndPrevious, BeganPrevious}
	turnPlayed   = turn{EndPlayed, BeganAuto}
	turnRemoved  = turn{EndRemoved, BeganAuto}
	turnFailed   = turn{EndFailed, BeganAuto}
)

// listening is the running listen.
type listening struct {
	Listen
	open bool
	// halt is how it ends if it isn't picked up again: stopped or failed.
	halt string
	// end is where the file ends, trimmed silence left out.
	end float64
}

// openListen starts the record of the queue's current item from position at.
func (p *Player) openListen(at float64) {
	restored := p.restoredUID
	p.restoredUID = 0
	it, ok := p.queue.Current()
	if !ok {
		return
	}
	began := p.turn.began
	if it.UID == restored {
		began = BeganRestored
	}
	origin := p.queue.Origin()
	if it.Origin != nil {
		origin = *it.Origin
	}
	p.listens++
	p.listen = listening{open: true, Listen: Listen{
		Seq: p.listens, Track: it.Track, Start: p.startedAt.Unix(), From: at, To: at, Duration: it.Track.Duration,
		Began: began, Origin: origin, Auto: it.Auto, Added: it.Added, Why: it.Why, Shuffle: p.queue.Shuffle(), Cast: p.remote != nil,
	}}
}

// endListen closes the running listen, if there is one. The same item then
// starts over, also from the middle.
func (p *Player) endListen(why string) {
	l := &p.listen
	if !l.open {
		return
	}
	l.open = false
	p.playUID = 0
	if l.halt != "" {
		why = l.halt
	}
	l.End = why
	// The last position reported is a little short of the end, and a crossfade
	// leaves early. An end of file far from it is a stream cut short.
	slack := p.opts.Crossfade + maxHeardStep
	if l.Cast {
		slack = castEndSlack
	}
	if why == EndPlayed && l.Duration > 0 && l.To >= l.end-slack {
		l.To = l.Duration
	}
	if l.Counted || p.heard >= 1 {
		p.publishListen()
	}
}

// leftAtOnce reports whether the current item is an auto one that is loading or
// playing and has not been heard.
func (p *Player) leftAtOnce() (Item, bool) {
	it, ok := p.queue.Current()
	return it, ok && it.Auto && !it.Heard && (p.loading != nil || p.listen.open && p.playUID == it.UID)
}

// turnDown tells it as turned down, unless it was heard or told before, and
// says whether it did.
func (p *Player) turnDown(it Item) bool {
	if !it.Auto || it.Heard || it.Told {
		return false
	}
	p.queue.mark(it.UID, func(q *Item) { q.Told = true })
	p.markDirty()
	p.cfg.Publish(TopicTurnedDown, TurnedDown{Track: it.Track, Why: it.Why, Told: time.Now()})
	return true
}

// haltListen keeps the listen open for a resume of the same item; why is how
// it ended if none comes.
func (p *Player) haltListen(why string) {
	if p.listen.open {
		p.listen.halt = why
	}
}

func (p *Player) publishListen() {
	l := p.listen.Listen
	l.Heard, l.Told = p.heard, time.Now()
	if l.Duration > 0 {
		l.Track.Duration = l.Duration
	}
	p.cfg.Publish(TopicListen, l)
}
