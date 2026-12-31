package player

import (
	"context"
	"errors"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// radioFeed is what follows the seed of a radio, all in one batch.
type radioFeed struct {
	rest func(ctx context.Context) ([]source.Track, error)
	// skip is the entry a Next pressed before the batch arrived was to leave.
	skip uint64
}

func (f *radioFeed) Next(ctx context.Context, _ int) ([]source.Track, error) { return f.rest(ctx) }

// PlayRadio plays seed at once and queues the rest of its radio behind it when
// that arrives.
func (p *Player) PlayRadio(ctx context.Context, seed source.Track, origin Origin, rest func(ctx context.Context) ([]source.Track, error)) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		tracks := []source.Track{seed}
		if !p.canStart(tracks, 0, true) {
			return errNoneCanPlay
		}
		p.queue.SetShuffle(false)
		p.newQueue()
		p.queue.Replace(tracks, 0, origin)
		p.choose()
		p.feed = &radioFeed{rest: rest}
		return p.startQueue(ctx, 0, StartPlaying)
	})
}

// awaitsRadio notes a Next at the end of a queue whose radio is on its way.
func (p *Player) awaitsRadio() bool {
	radio, ok := p.feed.(*radioFeed)
	if !ok || p.queue.Index() < p.queue.Len()-1 {
		return false
	}
	radio.skip = p.queue.currentUID()
	return true
}

func (p *Player) forgetSkip() {
	if radio, ok := p.feed.(*radioFeed); ok {
		radio.skip = 0
	}
}

func (p *Player) takeRadio(ctx context.Context, radio *radioFeed, tracks []source.Track, err error) {
	p.feed = nil
	skip := radio.skip != 0 && radio.skip == p.queue.currentUID() && (p.active || p.loading != nil || p.waiting())
	tracks = slices.DeleteFunc(tracks, func(t source.Track) bool {
		return p.feedDropped[t.Library] || p.cfg.Blocked != nil && p.cfg.Blocked(Item{Track: t, Auto: true})
	})
	if len(tracks) == 0 {
		log.Warnf("radio: nothing to play after its first track: %v", err)
		p.cfg.Publish(TopicError, map[string]string{"message": "couldn't load the radio", "code": CodeNoRadio})
		if skip && p.cfg.Continue != nil {
			p.continueNow(ctx, nil)
			return
		}
		p.askAgain()
		return
	}
	p.queue.Grow(nil, tracks)
	if skip {
		moved, err := p.advance(ctx)
		if err != nil && !errors.Is(err, errLoading) {
			p.publishFailure(err)
		}
		if moved {
			return
		}
	}
	p.syncNext(ctx)
	p.publishQueue()
	p.publishStatus()
}
