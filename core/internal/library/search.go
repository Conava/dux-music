package library

import (
	"cmp"
	"context"
	"database/sql/driver"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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
	return q.rankFolded(fold(title), fold(a), fold(b), year)
}

// rankFolded is rank for fields that went through fold already.
func (q *searchQuery) rankFolded(title, a, b string, year int) int {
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

// A track is ranked from a row in memory: reading and folding every row of a large library for each key typed takes
// too long. The rows are read on the first search and dropped after searchKeep without one.
const searchKeep = 30 * time.Second

type searchRow struct {
	id, title, artist, album string // title, artist and album folded
	// order is the title as equal ranks sort it: ASCII letters lower-cased, as SQL's lower() does.
	order string
	year  int
}

type searchIndex struct {
	mu      sync.Mutex
	version int64
	libs    map[string][]searchRow
	drop    *time.Timer
}

// check returns the kept rows of the library, after dropping every row read before the last change to the tracks.
func (x *searchIndex) check(version int64, libID string) ([]searchRow, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if version != x.version {
		x.version, x.libs = version, nil
	}
	if x.drop == nil {
		x.drop = time.AfterFunc(searchKeep, x.release)
	} else {
		x.drop.Reset(searchKeep)
	}
	rows, ok := x.libs[libID]
	return rows, ok
}

func (x *searchIndex) keep(version int64, libID string, rows []searchRow) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if version != x.version {
		return
	}
	if x.libs == nil {
		x.libs = map[string][]searchRow{}
	}
	x.libs[libID] = rows
}

func (x *searchIndex) release() {
	x.mu.Lock()
	x.libs = nil
	x.mu.Unlock()
	debug.FreeOSMemory()
}

func (x *searchIndex) close() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.libs = nil
	if x.drop != nil {
		x.drop.Stop()
	}
}

func (s *Store) searchRows(ctx context.Context, libID string) ([]searchRow, error) {
	var version int64
	if err := s.db.QueryRowContext(ctx, "SELECT v FROM search_version").Scan(&version); err != nil {
		return nil, err
	}
	if kept, ok := s.index.check(version, libID); ok {
		return kept, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, title, artist, album, year FROM tracks WHERE library_id = ?", libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// An artist's or album's name is held once for all its tracks.
	folded := map[string]string{}
	once := func(name string) string {
		f, ok := folded[name]
		if !ok {
			f = fold(name)
			folded[name] = f
		}
		return f
	}
	out := []searchRow{}
	for rows.Next() {
		var r searchRow
		var title, artist, album string
		if err := rows.Scan(&r.id, &title, &artist, &album, &r.year); err != nil {
			return nil, err
		}
		r.title, r.order, r.artist, r.album = fold(title), lowerASCII(title), once(artist), once(album)
		// Mostly the same text, held once.
		if r.order == r.title {
			r.order = r.title
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.index.keep(version, libID, out)
	return out, nil
}

func lowerASCII(s string) string {
	for i := range len(s) {
		if 'A' <= s[i] && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// bestTracks ranks every row and returns the ids of the best limit: by rank, then title, then id.
func bestTracks(q *searchQuery, rows []searchRow, limit int) []string {
	type hit struct {
		rank      int
		order, id string
	}
	before := func(a, b hit) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), naturalCompare(a.order, b.order), strings.Compare(a.id, b.id))
	}
	var best []hit
	for i := range rows {
		r := &rows[i]
		rank := q.rankFolded(r.title, r.artist, r.album, r.year)
		if rank < 0 {
			continue
		}
		h := hit{rank, r.order, r.id}
		if len(best) >= limit && (limit <= 0 || before(h, best[limit-1]) >= 0) {
			continue
		}
		at, _ := slices.BinarySearchFunc(best, h, before)
		best = slices.Insert(best, at, h)
		best = best[:min(len(best), limit)]
	}
	ids := make([]string, len(best))
	for i, h := range best {
		ids[i] = h.id
	}
	return ids
}

func (s *Store) searchTracks(ctx context.Context, libID string, q *searchQuery, limit int) ([]source.Track, error) {
	rows, err := s.searchRows(ctx, libID)
	if err != nil {
		return nil, err
	}
	ids := bestTracks(q, rows, limit)
	found, err := s.TracksByID(ctx, libID, ids)
	if err != nil {
		return nil, err
	}
	out := []source.Track{}
	for _, id := range ids {
		if t, ok := found[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// Search ranks every track, album and artist of a library against the
// query and returns the best limit of each kind, with the usual order of
// each kind among equals.
func (s *Store) Search(ctx context.Context, libID, query string, limit int) (source.SearchResult, error) {
	q := parsedQuery(query)
	var res source.SearchResult
	var err error
	res.Tracks, err = s.searchTracks(ctx, libID, q, limit)
	if err != nil {
		return res, err
	}
	// The LIMIT -1 keeps SQLite from flattening the subquery, which would
	// rank every row twice.
	res.Albums, err = s.queryAlbums(ctx, libID, `AND al.id IN (SELECT id FROM (SELECT id, name, artist, coalesce(nullif(original_year, 0), year) AS year,
		search_rank(?2, name, artist, '', coalesce(nullif(original_year, 0), year)) AS r FROM albums WHERE library_id = ?1 LIMIT -1)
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
