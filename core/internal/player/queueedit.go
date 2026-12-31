package player

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Enqueue adds tracks to the end, or after the current track with next.
func (p *Player) Enqueue(ctx context.Context, tracks []source.Track, next bool) error {
	return p.EnqueueFrom(ctx, tracks, next, nil)
}

// EnqueueFrom is Enqueue for tracks queued from a place that is to be
// recorded with their listens.
func (p *Player) EnqueueFrom(ctx context.Context, tracks []source.Track, next bool, from *Origin) error {
	return p.do(ctx, func(ctx context.Context) error {
		if p.queue.Len() == 0 {
			p.endCleared()
		}
		last := p.queue.nextUID
		p.queue.Add(tracks, next)
		p.queue.queuedFrom(last, from)
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

// Insert puts tracks at queue index at, clamped; the current track keeps
// playing.
func (p *Player) Insert(ctx context.Context, tracks []source.Track, at int) error {
	return p.InsertFrom(ctx, tracks, at, nil)
}

// InsertFrom is Insert with an origin, as EnqueueFrom. Without one, a track
// that was removed comes back as it was; with one it is queued anew.
func (p *Player) InsertFrom(ctx context.Context, tracks []source.Track, at int, from *Origin) error {
	return p.do(ctx, func(ctx context.Context) error {
		if p.queue.Len() == 0 || p.undoesClear(tracks, at) {
			p.endCleared()
		}
		if from != nil {
			for _, t := range tracks {
				delete(p.queue.removed, t.Ref())
			}
		}
		// Those whose removal was a rejection are wanted after all.
		var back []removedItem
		for _, t := range tracks {
			if was, ok := p.queue.removed[t.Ref()]; ok && was.rejected {
				back = append(back, was)
			}
		}
		last := p.queue.nextUID
		p.queue.Insert(tracks, at)
		p.queue.queuedFrom(last, from)
		for _, was := range back {
			for i := range p.queue.items {
				if it := &p.queue.items[i]; it.UID > last && it.Track.Ref() == was.Track.Ref() {
					it.Told = false
				}
			}
			p.cfg.Publish(TopicTurnedDown, TurnedDown{Track: was.Track, Why: was.Why, Undone: true, Told: time.Now()})
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

func (p *Player) Remove(ctx context.Context, index int) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		var gone Item
		if items := p.queue.Items(); index >= 0 && index < len(items) {
			gone = items[index]
		}
		left, skipped := p.leftAtOnce()
		upcoming := index > p.queue.Index()
		wasCurrent, err := p.queue.Remove(index)
		if err != nil {
			return err
		}
		if (upcoming || wasCurrent && skipped && left.UID == gone.UID) && p.turnDown(gone) {
			// The item is out of the queue, so note it on what Undo restores from.
			was := p.queue.removed[gone.Track.Ref()]
			was.rejected, was.Told = true, true
			p.queue.removed[gone.Track.Ref()] = was
		}
		if wasCurrent {
			p.pos = 0
			p.turn = turnRemoved
		}
		if wasCurrent && (p.active || p.loading != nil) {
			if _, ok := p.queue.Current(); ok {
				return p.loadCurrentOrStop(ctx, p.startPending())
			}
			p.stop(ctx)
		}
		if p.queue.Len() == 0 {
			p.goOn = false
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

// DropLibrary removes the queued tracks of a library that no longer exists,
// and its share of a shuffle feed. A current track among them is replaced by
// the next remaining one, keeping play or pause; with none after it playback
// stops on the last remaining one.
func (p *Player) DropLibrary(ctx context.Context, lib string) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		if p.feedDropped == nil {
			p.feedDropped = map[string]bool{}
		}
		p.feedDropped[lib] = true
		p.dropFromFeed()
		removed, wasCurrent, noneAfter := p.queue.DropLibrary(lib)
		if !removed {
			return nil
		}
		if wasCurrent {
			p.pos = 0
			p.turn = turnRemoved
		}
		if wasCurrent && p.queue.Len() == 0 {
			p.stop(ctx)
			p.newQueue()
			p.queue.Clear()
		} else if wasCurrent && noneAfter {
			p.stop(ctx)
		} else if wasCurrent && (p.active || p.loading != nil) {
			// Show the drop before the next track resolves; a failed resolve must not hide it.
			p.publishQueue()
			p.publishStatus()
			return p.loadCurrentOrStop(ctx, p.startPending())
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

func (p *Player) Move(ctx context.Context, from, to int) error {
	return p.do(ctx, func(ctx context.Context) error {
		if err := p.queue.Move(from, to); err != nil {
			return err
		}
		p.syncNext(ctx)
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

func (p *Player) Jump(ctx context.Context, index int) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		left, skipped := p.leftAtOnce()
		undo := p.queue.undoJump()
		if err := p.queue.Jump(index); err != nil {
			return err
		}
		p.choose()
		p.forgetFailures()
		p.goOn = false
		p.forgetSkip()
		p.turn, p.restoredUID = turnPick, 0
		err := p.startQueue(ctx, 0, StartPlaying)
		if errors.Is(err, errNoneCanPlay) {
			// Refused before anything changed: the current track keeps playing.
			undo()
			return err
		}
		if skipped && p.queue.currentUID() != left.UID {
			p.turnDown(left)
		}
		return p.stopOnLoadError(ctx, err)
	})
}

// cleared is a queue's contMode before Clear (none for an emptied queue: the
// next one follows autoContinue) and the tracks Clear removed before and after
// the item kept.
type cleared struct {
	contMode      string
	kept          uint64
	before, after []source.Ref
}

// Clear empties the queue; with keepCurrent the current track stays and
// keeps playing. Either way it turns continuing off for this queue.
func (p *Player) Clear(ctx context.Context, keepCurrent bool) error {
	return p.do(ctx, func(ctx context.Context) error {
		if cur, ok := p.queue.Current(); ok && keepCurrent {
			p.noteCleared(cur.UID)
			p.contMode = ContinueOff
			// A refill or the rest of a list still being fetched is for the old queue.
			p.queueGen++
			p.feed, p.refeed = nil, false
			p.queue.KeepOnly(cur.UID)
			// Only the check of a library can still bring something.
			p.goOn = p.waiting() && len(p.checking) > 0
			p.syncNext(ctx)
			p.publishQueue()
			p.publishStatus()
			return nil
		}
		p.stop(ctx)
		p.pos = 0
		p.newQueue()
		p.contMode, p.cleared = ContinueOff, &cleared{}
		p.queue.Clear()
		p.publishQueue()
		p.publishStatus()
		return nil
	})
}

// noteCleared remembers what a Clear that keeps uid is about to remove. A
// second Clear with nothing to remove leaves the first one's Undo working.
func (p *Player) noteCleared(uid uint64) {
	if p.queue.Len() < 2 && p.cleared != nil {
		return
	}
	c := &cleared{contMode: p.contMode, kept: uid}
	at := p.queue.Index()
	for i, it := range p.queue.items {
		switch {
		case i < at:
			c.before = append(c.before, it.Track.Ref())
		case i > at:
			c.after = append(c.after, it.Track.Ref())
		}
	}
	p.cleared = c
}

// undoesClear says that inserting tracks at at completes the Undo of Clear:
// everything it removed is back around the item kept. Undo puts back those
// before it first; continuing then would find the queue at its end and refill
// it, so that waits for the ones after.
func (p *Player) undoesClear(tracks []source.Track, at int) bool {
	c := p.cleared
	if c == nil {
		return false
	}
	kept := slices.IndexFunc(p.queue.items, func(it Item) bool { return it.UID == c.kept })
	if kept < 0 {
		return false
	}
	refs := make([]source.Ref, len(tracks))
	for i, t := range tracks {
		refs[i] = t.Ref()
	}
	switch {
	case at == 0 && len(c.before) > 0 && slices.Equal(refs, c.before):
		c.before = nil
		return len(c.after) == 0
	case at == kept+1 && len(c.after) > 0 && slices.Equal(refs, c.after):
		c.after = nil
		return len(c.before) == 0
	}
	return false
}

// endCleared has the queue continue as before Clear turned that off: when it is
// undone, or when something is added to the empty queue.
func (p *Player) endCleared() {
	if p.cleared != nil {
		p.contMode, p.cleared = p.cleared.contMode, nil
	}
}
