package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func (c *Cache) enqueue(tracks []source.Track, sync bool) {
	have := map[string]map[string]bool{}
	for _, t := range tracks {
		if have[t.Library] == nil {
			have[t.Library] = c.cachedIDs(t.Library)
		}
	}
	var added []source.Ref
	c.mu.Lock()
	for _, t := range tracks {
		ref := t.Ref()
		// A rule that went while its tracks were being listed wants none of them.
		if c.queued[ref] || c.excluded[ref] || (sync && (c.full || time.Since(c.givenUp[ref]) < source.AgeRetryAfter || !c.wanted[ref])) || have[ref.Library][ref.ID] {
			continue
		}
		c.queued[ref] = true
		c.queue = append(c.queue, job{track: t, sync: sync})
		added = append(added, ref)
	}
	c.mu.Unlock()
	c.touch(added...)
	if len(added) > 0 {
		c.wakeDownloads()
	}
}

// Start runs the downloads, the prefetch and the measuring in the
// background until Close.
func (c *Cache) Start() {
	old := &loudness.Loop{Meter: c.cfg.Meter, Pending: c.pendingSilence, Save: c.saveSilence, Spawn: c.Spawn}
	old.Start(c.ctx)
	c.Spawn(func() { c.findBroken(c.ctx) })
	c.Spawn(func() { c.runPrefetch(c.ctx) })
	c.Spawn(func() { c.run(c.ctx) })
	c.Spawn(func() { c.recheckLoop(c.ctx) })
}

// run downloads queued tracks one at a time until ctx ends. Those that have to
// wait for their service stay queued, and the others go first.
func (c *Cache) run(ctx context.Context) {
	for {
		jctx, cancel := context.WithCancel(source.WithUrgency(ctx, source.Download))
		j, ok := c.take(ctx, cancel)
		c.noteWaiting(ctx)
		if !ok {
			cancel()
			if !c.await(ctx) {
				return
			}
			continue
		}
		c.touch(j.track.Ref())
		err := c.fetch(jctx, j)
		if !c.cfg.Libraries.Gated(j.track.Library) {
			err = source.Unreachable(err)
		}
		later := false
		if jctx.Err() == nil {
			c.board.Tried(j.track.Ref(), err)
		}
		if err != nil && jctx.Err() == nil {
			out, away := c.away(j.track.Ref(), err)
			if out {
				err = fmt.Errorf("%w: %v", errKeepsFailing, err)
			}
			later = away && !out || c.board.Later(j.track.Ref(), err)
			if code, _ := c.board.Waits(j.track.Ref()); !later || code != "" {
				log.Warnf("cache %q: %v", j.track.Title, err)
			}
		}
		if err != nil && !later && jctx.Err() == nil {
			c.skip(ctx, j.track.Ref(), err)
			if j.sync {
				c.missed(j.track, err)
			}
		}
		if source.AgeBlocked(err) {
			c.giveUp(ctx, j.track.Ref())
		}
		c.mu.Lock()
		if later && jctx.Err() == nil {
			c.queue = append(c.queue, j)
		} else if c.stopped && err != nil && c.queued[j.track.Ref()] && (!j.sync || c.wanted[j.track.Ref()]) {
			c.queue = slices.Insert(c.queue, 0, j)
		} else {
			delete(c.queued, j.track.Ref())
			c.board.Forget(j.track.Ref())
			c.tally.Forget(j.track.Ref())
		}
		if err == nil {
			delete(c.misses, j.track.Ref())
		}
		c.current, c.cancel, c.stopped = nil, nil, false
		c.mu.Unlock()
		cancel()
		c.touch(j.track.Ref())
		c.changed()
		if ctx.Err() != nil {
			return
		}
	}
}

// noteWaiting reports the queue when what holds it up changed.
func (c *Cache) noteWaiting(ctx context.Context) {
	metered := c.meteredHold(ctx)
	c.mu.Lock()
	code := c.waitingLocked(metered)
	var refs []source.Ref
	if code != c.waiting {
		for _, j := range c.queue {
			refs = append(refs, j.track.Ref())
		}
	}
	changed := code != c.waiting
	c.waiting = code
	c.mu.Unlock()
	c.touch(refs...)
	if changed {
		c.changed()
	}
}

