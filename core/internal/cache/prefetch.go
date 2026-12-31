package cache

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	prefetchDir = "prefetch"
	// prefetchTracks is how many upcoming tracks are downloaded ahead.
	prefetchTracks = 3
	// prefetchCap bounds the buffer; a lower cache limit lowers it.
	prefetchCap = 2 << 30
)

// prefetch is the buffer of upcoming server tracks, apart from the offline
// rules: the current track's copy and the next ones', downloaded in full
// while something plays. A played rule keeps the copies (keeps). Guarded by
// Cache.mu.
type prefetch struct {
	buf map[source.Ref]*buffered
	// ahead are the next tracks in play order, the ones downloaded.
	ahead []source.Ref
	// held are the playing track and the next ones, whose copies no eviction
	// deletes, as the player may have their files lined up.
	held map[source.Ref]bool
	// cur is the playing server track. partial is set once the player won't
	// have all of its stream, so that a copy takes a download, and noCopy once
	// the buffer makes none either. copyFailed keeps a second try from
	// cutting off that download.
	cur                         source.Ref
	partial, noCopy, copyFailed bool
	// copying are the tracks whose audio is being copied from the player.
	copying map[source.Ref]bool
	// leaving are the tracks whose copies left the buffer, until those are
	// released.
	leaving   map[source.Ref]chan struct{}
	onMetered bool
	metered   bool
	// watch starts the metered watch once, when something first depends on it.
	watch  sync.Once
	status player.Status
	queue  *player.QueueSnapshot
	seq    int
	wake   chan struct{}
	// probe is the track a probe is downloading; probeCancel stops it when
	// the prefetch takes the track over.
	probe       source.Ref
	probeCancel context.CancelFunc
	// planMu orders the plans, so an older one never lands last.
	planMu sync.Mutex
}

// buffered is one track of the buffer. done closes once its download
// finished or failed, or when it is dropped before it started.
type buffered struct {
	track          source.Track
	file           string
	size           int64
	m              measured
	started, ready bool
	// failed is a download that didn't make it; the probe covers the track.
	// far is one started while the track wasn't the next one, kept one whose
	// copy the cache has taken, and loaded one the player's audio is copied to.
	failed, far, kept, loaded bool
	cancel                    context.CancelFunc
	done                      chan struct{}
}

// prefetchCount is how many tracks to prefetch: none on a metered connection
// unless the user allowed it there.
func prefetchCount(onMetered, metered bool) int {
	if metered && !onMetered {
		return 0
	}
	return prefetchTracks
}

// SetPrefetch applies the prefetch setting.
func (c *Cache) SetPrefetch(ctx context.Context, onMetered bool) {
	c.mu.Lock()
	c.pre.onMetered = onMetered
	c.mu.Unlock()
	c.poke()
	c.changed()
	c.replan(ctx)
}

// PlayerChanged follows the player's status.
func (c *Cache) PlayerChanged(ctx context.Context, st player.Status) {
	c.mu.Lock()
	c.pre.status = st
	c.mu.Unlock()
	c.replan(ctx)
}

// QueueChanged follows the queue. Its index is newer than the last
// status's; a later status brings the next change of track.
func (c *Cache) QueueChanged(ctx context.Context, q player.QueueSnapshot) {
	c.mu.Lock()
	c.pre.queue = &q
	c.pre.status.Index, c.pre.status.Track = q.Index, nil
	if q.Index >= 0 && q.Index < len(q.Items) {
		c.pre.status.Track = &q.Items[q.Index].Track
	}
	c.mu.Unlock()
	c.replan(ctx)
}

