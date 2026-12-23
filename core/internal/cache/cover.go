package cache

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

// The covers table says which rules hold which tracks of a library, cached
// or not yet. A copy is deleted only when a rule's list lets it go or someone
// removes the rule, and it has no row left. Copies no rule claims (an older
// version's, or of rules lost with cache.json) stay until the size limit
// evicts them.

// setCover replaces what a rule covers, less the excluded tracks, and
// returns the ids it no longer does.
func (c *Cache) setCover(ctx context.Context, lib, key string, ids []string, static bool) ([]string, error) {
	// One lock for every library's covers writes, which SQLite
	// serialises anyway; per-library locks if that ever shows.
	c.exMu.Lock()
	defer c.exMu.Unlock()
	return c.writeCover(ctx, lib, key, ids, static)
}

// writeCover is setCover with exMu held.
func (c *Cache) writeCover(ctx context.Context, lib, key string, ids []string, static bool) ([]string, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	old, err := covered(ctx, tx, lib, key)
	if err != nil {
		return nil, err
	}
	now := map[string]bool{}
	excluded := c.excludedIn(lib)
	for _, id := range ids {
		if now[id] || excluded[id] {
			continue
		}
		now[id] = true
		if was, ok := old[id]; ok && was == static {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO covers (library_id, id, rule, static) VALUES (?, ?, ?, ?)",
			lib, id, key, static); err != nil {
			return nil, err
		}
	}
	var lost []string
	for id := range old {
		if now[id] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM covers WHERE library_id = ? AND rule = ? AND id = ?", lib, key, id); err != nil {
			return nil, err
		}
		lost = append(lost, id)
	}
	return lost, tx.Commit()
}

// covered is what a rule holds of a library, and whether it pins each.
func covered(ctx context.Context, q querier, lib, key string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, static FROM covers WHERE library_id = ? AND rule = ?", lib, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		var static bool
		if err := rows.Scan(&id, &static); err != nil {
			return nil, err
		}
		out[id] = static
	}
	return out, rows.Err()
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func column(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// dropStale releases the coverage of rules that aren't there, leaving the
// copies to the size limit: a rule missing from cache.json may as well be lost
// as removed, and removing one deletes its copies itself (removeCover). It
// rereads the rules, so a rule added while a sync ran is kept.
func (c *Cache) dropStale(ctx context.Context, lib string) error {
	// Before the rules: a key that is new since then belongs to a new rule.
	keys, err := column(ctx, c.db, "SELECT DISTINCT rule FROM covers WHERE library_id = ?", lib)
	if err != nil {
		return err
	}
	// Waits for an edit under way, as a rule that changes its scope covers under
	// its new key before it is saved.
	c.rulesMu.Lock()
	c.mu.Lock()
	unread, newer := c.rulesUnread, slices.Clone(c.unknownRules)
	c.mu.Unlock()
	c.rulesMu.Unlock()
	rules, _, ok := c.rules(ctx, lib)
	local, err := c.readPlaylists()
	if !ok || unread || err != nil {
		// The library went away mid-sync or cache.json is unreadable: the
		// rules are unknown, not gone.
		return nil
	}
	keep := map[string]bool{keptKey: true}
	for _, r := range rules {
		keep[r.key()] = true
	}
	for _, id := range local {
		keep[localPrefix+id] = true
	}
	// A rule this version can't read keeps what a newer one covered for it.
	for _, v := range newer {
		var r Rule
		data, _ := json.Marshal(v)
		_ = json.Unmarshal(data, &r)
		keep[r.key()] = true
	}
	for _, k := range keys {
		if keep[k] {
			continue
		}
		if _, err := c.setCover(ctx, lib, k, nil, false); err != nil {
			return err
		}
	}
	return nil
}

// removeCover drops a removed rule's coverage, in library scope or with ""
// in every library, and deletes the copies no other rule holds.
func (c *Cache) removeCover(ctx context.Context, scope, key string) error {
	libs, err := column(ctx, c.db, "SELECT DISTINCT library_id FROM covers WHERE rule = ?1 AND (?2 = '' OR library_id = ?2)", key, scope)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		lost, err := c.setCover(ctx, lib, key, nil, false)
		if err != nil {
			return err
		}
		if err := c.prune(ctx, lib, lost); err != nil {
			return err
		}
		refs := make([]source.Ref, len(lost))
		for i, id := range lost {
			refs[i] = source.Ref{Library: lib, ID: id}
		}
		c.touch(refs...)
	}
	return nil
}

