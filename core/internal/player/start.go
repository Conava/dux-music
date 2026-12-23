package player

import (
	"context"
	"errors"
	"fmt"

	"github.com/Conava/dux-music/core/internal/source"
)

// newQueue forgets what belonged to the queue being replaced.
func (p *Player) newQueue() {
	p.queueGen++
	p.feed, p.refeed = nil, false
	p.feedDropped = nil
	p.contMode, p.cleared = "", nil
	p.session, p.sessionUID = nil, 0
	clear(p.passed)
	p.toldPassed, p.toldAge = false, false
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
// alone.
func (p *Player) canStart(tracks []source.Track, start int) bool {
	skip := p.queue.skip
	if skip == nil {
		return true
	}
	from := max(start, 0)
	if start < 0 || p.queue.repeat == RepeatAll {
		from = 0
	}
	for _, t := range tracks[from:] {
		if !skip(Item{Track: t}) {
			return true
		}
	}
	return false
}

// Play replaces the queue with tracks and starts at index start.
func (p *Player) Play(ctx context.Context, tracks []source.Track, start int, origin Origin) error {
	if len(tracks) == 0 {
		return errors.New("nothing to play")
	}
	if start < 0 || start >= len(tracks) {
		return fmt.Errorf("index %d is out of range for %d tracks", start, len(tracks))
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(tracks, start) {
			return errNoneCanPlay
		}
		// Plain play is in order: only the shuffle entry points turn shuffle on.
		p.queue.SetShuffle(false)
		p.newQueue()
		p.queue.Replace(tracks, start, origin)
		p.pick()
		return p.loadCurrent(ctx, 0, true)
	})
}

// PlayShuffled replaces the queue with tracks in shuffled order and plays.
func (p *Player) PlayShuffled(ctx context.Context, tracks []source.Track, origin Origin) error {
	return p.shuffled(ctx, tracks, origin, true, false)
}

// QueueShuffled is PlayShuffled that leaves the first track loaded and paused.
func (p *Player) QueueShuffled(ctx context.Context, tracks []source.Track, origin Origin) error {
	return p.shuffled(ctx, tracks, origin, false, false)
}

// StageShuffled fills the queue like QueueShuffled but loads nothing: no
// stream is looked up until the first Play.
func (p *Player) StageShuffled(ctx context.Context, tracks []source.Track, origin Origin) error {
	return p.shuffled(ctx, tracks, origin, false, true)
}

func (p *Player) shuffled(ctx context.Context, tracks []source.Track, origin Origin, play, stage bool) error {
	if len(tracks) == 0 {
		return errors.New("nothing to play")
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(tracks, -1) {
			return errNoneCanPlay
		}
		p.queue.SetShuffle(true)
		p.newQueue()
		p.queue.Replace(tracks, -1, origin)
		if stage {
			return p.stageQueue(ctx)
		}
		return p.startQueue(ctx, play)
	})
}

// startQueue loads the queue's current item. open() only unpauses, never
// pauses, so without play the pause comes first, before a cached stream can
// start; Pause does the same while loading.
func (p *Player) startQueue(ctx context.Context, play bool) error {
	if !play {
		p.setProp(ctx, "pause", true)
	}
	return p.loadCurrent(ctx, 0, play)
}

// stageQueue leaves the queue's current item selected and stopped, as a
// restored queue is: Play loads it.
func (p *Player) stageQueue(ctx context.Context) error {
	p.stop(ctx)
	p.pos = 0
	p.publishQueue()
	p.publishStatus()
	p.markDirty()
	return nil
}

// everQueued says a queue was loaded at some point, now or earlier.
func (p *Player) everQueued() bool {
	p.started = p.started || p.queue.Len() > 0
	return p.started
}

// PlayFeed starts a queue from feed and keeps topping it up.
func (p *Player) PlayFeed(ctx context.Context, feed Feed, origin Origin) error {
	return p.fed(ctx, feed, origin, true, false)
}

// QueueFeed is PlayFeed that leaves the first track loaded and paused.
func (p *Player) QueueFeed(ctx context.Context, feed Feed, origin Origin) error {
	return p.fed(ctx, feed, origin, false, false)
}

// StageFeed is QueueFeed that loads nothing: no stream is looked up until the
// first Play.
func (p *Player) StageFeed(ctx context.Context, feed Feed, origin Origin) error {
	return p.fed(ctx, feed, origin, false, true)
}

func (p *Player) fed(ctx context.Context, feed Feed, origin Origin, play, stage bool) error {
	first, err := feed.Next(ctx, feedBatch)
	if err != nil {
		return err
	}
	if len(first) == 0 {
		return errors.New("nothing to play")
	}
	return p.doPlay(ctx, func(ctx context.Context) error {
		if !p.canStart(first, -1) {
			return errNoneCanPlay
		}
		p.queue.SetShuffle(false)
		p.newQueue()
		p.queue.Replace(first, -1, origin)
		p.queue.SetShuffle(true)
		p.feed = feed
		if stage {
			return p.stageQueue(ctx)
		}
		return p.startQueue(ctx, play)
	})
}