// replan works out the window: nothing while stopped or casting (the cast
// device fetches for itself), else the current server track and the next
// ones that aren't excluded.
func (c *Cache) replan(ctx context.Context) {
	c.pre.planMu.Lock()
	defer c.pre.planMu.Unlock()
	c.mu.Lock()
	st, q := c.pre.status, c.pre.queue
	c.mu.Unlock()
	var cur *source.Track
	var next []source.Track
	held := map[source.Ref]bool{}
	if st.State != player.StateStopped && st.Track != nil && q != nil {
		held[st.Track.Ref()] = true
		for _, t := range q.Upcoming(st.Index, prefetchTracks) {
			held[t.Ref()] = true
		}
	}
	if st.State != player.StateStopped && !st.Casting && st.Track != nil && q != nil {
		if c.fetchedAhead(ctx, *st.Track) {
			cur = st.Track
		}
		for _, t := range q.Upcoming(st.Index, prefetchTracks) {
			if c.fetchedAhead(ctx, t) {
				next = append(next, t)
			}
		}
	}
	if len(next) > 0 {
		next = next[:min(len(next), c.allowedCount(ctx))]
	}
	next, noCopy := c.withPlaying(ctx, cur, next)
	c.setWindow(ctx, cur, next, held, noCopy)
}

// fetchedAhead says an entry's stream is worth downloading ahead: a server's,
// unless it plays from another library's copy.
func (c *Cache) fetchedAhead(ctx context.Context, t source.Track) bool {
	return c.cfg.Libraries.Server(t.Library) && !c.isExcluded(t.Ref()) && !c.cfg.Libraries.PlaysCopy(ctx, t)
}