// prune deletes the copies among ids that no rule covers any more.
func (c *Cache) prune(ctx context.Context, lib string, ids []string) error {
	for _, id := range ids {
		if err := c.remove(ctx, `library_id = ? AND id = ? AND NOT EXISTS
			(SELECT 1 FROM covers WHERE covers.library_id = entries.library_id AND covers.id = entries.id)`, lib, id); err != nil {
			return err
		}
	}
	return nil
}

// dynamic recomputes what a library's played and mostPlayed rules hold:
// the most recently played copies, and the top of the play counts, each cut
// to its rule's limit. A rule for all server libraries ranks those of
// servers together and holds this library's share. It returns the ids they
// let go and the mostPlayed tracks to fetch.
func (c *Cache) dynamic(ctx context.Context, lib string, rules []Rule, servers []string) ([]string, []source.Track, error) {
	var lost []string
	var fetch []source.Track
	for _, r := range rules {
		if !r.dynamic() {
			continue
		}
		in := []string{lib}
		if r.Library == "" {
			if !slices.Contains(servers, lib) {
				// lib's rules couldn't be read just now: keep what it holds.
				continue
			}
			in = servers
		}
		l, top, err := c.rank(ctx, lib, r, in)
		lost, fetch = append(lost, l...), append(fetch, top...)
		if err != nil {
			return lost, nil, err
		}
	}
	return lost, fetch, nil
}

