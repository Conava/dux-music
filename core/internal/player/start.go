package player

import (
	"context"
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// newQueue forgets what belonged to the queue being replaced.
func (p *Player) newQueue() {
	p.queueGen++
	p.feed, p.refeed = nil, false
	p.feedDropped = nil
	p.contMode, p.cleared = "", nil
	p.goOn, p.more = false, moreTimer{}
	p.session, p.sessionUID = nil, 0
	p.forgetFailures()
	p.toldAge = false
	p.turn = turnPick
	p.clearEnded()
}

// clearEnded forgets that the queue played out and publishes the status.
func (p *Player) clearEnded() {
	if !p.ended {
		return
	}
	p.ended = false
	p.publishStatus()
}

var errNoneCanPlay = errors.New("none of the remaining tracks can play right now")

// canStart says whether a new list would play from start (-1: a random
// item) with the rule loadCurrent uses, so a refused play leaves the queue
// alone. chosen says the user asked for that track by name.
func (p *Player) canStart(tracks []source.Track, start int, chosen bool) bool {
	from := max(start, 0)
	if start < 0 || p.queue.repeat == RepeatAll {
		from = 0
	}
	for i, t := range tracks[from:] {
		it := Item{Track: t}
		if chosen && from+i == start {
			if p.queue.skip == nil || !p.queue.skip(it) {
				return true
			}
		} else if !p.queue.cantPlay(it) {
			return true
		}
	}
	return false
}

// Play replaces the queue with tracks and starts at index start.
func (p *Player) Play(ctx context.Context, tracks []source.Track, start int, origin Origin) error {
	return p.PlayFrom(ctx, tracks, start, 0, origin)
}

// PlayFrom is Play starting position seconds into that track.
func (p *Player) PlayFrom(ctx context.Context, tracks []source.Track, start int, position float64, origin Origin) error {
	if len(tracks) == 0 {
		return errors.New("nothing to play")
	}
	named := start != FromTop
	if !named {
		start = 0
	}
	if start < 0 || start >= len(tracks) {
		return fmt.Errorf("index %d is out of range for %d tracks", start, len(tracks))
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(tracks, start, named) {
			return errNoneCanPlay
		}
		// Plain play is in order: only the shuffle entry points turn shuffle on.
		p.queue.SetShuffle(false)
		p.newQueue()
		p.queue.Replace(tracks, start, origin)
		if named {
			p.choose()
		} else {
			p.pick()
		}
		return p.startQueue(ctx, max(position, 0), StartPlaying)
	})
}

// StartMode is how far a new shuffled or fed queue is started.
type StartMode int

const (
	StartPlaying StartMode = iota
	// StartPaused loads the first track and leaves it paused.
	StartPaused
	// StartStaged loads nothing: no stream is looked up until the first Play.
	StartStaged
)

// PlayShuffled replaces the queue with tracks in shuffled order.
func (p *Player) PlayShuffled(ctx context.Context, tracks []source.Track, origin Origin, mode StartMode) error {
	if len(tracks) == 0 {
		return errors.New("nothing to play")
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(tracks, -1, false) {
			return errNoneCanPlay
		}
		p.queue.SetShuffle(true)
		p.newQueue()
		p.queue.Replace(tracks, -1, origin)
		return p.startQueue(ctx, 0, mode)
	})
}

// PlayFeed starts a shuffled queue from feed and keeps topping it up.
func (p *Player) PlayFeed(ctx context.Context, feed Feed, origin Origin, mode StartMode) error {
	first, err := feed.Next(ctx, feedBatch)
	if err != nil {
		return err
	}
	if len(first) == 0 {
		return errors.New("nothing to play")
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(first, -1, false) {
			return errNoneCanPlay
		}
		p.queue.SetShuffle(false)
		p.newQueue()
		p.queue.Replace(first, -1, origin)
		p.queue.SetShuffle(true)
		p.feed = feed
		return p.startQueue(ctx, 0, mode)
	})
}

// startQueue starts the queue's current item from position. A staged one is left selected and
// stopped, as a restored queue is: Play loads it. open() only unpauses, never
// pauses, so a paused start pauses first, before a cached stream can start;
// Pause does the same while loading.
func (p *Player) startQueue(ctx context.Context, position float64, mode StartMode) error {
	if mode == StartPlaying && !p.mayStart(ctx) {
		mode = StartPaused
	}
	switch mode {
	case StartStaged:
		p.endListen(EndPick)
		p.stop(ctx)
		p.pos = 0
		p.publishQueue()
		p.publishStatus()
		p.markDirty()
		return nil
	case StartPaused:
		p.setProp(ctx, "pause", true)
	}
	return p.loadCurrent(ctx, position, mode == StartPlaying)
}

// everQueued says a queue was loaded at some point, now or earlier.
func (p *Player) everQueued() bool {
	p.started = p.started || p.queue.Len() > 0
	return p.started
}
