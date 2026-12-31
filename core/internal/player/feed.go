package player

import (
	"context"
	"errors"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Feed hands out more tracks for a queue that grows as it plays (a shuffle
// over whole libraries). An empty result ends it.
type Feed interface {
	Next(ctx context.Context, n int) ([]source.Track, error)
}

// libraryDropper is a feed that can stop drawing from a removed library.
type libraryDropper interface {
	DropLibrary(lib string)
}

// dropFromFeed keeps the feed from drawing on the libraries removed so far.
func (p *Player) dropFromFeed() {
	d, ok := p.feed.(libraryDropper)
	if !ok {
		return
	}
	for lib := range p.feedDropped {
		d.DropLibrary(lib)
	}
}

// maybeFeed refills a feed queue that runs low. The fetch may hit the
// network, so it runs off the loop and hands its tracks back through do.
// Nothing is asked for while a fetch runs, so each one that ends without
// adding tracks has to call this again.
func (p *Player) maybeFeed() {
	if p.failing() && !p.waiting() {
		return // what comes may fail as well: ranOut asks, a few times only
	}
	if p.feed == nil && p.refeed && p.cfg.Refeed != nil && !p.feeding {
		p.refill()
		return
	}
	if p.feed == nil {
		p.maybeContinue()
	}
	low := p.queue.Len()-p.queue.Index()-1 <= feedLow || p.waiting() && p.onlyHeld()
	if p.feed == nil || p.feeding || !low {
		return
	}
	p.feeding = true
	feed := p.feed
	go func() {
		tracks, err := feed.Next(p.runCtx, feedBatch)
		_ = p.do(p.runCtx, func(ctx context.Context) error {
			p.feeding = false
			if p.feed != feed {
				p.askAgain()
				return nil
			}
			if radio, ok := feed.(*radioFeed); ok {
				p.takeRadio(ctx, radio, tracks, err)
				return nil
			}
			if err != nil {
				// A library didn't answer.
				log.Warnf("shuffle refill: %v", err)
				p.broughtNothing(err)
				return nil
			}
			if len(tracks) == 0 {
				p.feed = nil
				p.askAgain()
				return nil
			}
			tracks = slices.DeleteFunc(tracks, func(t source.Track) bool { return p.feedDropped[t.Library] })
			if len(tracks) == 0 {
				p.broughtNothing(errors.New("the shuffle has nothing left to play"))
				return nil
			}
			p.queue.Extend(tracks)
			p.syncNext(ctx)
			// More held ones don't end the wait, and more would be fetched.
			if p.waiting() && p.onlyHeld() {
				p.goOn = false
			}
			p.publishQueue()
			p.publishStatus()
			return nil
		})
	}()
}

// refill rebuilds the feed of a restored queue, off the loop.
func (p *Player) refill() {
	p.feeding = true
	origin := p.queue.Origin()
	go func() {
		feed, err := p.cfg.Refeed(p.runCtx, origin)
		_ = p.do(p.runCtx, func(context.Context) error {
			p.feeding = false
			if p.refeed {
				p.refeed = false
				if err != nil {
					log.Warnf("continue the shuffle: %v", err)
				} else {
					p.feed = feed
					p.dropFromFeed()
				}
			}
			p.askAgain()
			return nil
		})
	}()
}

const (
	feedBatch = 100
	// The feed refills once this few tracks are left after the current one.
	feedLow = 20
)
