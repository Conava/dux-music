package cache

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

func all(string) bool { return true }

func none(string) bool { return false }

// Sync resolves the rules match picks (by key), then recomputes the dynamic
// rules, deletes the copies that lost their last rule and queues what is
// missing.
func (c *Cache) Sync(ctx context.Context, libID string, match func(key string) bool) {
	c.sync(ctx, libID, match, 0)
}

// sync is Sync; it believes a list that lost no more than the given-up tracks,
// however short it is.
func (c *Cache) sync(ctx context.Context, libID string, match func(key string) bool, givenUp int) {
	rules, src, ok := c.rules(ctx, libID)
	if !ok {
		c.setWanted(libID, nil)
		c.drop(libID, false)
		return
	}
	c.mu.Lock()
	c.syncs[libID]++
	c.mu.Unlock()
	var items []transfer.Ref
	defer func() {
		c.mu.Lock()
		c.syncs[libID]--
		c.synced[libID] = true
		c.mu.Unlock()
		c.notify.Touch(items)
	}()
	favs, err := c.cfg.Libraries.FavoritesFor(libID)
	if err != nil {
		log.Debugf("cache: favorites of %s: %v", libID, err)
	}
	var lost []string
	var fetch []source.Track
	cover := func(key string, n uint64, tracks []source.Track, held []string, g guard, err error) (written bool) {
		if err != nil {
			log.Warnf("cache: list %s of %s: %v", key, src.Library().Name, err)
			return false
		}
		ids := make([]string, 0, len(tracks))
		var mine []source.Track
		for _, t := range tracks {
			if t.Library == libID {
				ids, mine = append(ids, t.ID), append(mine, t)
			}
		}
		ids = append(ids, held...)
		l, written, err := c.cover(ctx, listKey{libID, key}, n, ids, g)
		if err != nil {
			log.Warnf("cache: library %s, rule %s: %v", libID, key, err)
		}
		if written {
			lost, fetch = append(lost, l...), append(fetch, mine...)
		}
		return written
	}
	for _, r := range rules {
		if !r.dynamic() && match(r.key()) {
			k := listKey{libID, r.key()}
			n := c.listStarts(k)
			list, err := c.scope(ctx, src, favs, r)
			if err == nil {
				err = c.doubtEmpty(ctx, src, k, r.Kind, list.Tracks)
			}
			c.listEnded(k, n, list.Limited, err)
			var held []string
			if err == nil && (r.Kind == KindFavorites || r.Kind == KindEverything) && list.Limited {
				held = c.andHeld(ctx, k, list.Tracks)
			}
			if it, ok := itemOf(libID, k.key); ok {
				items = append(items, it)
			}
			g := c.guardOf(src, libID, r.Kind)
			if givenUp > 0 && c.lost(ctx, k, list.Tracks) <= givenUp {
				g = trust
			}
			if cover(r.key(), n, list.Tracks, held, g, err) && list.Name != "" {
				c.setName(ctx, libID, r.key(), list.Name)
			}
		}
	}
	for _, id := range c.localPlaylists() {
		if c.cfg.LocalPlaylist != nil && match(localPrefix+id) {
			n := c.nextList()
			tracks, err := c.cfg.LocalPlaylist(ctx, id)
			cover(localPrefix+id, n, tracks, nil, trust, err)
		}
	}
	if err := c.dropStale(ctx, libID); err != nil {
		log.Warnf("cache: library %s: release stale coverage: %v", libID, err)
	}
	if err := c.prune(ctx, libID, lost); err != nil {
		log.Warnf("cache: library %s: prune: %v", libID, err)
	}
	c.refresh(ctx, libID, true)
	c.enqueue(append(fetch, c.missingKept(ctx, libID)...), true)
	gone := make([]source.Ref, len(lost))
	for i, id := range lost {
		gone[i] = source.Ref{Library: libID, ID: id}
	}
	c.touch(gone...)
}

// andHeld are the tracks a rule already holds that list lacks, for a list that
// was cut off and so says nothing about them. They stay covered, but with only
// an id there is nothing to download them by.
func (c *Cache) andHeld(ctx context.Context, k listKey, list []source.Track) (ids []string) {
	held, err := covered(ctx, c.db, k.library, k.key)
	if err != nil {
		log.Warnf("cache: library %s, rule %s: %v", k.library, k.key, err)
	}
	for _, t := range list {
		delete(held, t.ID)
	}
	for id := range held {
		ids = append(ids, id)
	}
	return ids
}

// lost counts the tracks a rule holds that its list no longer has.
func (c *Cache) lost(ctx context.Context, k listKey, list []source.Track) int {
	held, err := covered(ctx, c.db, k.library, k.key)
	if err != nil {
		return math.MaxInt
	}
	for _, t := range list {
		delete(held, t.ID)
	}
	return len(held)
}

