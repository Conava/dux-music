package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Loaded follows the player's loading of the playing track. A stream it holds
// in full is copied into the buffer, where it goes on like a prefetched copy.
// One it won't hold in full is downloaded there, if tracks ahead may be.
func (c *Cache) Loaded(ctx context.Context, l player.Loaded) {
	ref := l.Track.Ref()
	// Only a stream of the server's own is told of, never a copy.
	c.board.Served(ref.Library)
	if _, ok := c.Cached(ctx, ref); ok || c.cfg.CopyLoaded == nil {
		return
	}
	c.mu.Lock()
	old := c.pre.buf[ref]
	if ref != c.pre.cur || c.pre.copying[ref] || c.pre.copyFailed || old != nil && old.ready {
		c.mu.Unlock()
		return
	}
	if !l.Whole {
		c.pre.partial = true
		c.mu.Unlock()
		c.replan(ctx)
		c.wakeDownloads()
		return
	}
	cctx, cancel := context.WithCancel(c.ctx)
	b := &buffered{track: l.Track, loaded: true, done: make(chan struct{})}
	c.begin(b, cancel)
	c.pre.buf[ref], c.pre.copying[ref] = b, true
	switch {
	case old == nil:
	case old.started:
		old.cancel()
	default:
		close(old.done)
		old = nil
	}
	c.mu.Unlock()
	if old != nil {
		c.Spawn(func() { c.release(c.ctx, old) })
	}
	if !c.Spawn(func() { c.copyLoaded(cctx, b) }) {
		cancel()
	}
}

// copyLoaded fills b with what the player has loaded, or leaves the track to a
// download.
func (c *Cache) copyLoaded(ctx context.Context, b *buffered) {
	ref := b.track.Ref()
	defer c.wakeDownloads()
	defer func() {
		c.mu.Lock()
		delete(c.pre.copying, ref)
		c.mu.Unlock()
	}()
	defer close(b.done)
	defer b.cancel()
	size, err := c.writeLoaded(ctx, b)
	if err == nil {
		// Not under ctx: a skip must not waste the copy, which a rule may want.
		c.complete(c.ctx, b, size)
		return
	}
	if ctx.Err() != nil {
		return
	}
	log.Infof("no copy of %q from the player: %v", b.track.Title, err)
	c.mu.Lock()
	if c.pre.buf[ref] == b {
		c.pre.buf[ref] = &buffered{track: b.track, done: make(chan struct{})}
		c.pre.partial, c.pre.copyFailed = true, true
	}
	c.mu.Unlock()
	c.replan(c.ctx)
}

func (c *Cache) writeLoaded(ctx context.Context, b *buffered) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(b.file), 0o700); err != nil {
		return 0, err
	}
	part, err := c.cfg.CopyLoaded(ctx, b.track.Ref(), b.file+".part")
	if err != nil {
		return 0, err
	}
	size, err := syncFile(part)
	if err == nil && size > maxFileBytes {
		err = errors.New("the file is too large to cache")
	}
	if err == nil {
		err = os.Rename(part, b.file)
	}
	if err != nil {
		_ = os.Remove(part)
		return 0, fmt.Errorf("store the copy: %w", err)
	}
	return size, nil
}

// syncFile writes the file at path to the disk, which only then reports some
// failed writes, and returns its size.
func syncFile(path string) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// withPlaying adds the playing track to the ones to download when the player
// can't give its audio: after the next one, which has to be there in time.
// Streams of unknown length may never end. noCopy says it stays without one.
func (c *Cache) withPlaying(ctx context.Context, cur *source.Track, next []source.Track) (ahead []source.Track, noCopy bool) {
	if cur == nil {
		return next, false
	}
	c.mu.Lock()
	b := c.pre.buf[cur.Ref()]
	wants := c.pre.cur == cur.Ref() && c.pre.partial && (b == nil || !b.ready && !b.loaded)
	c.mu.Unlock()
	switch {
	case !wants:
		return next, false
	case cur.Duration <= 0 || c.allowedCount(ctx) == 0:
		return next, true
	}
	return slices.Insert(slices.Clone(next), min(1, len(next)), *cur), false
}

// awaitsCopy says a copy of ref is on its way without the download loop: from
// the player, or as the one download the buffer makes instead; mu held.
func (c *Cache) awaitsCopy(ref source.Ref) bool {
	if c.pre.copying[ref] {
		return true
	}
	if c.cfg.CopyLoaded == nil || ref != c.pre.cur {
		return false
	}
	b := c.pre.buf[ref]
	switch {
	case b != nil && b.ready:
		return false
	case !c.pre.partial:
		return true
	case b == nil:
		return !c.pre.noCopy
	}
	return !b.failed
}

// wakeDownloads has the download loop look at its queue again.
func (c *Cache) wakeDownloads() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
