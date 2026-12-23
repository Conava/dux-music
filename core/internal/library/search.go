package library

import (
	"cmp"
	"context"
	"database/sql/driver"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"

	"github.com/Conava/dux-music/core/internal/source"
)

// search_rank(query, title, field, field, year) is searchQuery.rank for the
// raw query text, so a query is ranked the same in SQL and in Go.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("search_rank", 5, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		title, _ := args[1].(string)
		a, _ := args[2].(string)
		b, _ := args[3].(string)
		year, _ := args[4].(int64)
		return int64(parsedQuery(text).rank(title, a, b, int(year))), nil
	})
}

// searchQuery is a query folded like source.Fold (accents and case
// ignored, as in genres and the UI's filter): the whole text and its words.
type searchQuery struct {
	text  string
	whole string
	words []string
}

// lastQuery saves parsing the same query again for every row.
var lastQuery atomic.Pointer[searchQuery]

func parsedQuery(text string) *searchQuery {
	if q := lastQuery.Load(); q != nil && q.text == text {
		return q
	}
	whole := fold(text)
	q := &searchQuery{text: text, whole: whole, words: strings.Fields(whole)}
	lastQuery.Store(q)
	return q
}

// fold is source.Fold, without its allocations for ASCII text.
func fold(s string) string {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return source.Fold(s)
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// Tiers of the whole query in one field.
const (
	tierNone = iota
	tierSubstring
	tierWordStart
	tierPrefix
	tierExact
)

// rank is -1 unless every word of the query is in the title, in a or b, or
// is the year. A match in the title ranks above any in the other fields;
// within a field an exact match beats a prefix, a word start, then any
// substring of the whole query. Words found apart rank last.
func (q *searchQuery) rank(title, a, b string, year int) int {
	title, a, b = fold(title), fold(a), fold(b)
	y := ""
	if year > 0 {
		y = strconv.Itoa(year)
	}
	for _, w := range q.words {
		if w != y && !strings.Contains(title, w) && !strings.Contains(a, w) && !strings.Contains(b, w) {
			return -1
		}
	}
	if q.whole == "" {
		return 0
	}
	if t := tier(title, q.whole); t != tierNone {
		return tierExact + t
	}
	best := max(tier(a, q.whole), tier(b, q.whole))
	if q.whole == y {
		best = tierExact
	}
	return best
}

func tier(field, q string) int {
	switch {
	case field == q:
		return tierExact
	case strings.HasPrefix(field, q):
		return tierPrefix
	}
	found := tierNone
	for i := strings.Index(field, q); i > 0; {
		r, _ := utf8.DecodeLastRuneInString(field[:i])
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return tierWordStart
		}
		found = tierSubstring
		next := strings.Index(field[i+1:], q)
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return found
}

// Search ranks every track, album and artist of a library against the
// query and returns the best limit of each kind, with the usual order of
// each kind among equals. It scans each kind once.
func (s *Store) Search(ctx context.Context, libID, query string, limit int) (source.SearchResult, error) {
	q := parsedQuery(query)
	var res source.SearchResult
	var err error
	// The LIMIT -1 keeps SQLite from flattening the subquery, which would
	// rank every row twice.
	res.Tracks, err = s.queryTracks(ctx, `t.library_id = ?1 AND t.id IN (SELECT id FROM (SELECT id, title,
		search_rank(?2, title, artist, album, year) AS r FROM tracks WHERE library_id = ?1 LIMIT -1)
		WHERE r >= 0 ORDER BY r DESC, lower(title) COLLATE natural_order, id LIMIT ?3)
		ORDER BY search_rank(?2, t.title, t.artist, t.album, t.year) DESC, lower(t.title) COLLATE natural_order, t.id`, libID, query, limit)
	if err != nil {
		return res, err
	}
	res.Albums, err = s.queryAlbums(ctx, libID, `AND al.id IN (SELECT id FROM (SELECT id, name, artist, year,
		search_rank(?2, name, artist, '', year) AS r FROM albums WHERE library_id = ?1 LIMIT -1)
		WHERE r >= 0 ORDER BY r DESC, artist COLLATE NOCASE, year, name COLLATE NOCASE, id LIMIT ?3)`,
		limit, query, limit)
	if err != nil {
		return res, err
	}
	slices.SortStableFunc(res.Albums, func(x, y source.Album) int {
		return cmp.Compare(q.rank(y.Name, y.Artist, "", y.Year), q.rank(x.Name, x.Artist, "", x.Year))
	})
	// Rank the names first, so only the hits are loaded.
	res.Artists, err = s.queryArtists(ctx, libID, `AND ar.id IN (SELECT id FROM (SELECT id, name,
		search_rank(?2, name, '', '', 0) AS r FROM artists WHERE library_id = ?1 LIMIT -1)
		WHERE r >= 0 ORDER BY r DESC, name COLLATE NOCASE, id LIMIT ?3)`, query, limit)
	if err != nil {
		return res, err
	}
	slices.SortStableFunc(res.Artists, func(x, y source.Artist) int {
		return cmp.Compare(q.rank(y.Name, "", "", 0), q.rank(x.Name, "", "", 0))
	})
	return res, nil
}
