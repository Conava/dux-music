package cache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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

// guard says how short a server's list may be before it is doubted.
type guard int

const (
	trust      guard = iota // the app's own lists, and one just edited here
	guardEmpty              // no tracks at all
	guardHalf               // or under half of what the rule holds
)

// doubtFew is how many tracks can go at once without a doubt: fewer are an edit.
const doubtFew = 10

// guardOf is the guard of a static rule's list. An online catalog's playlist
// has its own, doubtEmpty.
func (c *Cache) guardOf(src source.Source, lib, kind string) guard {
	_, online := src.(source.OnlineCatalog)
	switch {
	case kind == KindFavorites && !c.cfg.Libraries.SyncFavorites(lib), kind == KindPlaylist && online:
		return trust
	case kind == KindFavorites, kind == KindEverything:
		return guardHalf
	}
	return guardEmpty
}

// cover writes what listing n of a static rule found and returns what the rule
// let go. written is false when a listing that started later got there first.
func (c *Cache) cover(ctx context.Context, k listKey, n uint64, ids []string, g guard) (lost []string, written bool, err error) {
	c.exMu.Lock()
	defer c.exMu.Unlock()
	c.mu.Lock()
	newer := c.written[k] > n
	c.mu.Unlock()
	if newer {
		return nil, false, nil
	}
	ids, doubted, err := c.doubtShort(ctx, k, ids, g)
	if err != nil {
		return nil, false, err
	}
	if lost, err = c.writeCover(ctx, k.library, k.key, ids, true); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.written[k] = n
	if l, ok := c.lists[k]; ok {
		l.doubted = doubted
		c.lists[k] = l
	}
	return lost, true, nil
}

// doubtFor is how long a server has to keep listing far less than a rule holds
// before the copies go: an unmounted disk answers as if all were well.
const doubtFor = 24 * time.Hour

// doubtShort adds what the rule holds to a list that is too short to believe
// yet, so new tracks come in and none go.
func (c *Cache) doubtShort(ctx context.Context, k listKey, ids []string, g guard) ([]string, bool, error) {
	if g == trust {
		_, err := c.db.ExecContext(ctx, "DELETE FROM doubts WHERE library_id = ? AND rule = ?", k.library, k.key)
		return ids, false, err
	}
	held, err := covered(ctx, c.db, k.library, k.key)
	if err != nil {
		return nil, false, err
	}
	listed := map[string]bool{}
	for _, id := range ids {
		listed[id] = true
	}
	if refOf(k.key).Kind == KindFavorites {
		gone, err := c.unfavorited(ctx, k)
		if err != nil {
			return nil, false, err
		}
		for _, id := range gone {
			delete(held, id)
		}
	}
	lost := 0
	for id := range held {
		if !listed[id] {
			lost++
		}
	}
	var since int64
	err = c.db.QueryRowContext(ctx, "SELECT since FROM doubts WHERE library_id = ? AND rule = ?", k.library, k.key).Scan(&since)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	// A doubt stands until the list has everything again: what came in since
	// would else make the same answer look long enough.
	short := len(held) > 0 && (len(ids) == 0 || g == guardHalf && lost > doubtFew && lost*2 > len(held))
	if lost > 0 && (short || since != 0) {
		if since == 0 {
			since = time.Now().Unix()
			if _, err := c.db.ExecContext(ctx, "INSERT INTO doubts (library_id, rule, since) VALUES (?, ?, ?)", k.library, k.key, since); err != nil {
				return nil, false, err
			}
		}
		if time.Since(time.Unix(since, 0)) < doubtFor {
			log.Warnf("cache: library %s, rule %s: the server lists %d tracks, %d are held; keeping them for now", k.library, k.key, len(listed), len(held))
			for id := range held {
				ids = append(ids, id)
			}
			return ids, true, nil
		}
	}
	_, err = c.db.ExecContext(ctx, "DELETE FROM doubts WHERE library_id = ? AND rule = ?", k.library, k.key)
	return ids, false, err
}

// unfavorited lists the tracks a favorites rule holds that the app itself no
// longer counts as favorites, so nothing is in doubt about them.
func (c *Cache) unfavorited(ctx context.Context, k listKey) ([]string, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT c.id, coalesce(json_extract(e.track, '$.albumId'), '')
		FROM covers c LEFT JOIN entries e USING (library_id, id) WHERE c.library_id = ? AND c.rule = ?`, k.library, k.key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	albums := map[string]string{}
	for rows.Next() {
		var id, album string
		if err := rows.Scan(&id, &album); err != nil {
			return nil, err
		}
		albums[id] = album
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return c.cfg.Libraries.Store().Unfavorited(ctx, k.library, albums)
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
// as removed, and removing one deletes its copies itself (releaseRule). It
// rereads the rules, so a rule added while a sync ran is kept.
func (c *Cache) dropStale(ctx context.Context, lib string) error {
	// Held throughout: a rule being removed deletes its copies before this can
	// release them.
	c.rulesMu.Lock()
	defer c.rulesMu.Unlock()
	// Before the rules: a key that is new since then belongs to a new rule.
	keys, err := column(ctx, c.db, "SELECT DISTINCT rule FROM covers WHERE library_id = ?", lib)
	if err != nil {
		return err
	}
	c.mu.Lock()
	unread, newer := c.rulesUnread, slices.Clone(c.unknownRules)
	c.mu.Unlock()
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

// releaseRule drops a removed rule's coverage (scope "" is every library) and the rows no other rule holds in one
// transaction. Call unlink with no lock held: it calls the player.
func (c *Cache) releaseRule(ctx context.Context, scope, key string) (unlink func() error, err error) {
	// The rule is saved as removed, so this has to follow.
	ctx = context.WithoutCancel(ctx)
	c.exMu.Lock()
	defer c.exMu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	const of = "rule = ?1 AND (?2 = '' OR library_id = ?2)"
	gone, err := refsAndFiles(ctx, tx, `DELETE FROM entries WHERE (library_id, id) IN (SELECT library_id, id FROM covers WHERE `+of+`)
		AND NOT EXISTS (SELECT 1 FROM covers o WHERE o.library_id = entries.library_id AND o.id = entries.id
			AND NOT (o.rule = ?1 AND (?2 = '' OR o.library_id = ?2)))
		RETURNING library_id, id, file`, key, scope)
	if err != nil {
		return nil, err
	}
	released, err := refsAndFiles(ctx, tx, "DELETE FROM covers WHERE "+of+" RETURNING library_id, id, ''", key, scope)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return func() error {
		c.changes.Add(1)
		err := c.unlink(gone)
		c.touch(released.refs...)
		return err
	}, nil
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
func (c *Cache) wantedIDs(ctx context.Context, lib string) ([]source.Track, error) {
	ids, err := column(ctx, c.db, "SELECT DISTINCT id FROM covers WHERE library_id = ? AND rule NOT IN (?, ?)", lib, KindPlayed, allPrefix+KindPlayed)
	if err != nil {
		return nil, err
	}
	out := make([]source.Track, len(ids))
	for i, id := range ids {
		out[i] = source.Track{Library: lib, ID: id}
	}
	return out, nil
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
