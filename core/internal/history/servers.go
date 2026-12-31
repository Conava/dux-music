package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Server counts are refreshed only when Top asks: the cheap refresh (a
// server's PlayStats, or its RecentPlays) at most every recentEvery, a full
// read through TrackPager at most every fullEvery, in the background.
const (
	recentEvery  = 15 * time.Minute
	fullEvery    = 24 * time.Hour
	retryAfter   = time.Minute
	fullRetry    = time.Hour
	fetchTimeout = 30 * time.Second
	fullTimeout  = time.Hour
)

// pagePause keeps a full read gentle on the server; tests set it to 0.
var pagePause = 250 * time.Millisecond

// maxServerTracks bounds a full read (500 per page).
var maxServerTracks = 200_000

const (
	refreshRecent = "recent_at"
	refreshFull   = "full_at"
)

// serverQuery reads one server's counts, with how many of this device's plays
// came after they were read, and what kind groups by.
func serverQuery(kind string) string {
	extra := ""
	switch kind {
	case source.ItemAlbum:
		extra = ", " + jsonOf("c.track", "albumId")
	case source.ItemArtist:
		extra = ", " + artistColumns("c.track")
	}
	return `SELECT c.track_id, c.count, c.last, (SELECT COUNT(*) FROM tracks t JOIN listens l ON l.track = t.id AND l.counted = 1
		WHERE t.library = c.library AND t.track_id = c.track_id AND l.id >= c.at * 1000)` + extra + `
		FROM server_counts c WHERE c.library = ? AND json_valid(CAST(c.track AS TEXT))`
}

// merge lays the servers' counts over this device's plays. A server count
// already holds this device's scrobbled plays, so a track counts max(local
// plays, server count + local plays since the server's count was read).
func (s *Store) merge(ctx context.Context, kind string, local []played) ([]played, error) {
	index := map[string]int{}
	for i, p := range local {
		index[key(p.library, p.id)] = i
	}
	out := local
	libs, serversErr := s.refreshServers(ctx)
	for _, lib := range libs {
		rows, err := s.db.QueryContext(ctx, serverQuery(kind), lib)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			p := played{library: lib}
			var after int
			var album sql.NullString
			var a artistScan
			dest := []any{&p.id, &p.n, &p.last, &after}
			switch kind {
			case source.ItemAlbum:
				dest = append(dest, &album)
			case source.ItemArtist:
				dest = append(dest, a.targets()...)
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, err
			}
			p.n += after
			p.album = album.String
			if kind == source.ItemArtist {
				p.artists = a.refs()
			}
			if i, ok := index[key(lib, p.id)]; ok {
				p.n, p.last = max(p.n, out[i].n), max(p.last, out[i].last)
				out[i] = p
				continue
			}
			index[key(lib, p.id)] = len(out)
			out = append(out, p)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, serversErr
}

// errNoServers comes with a top list that lacks the servers' counts.
var errNoServers = errors.New("can't tell which sources are servers")

// shown is Top for a view, which shows what there is without the servers' counts.
func (s *Store) shown(ctx context.Context, kind string, limit int, recent bool) ([]Count, error) {
	out, err := s.Top(ctx, kind, limit, recent)
	if errors.Is(err, errNoServers) {
		log.Warnf("history: %v", err)
		err = nil
	}
	return out, err
}

// hasCounts says whether a server reports play counts that refreshServers reads.
func hasCounts(src source.Source) bool {
	switch src.(type) {
	case source.PlayStats:
		return true
	case source.RecentPlays:
		_, ok := src.(source.TrackPager)
		return ok
	}
	return false
}

// Counted says whether library's own play counts are in the top list: a whole
// read of them is stored for the present account, or it has none to read.
// Ask before Top, so a read ending in between can't vouch for an older list.
func (s *Store) Counted(ctx context.Context, library string) bool {
	if s.Sources == nil {
		return true
	}
	srcs, err := s.Sources(ctx)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(srcs, func(src source.Source) bool { return src.Library().ID == library })
	switch {
	case i < 0:
		return false
	case !hasCounts(srcs[i]):
		return true
	}
	var counted bool
	_ = s.db.QueryRowContext(ctx, "SELECT counted FROM server_refresh WHERE library = ?", library).Scan(&counted)
	return counted
}

// Announce has a change in the stored server counts published on Topic.
func (s *Store) Announce(publish func(topic string, data any)) {
	f := func(data map[string]any) { publish(Topic, data) }
	s.announce.Store(&f)
}

// refreshServers starts what is due in the background and returns the
// libraries whose stored counts count: the working servers.
func (s *Store) refreshServers(ctx context.Context) ([]string, error) {
	if s.Sources == nil {
		return nil, nil
	}
	srcs, err := s.Sources(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoServers, err)
	}
	var libs []string
	for _, src := range srcs {
		lib := src.Library().ID
		switch x := src.(type) {
		case source.PlayStats:
			libs = append(libs, lib)
			s.start(ctx, lib, refreshRecent, recentEvery, retryAfter, fetchTimeout, func(ctx context.Context) error {
				tracks, err := x.PlayStats(ctx)
				if err != nil {
					return err
				}
				return s.store(ctx, lib, tracks, true)
			})
		case source.RecentPlays:
			tp, ok := src.(source.TrackPager)
			if !ok {
				continue
			}
			libs = append(libs, lib)
			s.start(ctx, lib, refreshRecent, recentEvery, retryAfter, fetchTimeout, func(ctx context.Context) error {
				tracks, err := x.RecentPlays(ctx)
				if err != nil {
					return err
				}
				return s.store(ctx, lib, tracks, false)
			})
			s.start(ctx, lib, refreshFull, fullEvery, fullRetry, fullTimeout, func(ctx context.Context) error {
				return s.readAll(ctx, lib, tp)
			})
		}
	}
	return libs, nil
}

// start runs refresh in the background when col is due, until Close.
func (s *Store) start(ctx context.Context, lib, col string, every, retry, timeout time.Duration, fn func(context.Context) error) {
	if !s.due(ctx, lib, col, every) {
		return
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.bg.Err() != nil {
		return
	}
	s.work.Go(func() { s.refresh(s.bg, lib, col, every, retry, timeout, fn) })
}

func (s *Store) due(ctx context.Context, lib, col string, every time.Duration) bool {
	var at int64
	_ = s.db.QueryRowContext(ctx, "SELECT "+col+" FROM server_refresh WHERE library = ?", lib).Scan(&at)
	return s.now().Sub(time.Unix(at, 0)) >= every
}

// refresh runs fn when col is due, one run per library and kind at a time;
// a caller that finds one running waits for it (or for its ctx). A failed
// run is tried again after retry.
func (s *Store) refresh(ctx context.Context, lib, col string, every, retry, timeout time.Duration, fn func(context.Context) error) {
	k := key(lib, col)
	s.mu.Lock()
	done, busy := s.fetching[k]
	if !busy {
		done = make(chan struct{})
		s.fetching[k] = done
	}
	s.mu.Unlock()
	if busy {
		select {
		case <-done:
		case <-ctx.Done():
		}
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.fetching, k)
		close(done)
		s.mu.Unlock()
	}()
	// Checked only while holding the slot: a run that ended between the check
	// and the claim has already stored its time.
	if !s.due(ctx, lib, col, every) {
		return
	}
	// The store's lifetime, not the caller's: the read fills it for later.
	fctx, cancel := context.WithTimeout(s.bg, timeout)
	defer cancel()
	fctx = context.WithValue(fctx, epochKey{}, s.epoch(lib))
	at := s.now()
	if err := fn(fctx); errors.Is(err, errForgotten) {
		return
	} else if err != nil {
		log.Infof("play counts of library %s: %v", lib, err)
		at = at.Add(retry - every)
	}
	err := s.current(fctx, lib, func() error {
		_, err := s.db.ExecContext(s.bg, `INSERT INTO server_refresh (library, `+col+`) VALUES (?, ?)
			ON CONFLICT (library) DO UPDATE SET `+col+` = excluded.`+col, lib, at.Unix())
		return err
	})
	if err != nil && !errors.Is(err, errForgotten) && s.bg.Err() == nil {
		log.Warnf("history: %v", err)
	}
	s.mu.Lock()
	changed := s.changed[lib]
	delete(s.changed, lib)
	s.mu.Unlock()
	if f := s.announce.Load(); changed && f != nil {
		(*f)(map[string]any{"type": "counts", "library": lib})
	}
}

// readAll reads every track of a server page by page and keeps the played
// ones; tracks the read didn't see as played are dropped.
func (s *Store) readAll(ctx context.Context, lib string, tp source.TrackPager) error {
	gen := s.now().UnixNano()
	for offset := 0; ; {
		if offset >= maxServerTracks {
			// What wasn't read keeps the counts it had.
			log.Warnf("play counts of library %s: more than %d tracks, read up to there", lib, maxServerTracks)
			return s.counted(ctx, lib)
		}
		page, err := tp.TrackPage(ctx, source.TrackQuery{Offset: offset, Limit: 500})
		if err != nil {
			return err
		}
		if err := s.write(ctx, lib, page.Tracks, gen); err != nil {
			return err
		}
		offset += len(page.Tracks)
		// An estimated total may stop short, so only an empty page ends those.
		if len(page.Tracks) == 0 || !page.Estimated && offset >= page.Total {
			break
		}
		select {
		case <-time.After(pagePause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.sweep(ctx, lib, gen)
}

// counted marks a library's counts as read.
func (s *Store) counted(ctx context.Context, lib string) error {
	return s.current(ctx, lib, func() error {
		_, err := s.db.ExecContext(ctx, `INSERT INTO server_refresh (library, counted) VALUES (?, 1)
			ON CONFLICT (library) DO UPDATE SET counted = 1 WHERE counted = 0`, lib)
		if err == nil {
			s.markChanged(lib)
		}
		return err
	})
}

// sweep ends a whole read: it drops the counts the read didn't see and marks
// the library counted.
func (s *Store) sweep(ctx context.Context, lib string, gen int64) error {
	return s.current(ctx, lib, func() error {
		res, err := s.db.ExecContext(ctx, "DELETE FROM server_counts WHERE library = ? AND gen < ?", lib, gen)
		if err != nil {
			return err
		}
		dropped, _ := res.RowsAffected()
		res, err = s.db.ExecContext(ctx, `INSERT INTO server_refresh (library, counted) VALUES (?, 1)
			ON CONFLICT (library) DO UPDATE SET counted = 1 WHERE counted = 0`, lib)
		if err != nil {
			return err
		}
		// Told also when no count moved: becoming counted is news on its own.
		if marked, _ := res.RowsAffected(); dropped > 0 || marked > 0 {
			s.markChanged(lib)
		}
		return nil
	})
}

func (s *Store) markChanged(lib string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed[lib] = true
}

// store writes a refresh; whole replaces the library's counts (the server
// listed all its played tracks).
func (s *Store) store(ctx context.Context, lib string, tracks []source.Track, whole bool) error {
	gen := s.now().UnixNano()
	if err := s.write(ctx, lib, tracks, gen); err != nil || !whole {
		return err
	}
	return s.sweep(ctx, lib, gen)
}

func (s *Store) write(ctx context.Context, lib string, tracks []source.Track, gen int64) error {
	return s.current(ctx, lib, func() error { return s.writeRows(ctx, lib, tracks, gen) })
}

func (s *Store) writeRows(ctx context.Context, lib string, tracks []source.Track, gen int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := s.now().Unix()
	changed := false
	for _, t := range tracks {
		if t.PlayCount <= 0 && t.LastPlayed <= 0 {
			continue
		}
		t.Library = lib
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		var count int
		var last int64
		err = tx.QueryRowContext(ctx, "SELECT count, last FROM server_counts WHERE library = ? AND track_id = ?", lib, t.ID).Scan(&count, &last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		changed = changed || err != nil || count != max(t.PlayCount, 0) || last != t.LastPlayed
		if _, err := tx.ExecContext(ctx, `INSERT INTO server_counts VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (library, track_id) DO UPDATE SET count = excluded.count, last = excluded.last,
				at = excluded.at, gen = excluded.gen, track = excluded.track`,
			lib, t.ID, max(t.PlayCount, 0), t.LastPlayed, at, gen, data); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if changed {
		s.markChanged(lib)
	}
	return nil
}

// errForgotten ends a read that began before its library's account changed.
var errForgotten = errors.New("the source's account changed during the read")

type epochKey struct{}

func (s *Store) epoch(lib string) int {
	s.forgetMu.RLock()
	defer s.forgetMu.RUnlock()
	return s.epochs[lib]
}

// current runs write only while the read ctx belongs to the library's present account; a ctx
// without an epoch is not a read and always passes.
func (s *Store) current(ctx context.Context, lib string, write func() error) error {
	s.forgetMu.RLock()
	defer s.forgetMu.RUnlock()
	if e, ok := ctx.Value(epochKey{}).(int); ok && e != s.epochs[lib] {
		return errForgotten
	}
	return write()
}

// ForgetServer drops a library's server play counts when it acts as another
// account, and with them the reads still running for the old one; the plays
// counted here stay.
func (s *Store) ForgetServer(ctx context.Context, lib string) error {
	s.forgetMu.Lock()
	defer s.forgetMu.Unlock()
	if s.epochs == nil {
		s.epochs = map[string]int{}
	}
	s.epochs[lib]++
	for _, table := range []string{"server_counts", "server_refresh"} {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE library = ?", lib); err != nil {
			return err
		}
	}
	return nil
}