// rank is dynamic for one rule over the libraries in. exMu is held from reading
// the copies to writing the coverage: written after a newer ranking, an older
// one would let go of a copy stored in between.
func (c *Cache) rank(ctx context.Context, lib string, r Rule, in []string) (lost []string, fetch []source.Track, err error) {
	c.exMu.Lock()
	defer c.exMu.Unlock()
	c.mu.Lock()
	partial := c.partial[lib]
	// It may have changed or gone since the pass read the rules.
	i := slices.IndexFunc(c.ruleList, r.same)
	if i >= 0 {
		r = c.ruleList[i]
	}
	c.mu.Unlock()
	if i < 0 {
		return nil, nil, nil
	}
	var ids []string
	if r.Kind == KindPlayed {
		refs, err := c.recentlyPlayed(ctx, in, *r.Limit)
		if err != nil {
			return nil, nil, err
		}
		for _, ref := range refs {
			if ref.Library == lib {
				ids = append(ids, ref.ID)
			}
		}
	} else {
		top, known := c.mostPlayed(ctx, in, lib, r.Library == "", *r.Limit)
		if !known {
			// Unread play counts are unknown, not empty: keep what it holds.
			return nil, nil, nil
		}
		for _, t := range top {
			if t.Library == lib {
				ids, fetch = append(ids, t.ID), append(fetch, t)
			}
		}
		if partial {
			// A ranking without the server's counts takes nothing away.
			had, err := covered(ctx, c.db, lib, r.key())
			if err != nil {
				return nil, nil, err
			}
			for id := range had {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	if ids, err = c.withHeld(ctx, lib, r.key(), ids); err != nil {
		return nil, nil, err
	}
	lost, err = c.writeCover(ctx, lib, r.key(), ids, false)
	return lost, fetch, err
}

// withHeld adds to ids the held tracks the rule covers already, so its limit
// lets them go only once they are past.
func (c *Cache) withHeld(ctx context.Context, lib, key string, ids []string) ([]string, error) {
	had, err := column(ctx, c.db, "SELECT id FROM covers WHERE library_id = ? AND rule = ?", lib, key)
	if err != nil {
		return nil, err
	}
	for _, id := range had {
		if c.isHeld(source.Ref{Library: lib, ID: id}) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// recentlyPlayed cuts the played copies of libs, most recent first, to the
// limit.
func (c *Cache) recentlyPlayed(ctx context.Context, libs []string, l Limit) ([]source.Ref, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id, size FROM entries WHERE played > 0 ORDER BY played DESC, rowid DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []source.Ref
	var sizes []int64
	for rows.Next() {
		var ref source.Ref
		var size int64
		if err := rows.Scan(&ref.Library, &ref.ID, &size); err != nil {
			return nil, err
		}
		if slices.Contains(libs, ref.Library) {
			refs, sizes = append(refs, ref), append(sizes, size)
		}
	}
	return refs[:cut(l, sizes)], rows.Err()
}

// mostPlayed cuts the top tracks of libs, as last read from the play
// history, to the limit: from the list of every server library when
// global, else lib's own; known is false while they aren't read. Tracks
// not cached yet count with a guessed size.
func (c *Cache) mostPlayed(ctx context.Context, libs []string, lib string, global bool, l Limit) (top []source.Track, known bool) {
	if global {
		lib = ""
	}
	c.mu.Lock()
	list, known := c.top[lib]
	if global {
		known = known && c.topCovers(libs)
	}
	if len(c.excluded) > 0 {
		list = slices.DeleteFunc(slices.Clone(list), func(t source.Track) bool { return c.excluded[t.Ref()] })
	}
	c.mu.Unlock()
	var sizes []int64
	var sum int64
	for _, t := range list {
		if l.Bytes > 0 && sum > l.Bytes {
			break
		}
		if !slices.Contains(libs, t.Library) {
			continue
		}
		size := int64(guessSize)
		if l.Bytes > 0 {
			_ = c.db.QueryRowContext(ctx, "SELECT size FROM entries WHERE library_id = ? AND id = ?", t.Library, t.ID).Scan(&size)
		}
		top, sizes, sum = append(top, t), append(sizes, size), sum+size
	}
	return top[:cut(l, sizes)], known
}

// wantedIDs are the tracks a sync fetches: everything covered except what
// only played holds, which is fetched as it plays.
func (c *Cache) wantedIDs(ctx context.Context, lib string) []source.Track {
	ids, _ := column(ctx, c.db, "SELECT DISTINCT id FROM covers WHERE library_id = ? AND rule NOT IN (?, ?)", lib, KindPlayed, allPrefix+KindPlayed)
	out := make([]source.Track, len(ids))
	for i, id := range ids {
		out[i] = source.Track{Library: lib, ID: id}
	}
	return out
}

func (c *Cache) setName(ctx context.Context, lib, key, name string) {
	if _, err := c.db.ExecContext(ctx, "INSERT OR REPLACE INTO names (library_id, rule, name) VALUES (?, ?, ?)", lib, key, name); err != nil {
		log.Warnf("cache: library %s, rule %s: keep its name: %v", lib, key, err)
	}
}

// ruleName names a rule's album, artist or server playlist, also while its
// library is off; "" when nothing is known.
func (c *Cache) ruleName(ctx context.Context, r Rule) string {
	if !slices.Contains(itemKinds, r.Kind) {
		return ""
	}
	if r.Kind != KindPlaylist {
		if name := c.cfg.Libraries.Store().ItemName(ctx, r.Library, r.Kind, r.ID); name != "" {
			return name
		}
	}
	var name string
	_ = c.db.QueryRowContext(ctx, "SELECT name FROM names WHERE library_id = ? AND rule = ?", r.Library, r.key()).Scan(&name)
	return name
}
