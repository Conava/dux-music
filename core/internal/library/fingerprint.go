package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"hash"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

// watchChanges notes what a library holds before a scan of it. The func it
// returns says after the scan whether anything differs: the rows, and the
// server's playlists, which no table holds. It returns nil when it can't tell.
func (m *Manager) watchChanges(ctx context.Context, id string) func(context.Context, source.Source, error) *bool {
	m.mu.RLock()
	unsure := m.unsure[id]
	m.mu.RUnlock()
	_, last, err := m.store.CatalogState(ctx, id)
	first := err == nil && last == 0
	var before [sha256.Size]byte
	known := err == nil && !first && !unsure
	if known {
		before, err = m.store.fingerprint(ctx, id)
		known = err == nil
	}
	return func(ctx context.Context, src source.Source, scanErr error) *bool {
		if scanErr != nil {
			// What it stored before failing is in the next scan's before.
			m.mu.Lock()
			m.unsure[id] = true
			m.mu.Unlock()
			return nil
		}
		lists := m.compareLists(ctx, id, src)
		m.mu.Lock()
		delete(m.unsure, id)
		m.mu.Unlock()
		changed := true
		switch {
		case first:
		case !known:
			return nil
		default:
			after, err := m.store.fingerprint(ctx, id)
			if err != nil {
				return nil
			}
			if after == before {
				if lists == nil {
					return nil
				}
				changed = *lists
			}
		}
		return &changed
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

// fingerprint sums up a library's rows, so a scan can tell whether it changed
// any. The scan generation is left out: every scan writes it.
func (s *Store) fingerprint(ctx context.Context, libID string) ([sha256.Size]byte, error) {
	var out [sha256.Size]byte
	h := sha256.New()
	// Each is ordered by its primary key.
	for _, q := range []string{
		"SELECT * FROM tracks WHERE library_id = ? ORDER BY id",
		"SELECT * FROM albums WHERE library_id = ? ORDER BY id",
		"SELECT * FROM artists WHERE library_id = ? ORDER BY id",
		"SELECT * FROM item_artists WHERE library_id = ? ORDER BY 2, 3, 4",
		"SELECT * FROM marks WHERE library_id = ? ORDER BY kind, id",
		"SELECT * FROM album_moves WHERE library_id = ? ORDER BY old_id",
	} {
		if err := s.hashRows(ctx, h, q, libID); err != nil {
			return out, err
		}
	}
	h.Sum(out[:0])
	return out, nil
}

func (s *Store) hashRows(ctx context.Context, h hash.Hash, q, libID string) error {
	rows, err := s.db.QueryContext(ctx, q, libID)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	values := make([]sql.RawBytes, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	var buf []byte
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		buf = buf[:0]
		for i, v := range values {
			if cols[i] == "scan_gen" {
				continue
			}
			// The length keeps neighbours apart; NULL differs from empty.
			n := 0
			if v != nil {
				n = len(v) + 1
			}
			buf = append(binary.AppendUvarint(buf, uint64(n)), v...)
		}
		h.Write(buf)
	}
	h.Write([]byte{0xff}) // the end of a table
	return rows.Err()
}