// allowedCount applies the metered rule to the prefetch.
func (c *Cache) allowedCount(ctx context.Context) int {
	c.watchMetered(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	return prefetchCount(c.pre.onMetered, c.pre.metered)
}

// watchMetered reads whether the connection is metered and follows changes.
// The first call can take seconds.
func (c *Cache) watchMetered(ctx context.Context) {
	c.pre.watch.Do(func() {
		if c.cfg.WatchMetered == nil {
			return
		}
		m := c.cfg.WatchMetered(c.ctx, func(m bool) {
			c.setMetered(m)
			c.replan(ctx)
		})
		c.mu.Lock()
		c.pre.metered = m
		c.mu.Unlock()
	})
}

func (c *Cache) setMetered(m bool) {
	c.mu.Lock()
	c.pre.metered = m
	c.mu.Unlock()
	c.poke()
	c.changed()
}

// setWindow keeps the buffer to cur and next and cancels the rest. The
// current track keeps a finished copy, or gets one from the player once that
// has loaded it (Loaded): one still downloading would be fetched twice, as mpv
// streams the track by now. mpv can't play a file that is still growing (it
// ends the track at the file's end so far).
func (c *Cache) setWindow(ctx context.Context, cur *source.Track, next []source.Track, held map[source.Ref]bool, noCopy bool) {
	c.mu.Lock()
	// The libraries with a track that is no longer held.
	past := map[string]bool{}
	for ref := range c.pre.held {
		if !held[ref] {
			past[ref.Library] = true
		}
	}
	c.pre.held, c.pre.noCopy = held, noCopy
	var playing source.Ref
	if cur != nil {
		playing = cur.Ref()
	}
	moved := playing != c.pre.cur
	if moved {
		c.pre.cur, c.pre.partial, c.pre.copyFailed = playing, false, false
	}
	keep := map[source.Ref]bool{}
	ahead := []source.Ref{}
	for _, t := range next {
		ref := t.Ref()
		if keep[ref] {
			continue
		}
		keep[ref] = true
		ahead = append(ahead, ref)
		// A track that failed further off gets another try as the next one.
		if b := c.pre.buf[ref]; b == nil || len(ahead) == 1 && b.far && b.failed && ref != playing {
			c.pre.buf[ref] = &buffered{track: t, done: make(chan struct{})}
		}
	}
	// The next track doesn't wait behind the download of one further off.
	if len(ahead) > 0 && !c.pre.buf[ahead[0]].started {
		for _, ref := range ahead[1:] {
			if b := c.pre.buf[ref]; b.started && !b.ready && !b.failed && !b.loaded {
				b.cancel()
				c.letGo(ctx, b)
				c.pre.buf[ref] = &buffered{track: b.track, done: make(chan struct{})}
			}
		}
	}
	for ref, b := range c.pre.buf {
		if keep[ref] || ref == playing && (b.ready || b.loaded) {
			continue
		}
		delete(c.pre.buf, ref)
		c.changes.Add(1)
		if b.cancel != nil {
			b.cancel()
		}
		if !b.started {
			close(b.done)
			continue
		}
		c.letGo(ctx, b)
	}
	c.pre.ahead = ahead
	c.mu.Unlock()
	if len(past) > 0 {
		c.Spawn(func() { c.settle(c.ctx, past) })
	}
	c.wakePrefetch()
	if moved {
		c.wakeDownloads()
	}
}

func (c *Cache) wakePrefetch() {
	select {
	case c.pre.wake <- struct{}{}:
	default:
	}
}

// settle applies the rules' limits and the size limit to the copies that were
// spared while their tracks were held.
func (c *Cache) settle(ctx context.Context, libs map[string]bool) {
	for lib := range libs {
		c.refresh(ctx, lib, false)
	}
	if err := c.evict(ctx, source.Ref{}, false); err != nil {
		log.Warnf("cache: %v", err)
	}
}

// letGo releases b in the background; mu held.
func (c *Cache) letGo(ctx context.Context, b *buffered) {
	ref, released := b.track.Ref(), make(chan struct{})
	c.pre.leaving[ref] = released
	c.Spawn(func() {
		c.release(ctx, b)
		c.mu.Lock()
		if c.pre.leaving[ref] == released {
			delete(c.pre.leaving, ref)
		}
		c.mu.Unlock()
		close(released)
	})
}

// awaitRelease waits until a copy of ref that left the buffer is taken into the
// cache or deleted.
func (c *Cache) awaitRelease(ctx context.Context, ref source.Ref) {
	c.mu.Lock()
	released := c.pre.leaving[ref]
	c.mu.Unlock()
	if released == nil {
		return
	}
	select {
	case <-released:
	case <-ctx.Done():
	}
}

// release deletes a copy that left the window, after a rule that wants the
// track has taken it into the cache.
func (c *Cache) release(ctx context.Context, b *buffered) {
	<-b.done
	ref := b.track.Ref()
	c.mu.Lock()
	ready, kept, wanted, queued := b.ready, b.kept, c.wanted[ref], c.queued[ref]
	c.mu.Unlock()
	// Last, so the player resolves to the cache's copy if one was taken.
	defer func() {
		os.Remove(b.file)
		if ready {
			c.tellHeld(ref)
		}
	}()
	if !ready || (!wanted && !queued && (kept || !c.keeps(ctx, ref.Library))) {
		return
	}
	c.takeIn(ctx, b, wanted)
}

// keeps says whether every copy of a library's tracks is kept, as recently
// played ones are.
func (c *Cache) keeps(ctx context.Context, libID string) bool {
	rules, _, ok := c.rules(ctx, libID)
	return ok && hasKind(rules, KindPlayed)
}

// takeIn makes a complete prefetched copy a cached one. A copy no rule
// fetches counts as played now, so a played rule ranks it by its download.
func (c *Cache) takeIn(ctx context.Context, b *buffered, sync bool) {
	if err := c.fetch(ctx, job{track: b.track, sync: sync, from: b}); err != nil {
		log.Warnf("cache %q: %v", b.track.Title, err)
		return
	}
	c.changed()
}

// buffered is ref's entry in the buffer, or nil; a failed download counts
// as none.
func (c *Cache) buffered(ref source.Ref) *buffered {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.pre.buf[ref]; b != nil && !b.failed {
		return b
	}
	return nil
}

// Buffered implements library.Offline: the prefetched copy of ref, once it
// is complete.
func (c *Cache) Buffered(ctx context.Context, ref source.Ref) (player.Stream, bool) {
	c.mu.Lock()
	b := c.pre.buf[ref]
	ok := b != nil && b.ready
	var st player.Stream
	if ok {
		st = player.Stream{URL: b.file, GainDB: b.m.gain}
		if b.m.start != nil {
			st.Silence = loudness.Silence{Start: *b.m.start, End: *b.m.end}
		}
	}
	c.mu.Unlock()
	if ok && st.GainDB == nil {
		if g, found := c.ProbedGain(ctx, ref); found {
			st.GainDB = &g
		}
	}
	return st, ok
}

// adopt links j's prefetched copy to file, so the cache keeps it without a
// second download.
func (c *Cache) adopt(j job, file string) (int64, measured, bool) {
	c.mu.Lock()
	b := j.from
	if b == nil {
		b = c.pre.buf[j.track.Ref()]
	}
	ok := b != nil && b.ready
	var size int64
	var m measured
	var src string
	if ok {
		size, m, src = b.size, b.m, b.file
	}
	c.mu.Unlock()
	if !ok {
		return 0, measured{}, false
	}
	// ErrExist: a concurrent fetch of the same track linked it already.
	if err := os.Link(src, file); err != nil && !errors.Is(err, fs.ErrExist) {
		return 0, measured{}, false
	}
	return size, m, true
}

// runPrefetch downloads the window's next tracks one at a time, in play
// order, until ctx ends.
func (c *Cache) runPrefetch(ctx context.Context) {
	for {
		b, bctx, wait := c.nextPrefetch(ctx)
		if b != nil {
			c.prefetchOne(bctx, b)
			continue
		}
		var again <-chan time.Time
		if wait > 0 {
			again = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-c.pre.wake:
		case <-again:
		}
	}
}

// nextPrefetch starts the next download. A service that can refuse streams is
// asked for a track that isn't the next one only in its turn among the
// downloads, and not while it refuses; wait is when to look again then.
func (c *Cache) nextPrefetch(ctx context.Context) (next *buffered, bctx context.Context, wait time.Duration) {
	c.mu.Lock()
	ahead, playing := slices.Clone(c.pre.ahead), c.pre.cur
	c.mu.Unlock()
	// Asked without the lock, as the library manager calls in here too.
	held := map[string]time.Duration{}
	for i, ref := range ahead {
		if i == 0 && ref != playing {
			continue
		}
		lib := c.cfg.Libraries
		switch {
		case !lib.Gated(ref.Library):
		case lib.StreamsWait(ref.Library) > 0:
			held[ref.Library] = c.poll
		default:
			held[ref.Library] = lib.Pacer(ref.Library).In()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	budget := min(prefetchCap, c.limit)
	var used int64
	for _, b := range c.pre.buf {
		used += b.size
	}
	// The next track goes before copies further off: the furthest of them go.
	if len(c.pre.ahead) > 0 && !c.pre.buf[c.pre.ahead[0]].started {
		for i := len(c.pre.ahead) - 1; i > 0 && used >= budget; i-- {
			b := c.pre.buf[c.pre.ahead[i]]
			if !b.ready || c.pre.ahead[i] == c.pre.cur {
				continue
			}
			used -= b.size
			c.pre.buf[c.pre.ahead[i]] = &buffered{track: b.track, done: make(chan struct{})}
			c.changes.Add(1)
			c.letGo(c.ctx, b)
		}
	}
	if used >= budget {
		return nil, nil, 0
	}
	for i, ref := range c.pre.ahead {
		b := c.pre.buf[ref]
		if b.started {
			continue
		}
		far := i > 0 || ref == c.pre.cur
		if far && held[ref.Library] > 0 {
			return nil, nil, held[ref.Library]
		}
		bctx, cancel := context.WithCancel(ctx)
		b.far = far
		c.begin(b, cancel)
		return b, bctx, 0
	}
	return nil, nil, 0
}

// begin gives b its file, before cancel's work fills it; mu held.
func (c *Cache) begin(b *buffered, cancel context.CancelFunc) {
	ref := b.track.Ref()
	b.started, b.cancel = true, cancel
	if c.pre.probe == ref && c.pre.probeCancel != nil {
		c.pre.probeCancel()
	}
	c.pre.seq++
	b.file = filepath.Join(c.cfg.Dir, prefetchDir, fmt.Sprintf("%s-%d", fileName(ref), c.pre.seq))
}

// prefetchDownload fetches a buffered track. A gated service counts it among
// its downloads, but the next track doesn't wait for a turn.
func (c *Cache) prefetchDownload(ctx context.Context, src source.Source, b *buffered) (int64, error) {
	ref := b.track.Ref()
	if !c.cfg.Libraries.Gated(ref.Library) {
		return c.download(ctx, src, ref.ID, b.file, 0)
	}
	pacer := c.cfg.Libraries.Pacer(ref.Library)
	if b.far {
		if err := pacer.Wait(ctx, c.pause); err != nil {
			return 0, err
		}
	}
	size, err := c.download(ctx, src, ref.ID, b.file, 0)
	pacer.Done(c.pause)
	return size, err
}

func (c *Cache) prefetchOne(ctx context.Context, b *buffered) {
	defer close(b.done)
	defer b.cancel()
	ref := b.track.Ref()
	if _, ok := c.Cached(ctx, ref); ok || c.cfg.Libraries.Unavailable(ctx, ref).Code != "" {
		return
	}
	if c.board.MissingHeld(ref.Library) {
		c.mu.Lock()
		b.failed, b.far = true, true // tried again once it is the next one
		c.mu.Unlock()
		return
	}
	src, err := c.cfg.Libraries.Get(ref.Library)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(b.file), 0o700); err != nil {
		log.Warnf("prefetch %q: no folder for the copy: %v", b.track.Title, err)
		return
	}
	size, err := c.prefetchDownload(ctx, src, b)
	if ctx.Err() == nil {
		c.board.Tried(ref, err)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("prefetch %q: %v", b.track.Title, err)
			c.mu.Lock()
			b.failed = true
			// A library that is gone isn't asked for the tracks after it.
			if errors.Is(err, source.ErrNoMusic) {
				for other, o := range c.pre.buf {
					if other.Library == ref.Library && !o.started {
						o.started, o.failed, o.far = true, true, true
						close(o.done)
					}
				}
			}
			c.mu.Unlock()
		}
		return
	}
	c.complete(ctx, b, size)
}

// complete makes b's file, whole now, the copy that plays, and keeps it at once
// under a played rule.
func (c *Cache) complete(ctx context.Context, b *buffered, size int64) {
	ref := b.track.Ref()
	m := c.measure(ctx, b.track, b.file)
	if ctx.Err() != nil {
		return
	}
	if m.gain != nil {
		if _, err := c.db.ExecContext(ctx, "INSERT OR REPLACE INTO probes (library_id, id, gain) VALUES (?, ?, ?)",
			ref.Library, ref.ID, *m.gain); err != nil {
			log.Warnf("prefetch %q: can't store its gain: %v", b.track.Title, err)
		}
	}
	c.mu.Lock()
	b.size, b.m, b.ready = size, m, true
	c.mu.Unlock()
	c.changes.Add(1)
	if c.cfg.Prefetched != nil {
		c.cfg.Prefetched(ref)
	}
	if c.cfg.Publish != nil {
		c.cfg.Publish(TopicBuffered, b.track)
	}
	// At once, not only when it leaves the buffer, which quitting would skip.
	// Not under ctx: a skip must not cut it off half way.
	if c.keeps(c.ctx, ref.Library) {
		c.takeIn(c.ctx, b, false)
		c.mu.Lock()
		b.kept = true
		c.mu.Unlock()
	}
}
