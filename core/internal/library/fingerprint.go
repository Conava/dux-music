package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"hash/maphash"
	"slices"
	"sync"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// watchChanges notes what a library's lists show before a scan of it, unless
// that is known. The func it returns fills in what the scan changed: the rows,
// and the server's playlists, which no table holds.
func (m *Manager) watchChanges(ctx context.Context, id string) func(context.Context, source.Source, *source.ScanStats) {
	_, last, err := m.store.CatalogState(ctx, id)
	// Until a server's first sync completes its lists come live from it, so
	// what the tables gain says nothing about them.
	first := err == nil && last == 0
	if !first {
		m.shownOf(id).note(ctx, m.store, id)
	}
	return func(ctx context.Context, src source.Source, stats *source.ScanStats) {
		lists := m.compareLists(ctx, id, src)
		items := m.touched(ctx, id)
		if first {
			stats.Changed = new(true)
			return
		}
		if items == nil {
			return
		}
		stats.Items = nameable(items)
		switch {
		case count(items) > 0:
			stats.Changed = new(true)
		default:
			stats.Changed = lists
		}
	}
}

// compareLists says whether the playlists of a source differ from those it had
// at its last scan, nil when it can't tell. A source without any never does.
func (m *Manager) compareLists(ctx context.Context, id string, src source.Source) *bool {
	p, ok := src.(source.Playlists)
	if !ok {
		return new(bool)
	}
	ctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
	defer cancel()
	list, err := p.Playlists(ctx)
	data, jerr := json.Marshal(list)
	m.mu.Lock()
	defer m.mu.Unlock()
	last, had := m.lists[id]
	if err != nil || jerr != nil {
		log.Debugf("library %s: read playlists: %v", id, err)
		delete(m.lists, id)
		return nil
	}
	sum := sha256.Sum256(data)
	m.lists[id] = sum
	if !had {
		return nil
	}
	changed := sum != last
	return &changed
}

// maxNamed is how many items an event names; past it a client reloads.
const maxNamed = 1000

func count(i *source.Items) int { return len(i.Tracks) + len(i.Albums) + len(i.Artists) }

func nameable(i *source.Items) *source.Items {
	if i == nil || count(i) > maxNamed {
		return nil
	}
	return i
}

// shownRows is what a library's lists showed when listeners last heard of a
// change. It is kept between scans, so rows stored outside of one are named by
// the next, and so are those a failed scan stored.
type shownRows struct {
	mu   sync.Mutex
	rows *rowSums
}

func (m *Manager) shownOf(id string) *shownRows {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shown[id] == nil {
		m.shown[id] = &shownRows{}
	}
	return m.shown[id]
}

func (r *shownRows) note(ctx context.Context, s *Store, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rows != nil {
		return
	}
	rows, err := s.rowSums(ctx, id)
	if err != nil {
		log.Debugf("library %s: read rows: %v", id, err)
		return
	}
	r.rows = rows
}

// touched names what a library's lists show differently since the last call,
// nil when that isn't known.
func (m *Manager) touched(ctx context.Context, id string) *source.Items {
	r := m.shownOf(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	now, err := m.store.rowSums(ctx, id)
	if err != nil {
		// The next call still compares with what listeners know.
		log.Debugf("library %s: read rows: %v", id, err)
		return nil
	}
	before := r.rows
	r.rows = now
	if before == nil {
		return nil
	}
	return &source.Items{
		Tracks:  differing(before.tracks, now.tracks),
		Albums:  differing(before.albums, now.albums),
		Artists: differing(before.artists, now.artists),
	}
}

// rowSums is a hash of every row a library's lists show, by id.
type rowSums struct{ tracks, albums, artists map[string]uint64 }

// differing lists the ids that are new, gone or have another hash.
func differing(a, b map[string]uint64) []string {
	out := []string{}
	for id, sum := range b {
		if old, ok := a[id]; !ok || old != sum {
			out = append(out, id)
		}
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (s *Store) rowSums(ctx context.Context, libID string) (*rowSums, error) {
	var out rowSums
	for _, q := range []struct {
		into  *map[string]uint64
		query string
	}{
		{&out.tracks, "SELECT t.id, " + trackCols + tracksFrom + "WHERE t.library_id = ?"},
		{&out.albums, "SELECT " + albumCols + " FROM albums al WHERE al.library_id = ? AND al.listed = 1"},
		{&out.artists, "SELECT " + artistCols + " FROM artists ar WHERE ar.library_id = ?"},
	} {
		sums, err := s.hashRows(ctx, q.query, libID)
		if err != nil {
			return nil, err
		}
		*q.into = sums
	}
	return &out, nil
}

var rowSeed = maphash.MakeSeed()

// hashRows hashes each row of a query whose first column is the id.
func (s *Store) hashRows(ctx context.Context, q, libID string) (map[string]uint64, error) {
	rows, err := s.db.QueryContext(ctx, q, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]sql.RawBytes, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	out := map[string]uint64{}
	var buf []byte
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		buf = buf[:0]
		for _, v := range values {
			// The length keeps neighbours apart; NULL differs from empty.
			n := 0
			if v != nil {
				n = len(v) + 1
			}
			buf = append(binary.AppendUvarint(buf, uint64(n)), v...)
		}
		out[string(values[0])] = maphash.Bytes(rowSeed, buf)
	}
	return out, rows.Err()
}