// refresh recomputes a library's dynamic rules (reading the play counts
// again when top is set), deletes what they let go and updates the queue.
// The rules for all server libraries rank the copies of every library, so
// they are recomputed in each.
func (c *Cache) refresh(ctx context.Context, libID string, top bool) {
	rules, _, ok := c.rules(ctx, libID)
	if !ok {
		return
	}
	global := slices.ContainsFunc(rules, func(r Rule) bool { return r.dynamic() && r.Library == "" })
	var servers []string
	if global {
		var err error
		if servers, err = c.servers(ctx); err != nil {
			// Unknown, not empty: ranking without them would let copies go.
			log.Warnf("cache: library %s: %v", libID, err)
			return
		}
	}
	libs := servers
	if !slices.Contains(libs, libID) {
		libs = append(slices.Clone(libs), libID)
	}
	if c.cfg.MostPlayed != nil && ((top && hasKind(rules, KindMostPlayed)) || c.needTop(libs, global)) {
		c.readTop(ctx, libs, global)
	}
	c.recompute(ctx, libID, rules, servers)
	for _, lib := range servers {
		if lib == libID {
			continue
		}
		if rules, _, ok := c.rules(ctx, lib); ok {
			c.recompute(ctx, lib, rules, servers)
		}
	}
}

// topRetry is how long a failed read of the play counts waits before a
// refresh that doesn't ask for them reads them again.
const topRetry = time.Minute

// needTop says whether a mostPlayed rule exists while the play counts of
// libs (and of every server library when global) aren't read yet, as after
// the start or a clear.
func (c *Cache) needTop(libs []string, global bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !hasKind(c.ruleList, KindMostPlayed) || time.Since(c.topFailed) < topRetry {
		return false
	}
	_, have := c.top[""]
	missing := global && (!have || !c.topCovers(libs))
	for _, lib := range libs {
		_, have := c.top[lib]
		missing = missing || !have
	}
	return missing
}

// topCovers says whether the list for all libraries was read over every one of
// libs; mu held.
func (c *Cache) topCovers(libs []string) bool {
	return !slices.ContainsFunc(libs, func(lib string) bool { return !slices.Contains(c.topOver, lib) })
}

// readTop reads the play counts into top: each library's of libs, and when
// global those of all of them together.
func (c *Cache) readTop(ctx context.Context, libs []string, global bool) {
	n := c.nextList()
	// Asked before the list: counts that land in between only count next time.
	partial := map[string]bool{}
	for _, lib := range libs {
		partial[lib] = c.cfg.CountsComplete != nil && !c.cfg.CountsComplete(ctx, lib)
	}
	list, err := c.cfg.MostPlayed(ctx)
	c.mu.Lock()
	first := c.topFailed.IsZero()
	c.topFailed = time.Time{}
	if err != nil {
		c.topFailed = time.Now()
	}
	c.mu.Unlock()
	if err != nil {
		if first {
			log.Warnf("cache: read play counts: %v", err)
		}
		return
	}
	each := map[string][]source.Track{}
	every := []source.Track{}
	for _, lib := range libs {
		each[lib] = []source.Track{}
	}
	for _, t := range list {
		if mine, ok := each[t.Library]; ok && len(mine) < maxSongs {
			each[t.Library] = append(mine, t)
		}
		if global && slices.Contains(libs, t.Library) && len(every) < maxSongs {
			every = append(every, t)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for lib, list := range each {
		if c.topAt[lib] <= n {
			c.top[lib], c.partial[lib], c.topAt[lib] = list, partial[lib], n
		}
	}
	if global && c.topAt[""] <= n {
		c.top[""], c.topOver, c.topAt[""] = every, slices.Clone(libs), n
	}
}

func (c *Cache) recompute(ctx context.Context, libID string, rules []Rule, servers []string) {
	lost, fetch, err := c.dynamic(ctx, libID, rules, servers)
	if err != nil {
		log.Warnf("cache: library %s: dynamic rules: %v", libID, err)
	}
	if err := c.prune(ctx, libID, lost); err != nil {
		log.Warnf("cache: library %s: prune: %v", libID, err)
	}
	c.exMu.Lock()
	wanted, err := c.wantedIDs(ctx, libID)
	if err == nil {
		c.setWanted(libID, wanted)
	}
	c.exMu.Unlock()
	if err != nil {
		// Unknown, not empty: the queue would be dropped.
		log.Warnf("cache: library %s: read what the rules want: %v", libID, err)
		return
	}
	c.drop(libID, hasKind(rules, KindPlayed))
	c.enqueue(fetch, true)
}

func (c *Cache) setWanted(libID string, tracks []source.Track) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ref := range c.wanted {
		if ref.Library == libID {
			delete(c.wanted, ref)
		}
	}
	for _, t := range tracks {
		c.wanted[t.Ref()] = true
	}
}

// drop removes a library's queued downloads no rule wants any more, and
// stops the current one if it is such a download.
func (c *Cache) drop(libID string, played bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	unwanted := func(j job) bool {
		return j.track.Library == libID && !c.wanted[j.track.Ref()] && (j.sync || !played)
	}
	c.queue = slices.DeleteFunc(c.queue, func(j job) bool {
		if unwanted(j) {
			delete(c.queued, j.track.Ref())
			c.board.Forget(j.track.Ref())
			c.tally.Forget(j.track.Ref())
			return true
		}
		return false
	})
	if c.current != nil && unwanted(*c.current) {
		c.stopped = false
		c.cancel()
	}
}

func (c *Cache) cachedIDs(libID string) map[string]bool {
	out := map[string]bool{}
	rows, err := c.db.Query("SELECT id FROM entries WHERE library_id = ?", libID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}
