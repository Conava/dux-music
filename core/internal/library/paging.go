package library

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// orderKey is one term of a track order.
type orderKey struct {
	expr string
	desc bool
}

const noCase = " COLLATE NOCASE"

// trackOrders is the order for each source.Sort* key; ties fall back to album
// artist, album, disc, track, and the id keeps pages stable.
var trackOrders = func() map[string][]orderKey {
	rest := []orderKey{{expr: "t.album_artist" + noCase}, {expr: "t.album" + noCase}, {expr: "t.disc_no"}, {expr: "t.track_no"}, {expr: "t.id"}}
	after := func(k orderKey) []orderKey { return append([]orderKey{k}, rest...) }
	return map[string][]orderKey{
		source.SortDefault: rest,
		source.SortTitle:   after(orderKey{expr: "t.title" + noCase}),
		source.SortAlbum:   after(orderKey{expr: "t.album" + noCase}),
		source.SortYear:    after(orderKey{expr: "coalesce(nullif(a.original_year, 0), nullif(t.original_year, 0), t.year)"}),
		// A track without an album row comes last.
		source.SortAdded: after(orderKey{expr: "coalesce(a.added, -1)", desc: true}),
	}
}()

func orderBy(keys []orderKey) string {
	terms := make([]string, len(keys))
	for i, k := range keys {
		terms[i] = k.expr
		if k.desc {
			terms[i] += " DESC"
		}
	}
	return strings.Join(terms, ", ")
}

// afterKey is the condition for the rows that follow a row with the values
// last, one parameter per key. Only the first key may be descending.
func afterKey(keys []orderKey, last []any) (string, []any) {
	row := func(keys []orderKey) string {
		exprs := make([]string, len(keys))
		for i, k := range keys {
			exprs[i] = k.expr
		}
		return "(" + strings.Join(exprs, ", ") + ") > (?" + strings.Repeat(", ?", len(keys)-1) + ")"
	}
	if !keys[0].desc {
		// The bound on the first key repeats part of the row value comparison: SQLite seeks an index by it, not by
		// the row value with its collation.
		return keys[0].expr + " >= ? AND " + row(keys), append([]any{last[0]}, last...)
	}
	first := keys[0].expr
	return "(" + first + " < ? OR " + first + " = ? AND " + row(keys[1:]) + ")", append([]any{last[0]}, last...)
}

// A reader that asks for the page after the one it got goes on after that
// page's last row: skipping by count gets slower with every page.
const (
	cursorKeep = time.Minute
	cursorMax  = 16
)

type cursorAt struct {
	library, sort string
	offset        int
}

type cursor struct {
	last []any
	at   time.Time
}

type cursors struct {
	mu   sync.Mutex
	kept map[cursorAt]cursor
}

// take removes and returns the last row before at, nil when none is kept.
func (c *cursors) take(at cursorAt) []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.kept[at]
	delete(c.kept, at)
	if !ok || time.Since(got.at) > cursorKeep {
		return nil
	}
	return got.last
}

func (c *cursors) put(at cursorAt, last []any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kept == nil {
		c.kept = map[cursorAt]cursor{}
	}
	if _, ok := c.kept[at]; !ok && len(c.kept) >= cursorMax {
		var oldest cursorAt
		var when time.Time
		for k, v := range c.kept {
			if when.IsZero() || v.at.Before(when) {
				oldest, when = k, v.at
			}
		}
		delete(c.kept, oldest)
	}
	c.kept[at] = cursor{last: last, at: time.Now()}
}

// TrackPage is one page of a library's tracks in the order q.Sort asks for.
func (s *Store) TrackPage(ctx context.Context, libID string, q source.TrackQuery) (source.TrackPage, error) {
	keys, ok := trackOrders[q.Sort]
	if !ok {
		return source.TrackPage{}, fmt.Errorf("sort %q is not title, album, year or added", q.Sort)
	}
	page := source.TrackPage{Sort: q.Sort}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks WHERE library_id = ?", libID).Scan(&page.Total); err != nil {
		return page, err
	}
	limit, offset := q.Limit, max(q.Offset, 0)
	if limit <= 0 {
		limit = -1
	}
	where, args, skip := "t.library_id = ?", []any{libID}, offset
	if offset > 0 {
		if last := s.cursors.take(cursorAt{libID, q.Sort, offset}); last != nil {
			cond, params := afterKey(keys, last)
			where, args, skip = where+" AND "+cond, append(args, params...), 0
		}
	}
	// The page's ids are picked first, so sorting and skipping read no other columns.
	picked := "SELECT t.id FROM tracks t "
	if q.Sort == source.SortAdded || q.Sort == source.SortYear {
		picked = "SELECT t.id" + tracksFrom
	}
	picked += "WHERE " + where + " ORDER BY " + orderBy(keys) + " LIMIT ? OFFSET ?"
	args = append([]any{libID}, append(args, limit, skip)...)
	var err error
	// The unary plus keeps the outer order off tracks_order: walking it to find the picked ids reads every row before
	// the page.
	page.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND t.id IN ("+picked+") ORDER BY +"+orderBy(keys), args...)
	if err == nil && limit > 0 && len(page.Tracks) == limit {
		s.keepCursor(ctx, cursorAt{libID, q.Sort, offset + limit}, keys, page.Tracks[limit-1].ID)
	}
	return page, err
}

// keepCursor notes the order values of the last row of a page. A failure only
// costs the next page its shortcut.
func (s *Store) keepCursor(ctx context.Context, at cursorAt, keys []orderKey, id string) {
	exprs := make([]string, len(keys))
	last := make([]any, len(keys))
	into := make([]any, len(keys))
	for i, k := range keys {
		// The bare column: a collation doesn't change the value read.
		exprs[i] = strings.TrimSuffix(k.expr, noCase)
		into[i] = &last[i]
	}
	err := s.db.QueryRowContext(ctx, "SELECT "+strings.Join(exprs, ", ")+tracksFrom+"WHERE t.library_id = ? AND t.id = ?", at.library, id).Scan(into...)
	if err == nil {
		s.cursors.put(at, last)
	}
}