// take makes the first track that needn't wait the current one.
func (c *Cache) take(ctx context.Context, cancel context.CancelFunc) (job, bool) {
	c.board.Look()
	c.mu.Lock()
	idle := len(c.queue) == 0
	c.mu.Unlock()
	// A job added from here on wakes the loop again: taken now, it would skip
	// the metered check.
	if idle {
		return job{}, false
	}
	c.watchMetered(c.ctx)
	metered, hand := c.meteredHold(ctx), c.keptByHand(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, j := range c.queue {
		if _, waits := c.board.WaitsFor(j.track.Ref(), hand[j.track.Ref()]); waits || metered(j) || c.awaitsCopy(j.track.Ref()) {
			continue
		}
		c.queue = slices.Delete(c.queue, i, i+1)
		c.current, c.cancel = &j, cancel
		return j, true
	}
	return job{}, false
}

// await returns once there may be something to do, false when ctx ended.
func (c *Cache) await(ctx context.Context) bool {
	c.mu.Lock()
	waiting := len(c.queue) > 0
	c.mu.Unlock()
	var look <-chan time.Time
	if waiting {
		t := time.NewTimer(c.poll)
		defer t.Stop()
		look = t.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-c.wake:
	case <-look:
	}
	return true
}

// codeMetered is a metered connection holding up the rules' downloads.
const codeMetered = "metered"

// meteredHold says which jobs wait for a connection that isn't metered: those
// of rules that would download, unless the setting allows it. Tracks kept by
// hand one by one don't wait. The returned func needs mu.
func (c *Cache) meteredHold(ctx context.Context) func(job) bool {
	c.mu.Lock()
	on := c.pre.metered && !c.pre.onMetered
	c.mu.Unlock()
	if !on {
		return func(job) bool { return false }
	}
	hand := c.keptByHand(ctx)
	return func(j job) bool {
		ref := j.track.Ref()
		// A copy downloaded ahead costs nothing to take.
		b := c.pre.buf[ref]
		return !hand[ref] && j.from == nil && (b == nil || !b.ready)
	}
}

// keptByHand are the tracks the user picked one by one, also those a rule had
// queued before.
func (c *Cache) keptByHand(ctx context.Context) map[source.Ref]bool {
	hand := map[source.Ref]bool{}
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id FROM covers WHERE rule = ?", keptKey)
	if err != nil {
		log.Warnf("cache: read the tracks kept by hand: %v", err)
		return hand
	}
	defer rows.Close()
	for rows.Next() {
		var ref source.Ref
		if rows.Scan(&ref.Library, &ref.ID) == nil {
			hand[ref] = true
		}
	}
	return hand
}

// poke has the download loop look at its queue again, and stops a download
// that has to wait now.
func (c *Cache) poke() {
	metered := c.meteredHold(c.ctx)
	c.mu.Lock()
	if c.current != nil && metered(*c.current) {
		c.stopped = true
		c.cancel()
	}
	c.mu.Unlock()
	c.wakeDownloads()
}

// waitingLocked is why downloads wait, "" when none does.
func (c *Cache) waitingLocked(metered func(job) bool) string {
	for _, j := range c.queue {
		if metered(j) {
			return codeMetered
		}
		if code, _ := c.board.Waits(j.track.Ref()); code != "" {
			return code
		}
	}
	return ""
}

func (c *Cache) fetch(ctx context.Context, j job) error {
	t := j.track
	ref := t.Ref()
	if _, ok := c.Cached(ctx, ref); ok {
		return nil
	}
	src, err := c.cfg.Libraries.Get(ref.Library)
	if err != nil {
		return err
	}
	dir := filepath.Join(c.cfg.Dir, fileName(source.Ref{Library: ref.Library})[:8])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file := filepath.Join(dir, fileName(ref))
	size, m, ok := c.adopt(j, file)
	if !ok && j.from == nil {
		// A copy that left the buffer since is on its way into the cache.
		c.awaitRelease(ctx, ref)
		if _, taken := c.Cached(ctx, ref); taken {
			return nil
		}
	}
	if !ok {
		if c.cfg.Libraries.Unavailable(ctx, ref).Code != "" {
			return nil
		}
		// Only the download loop's are spaced out; a track about to play isn't.
		paced := source.UrgencyOf(ctx) == source.Download && c.cfg.Libraries.Gated(ref.Library)
		if paced {
			if err := c.cfg.Libraries.Pacer(ref.Library).Wait(ctx, c.pause); err != nil {
				return err
			}
		}
		size, err = c.download(ctx, src, ref.ID, file, 0)
		if paced {
			c.cfg.Libraries.Pacer(ref.Library).Done(c.pause)
		}
		if err != nil {
			return err
		}
		m = c.measure(ctx, t, file)
	}
	if stored, err := c.store(ctx, j, file, size, m); !stored {
		return err
	}
	if cov, ok := src.(source.CoverArt); ok && t.CoverID != "" {
		if _, err := cov.Cover(ctx, t.CoverID, coverSize); err != nil && !errors.Is(err, source.ErrNoCover) {
			log.Warnf("cache: cover of %q: %v", t.Title, logtext.Clean(err.Error()))
		}
	}
	if err := c.evict(ctx, ref, j.sync); err != nil {
		return err
	}
	// The copy is stored: stopping this download must not stop what follows.
	c.refresh(c.ctx, ref.Library, false)
	if c.cfg.Publish != nil {
		c.cfg.Publish(TopicStored, t)
	}
	return nil
}
