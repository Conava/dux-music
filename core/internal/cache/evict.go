package cache

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// evict deletes copies until the cache fits its limit: only copies no
// static rule pins, least recently played first. A sync copy never evicts
// another copy a rule wants; when it doesn't fit, it goes itself and syncing
// stops until the rules or the limit change.
func (c *Cache) evict(ctx context.Context, keep source.Ref, sync bool) error {
	for {
		var used int64
		if err := c.db.QueryRowContext(ctx, "SELECT coalesce(sum(size), 0) FROM entries").Scan(&used); err != nil {
			return err
		}
		c.mu.Lock()
		limit := c.limit
		c.mu.Unlock()
		if used <= limit {
			return nil
		}
		// Read once for all the copies this run deletes; the sum above catches
		// one that was pinned meanwhile and so stayed.
		list, err := c.victims(ctx, keep)
		if err != nil {
			return err
		}
		for used > limit {
			i := c.victim(list, sync)
			if i < 0 {
				return c.evictKept(ctx, keep, sync)
			}
			if err := c.remove(ctx, unpinned, list[i].ref.Library, list[i].ref.ID); err != nil {
				return err
			}
			used -= list[i].size
			list = list[i+1:]
		}
	}
}

// unpinned matches one copy unless a static rule holds it.
const unpinned = `library_id = ? AND id = ? AND NOT EXISTS
	(SELECT 1 FROM covers WHERE covers.library_id = entries.library_id AND covers.id = entries.id AND covers.static)`

// evictKept is evict with only the copy that came in left to delete.
func (c *Cache) evictKept(ctx context.Context, keep source.Ref, sync bool) error {
	if !sync {
		if c.isHeld(keep) {
			return nil
		}
		// A played download a rule holds is a pinned copy now: it stays
		// over the limit like the others.
		return c.remove(ctx, unpinned, keep.Library, keep.ID)
	}
	c.mu.Lock()
	c.full = true
	out := []source.Ref{keep}
	c.queue = slices.DeleteFunc(c.queue, func(j job) bool {
		if j.sync {
			delete(c.queued, j.track.Ref())
			out = append(out, j.track.Ref())
		}
		return j.sync
	})
	c.mu.Unlock()
	c.touch(out...)
	return c.remove(ctx, "library_id = ? AND id = ?", keep.Library, keep.ID)
}

func (c *Cache) isHeld(ref source.Ref) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pre.held[ref]
}

type candidate struct {
	ref  source.Ref
	size int64
}

// victims are the copies evict may delete besides keep, the first first.
func (c *Cache) victims(ctx context.Context, keep source.Ref) ([]candidate, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT library_id, id, size FROM entries e WHERE NOT EXISTS
		(SELECT 1 FROM covers WHERE covers.library_id = e.library_id AND covers.id = e.id AND covers.static)
		ORDER BY played, used, added`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []candidate
	for rows.Next() {
		var v candidate
		if err := rows.Scan(&v.ref.Library, &v.ref.ID, &v.size); err != nil {
			return nil, err
		}
		if v.ref != keep {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// victim is the index of the next copy of list to delete, -1 when none may be.
func (c *Cache) victim(list []candidate, sync bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.IndexFunc(list, func(v candidate) bool { return !c.pre.held[v.ref] && (!sync || !c.wanted[v.ref]) })
}

// remove deletes the copies matching where and tells the player of those it may
// have lined up. The rows go first, in one statement, so a rule that covers a
// copy meanwhile either saves it whole or finds it missing; the next start
// sweeps a file left without a row.
func (c *Cache) remove(ctx context.Context, where string, args ...any) error {
	defer c.changes.Add(1)
	// Not cut short: the files of rows already gone have to follow.
	gone, err := refsAndFiles(context.WithoutCancel(ctx), c.db, "DELETE FROM entries WHERE "+where+" RETURNING library_id, id, file", args...)
	err = errors.Join(err, c.unlink(gone))
	if len(gone.refs) > 0 {
		c.changed()
	}
	return err
}

// rowSet is what a query of library, id and file returned.
type rowSet struct {
	refs  []source.Ref
	files []string
}

func refsAndFiles(ctx context.Context, q querier, query string, args ...any) (rowSet, error) {
	var out rowSet
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref source.Ref
		var f string
		if err := rows.Scan(&ref.Library, &ref.ID, &f); err != nil {
			return out, err
		}
		out.refs, out.files = append(out.refs, ref), append(out.files, f)
	}
	return out, rows.Err()
}

// unlink deletes the files of copies whose rows are gone and tells the player.
func (c *Cache) unlink(gone rowSet) error {
	var err error
	for _, f := range gone.files {
		if rerr := os.Remove(f); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}
	for _, ref := range gone.refs {
		c.tellHeld(ref)
	}
	return err
}

// tellHeld has the player resolve a held track again after its copy went. It
// calls into the player, so no lock may be held.
func (c *Cache) tellHeld(ref source.Ref) {
	if c.cfg.Prefetched != nil && c.isHeld(ref) {
		c.cfg.Prefetched(ref)
	}
}

// Clear removes every copy, or those of one library, with what the rules
// covered; the rules stay and fetch again on their next sync.
func (c *Cache) Clear(ctx context.Context, libID string) error {
	c.mu.Lock()
	c.queue = slices.DeleteFunc(c.queue, func(j job) bool {
		drop := libID == "" || j.track.Library == libID
		if drop {
			delete(c.queued, j.track.Ref())
			c.board.Forget(j.track.Ref())
			c.tally.Forget(j.track.Ref())
		}
		return drop
	})
	if c.current != nil && (libID == "" || c.current.track.Library == libID) {
		c.stopped = false
		c.cancel()
	}
	c.full = false
	for lib := range c.top {
		if libID == "" || lib == libID {
			delete(c.top, lib)
		}
	}
	for ref := range c.givenUp {
		if libID == "" || ref.Library == libID {
			delete(c.givenUp, ref)
		}
	}
	c.mu.Unlock()
	if libID != "" {
		c.board.Drop(libID)
	}
	err := c.remove(ctx, "? = '' OR library_id = ?", libID, libID)
	items := c.keptItems()
	for _, table := range []string{"covers", "probes", "names", "given_up", "skipped"} {
		if err == nil {
			_, err = c.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE ? = '' OR library_id = ?", libID, libID)
		}
	}
	c.notify.Stale(items)
	c.changed()
	return err
}
