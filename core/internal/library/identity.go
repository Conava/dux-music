package library

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A new address with the same user name is taken for the same server moved,
// unless the songs found there under the ids the app holds are other ones.
// Until a few were looked up, nothing is read from it into the index and
// no change, play or play queue is sent to it.

const (
	// compareSample songs are looked up, marked ones first.
	compareSample  = 5
	compareTimeout = 30 * time.Second
	// A server that is reachable but fails the lookups for this long counts as
	// the same one.
	compareGiveUp = 24 * time.Hour
	// compareStep is the most one attempt adds to that, so time the app was
	// asleep or closed hardly counts.
	compareStep = 2 * checkEvery
)

var errUncompared = errors.New("can't tell yet whether the new address is the same server")

// Uncompared says whether a library's new address still has to be compared.
func (m *Manager) Uncompared(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.uncompared[id]
}

// addressNotices tell what a changed address holds back or has cleared.
func addressNotices(config map[string]any) []source.Notice {
	if _, held := config[source.ConfigUncompared]; held {
		return []source.Notice{{Code: source.NoticeAddressUnchecked, Message: "New address not verified yet, hearts and ratings are waiting"}}
	}
	if config[source.ConfigOtherServer] == true {
		return []source.Notice{{Code: source.NoticeServerReplaced, Message: "Another server is at this address, waiting changes and downloads were removed"}}
	}
	return nil
}

// settle compares a moved library's server with what the app holds of it. An
// error says it can't be told now.
func (m *Manager) settle(ctx context.Context, id string) error {
	if !m.Uncompared(id) {
		return nil
	}
	m.compareMu.Lock()
	defer m.compareMu.Unlock()
	if !m.Uncompared(id) {
		return nil
	}
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	src, err := m.get(id)
	if err != nil {
		return errUncompared
	}
	lctx, cancel := context.WithTimeout(ctx, compareTimeout)
	defer cancel()
	if p, ok := src.(source.Pinger); ok {
		if _, err := p.Ping(lctx); err != nil {
			delete(m.reached, id)
			log.Infof("library %s: %v: %v", id, errUncompared, err)
			return errUncompared
		}
	}
	other, err := m.compare(lctx, id, src)
	if err != nil && m.waited(ctx, lib) < compareGiveUp {
		log.Infof("library %s: %v: %v", id, errUncompared, err)
		return errUncompared
	}
	if other {
		if err := m.forgetOtherServer(ctx, lctx, id, src); err != nil {
			return err
		}
	}
	return m.arrive(ctx, id, lib.Config["url"], other)
}

// waited adds the time since the last attempt that reached the server to what
// the library's config holds, and returns the sum.
func (m *Manager) waited(ctx context.Context, lib source.Library) time.Duration {
	seconds, _ := lib.Config[source.ConfigUncompared].(float64)
	spent := time.Duration(seconds * float64(time.Second))
	if last, ok := m.reached[lib.ID]; ok {
		spent += min(time.Since(last), compareStep)
	}
	m.reached[lib.ID] = time.Now()
	if err := m.SetConfig(ctx, lib.ID, source.ConfigUncompared, spent.Seconds()); err != nil {
		log.Warnf("library %s: %v", lib.Name, err)
	}
	return spent
}

// compare says whether the server is proven to be another one: at least two of
// the sampled ids, and more than half of the sample, name songs there that
// match neither by title nor by artist. With more than half of the sample
// matching it is the same one. Short of both, an error says that a lookup got no
// answer; "not found" is one.
func (m *Manager) compare(ctx context.Context, id string, src source.Source) (bool, error) {
	ids, err := m.store.sampleTracks(ctx, id, compareSample)
	if err != nil {
		return false, err
	}
	same, different := 0, 0
	var failed error
	for _, track := range ids {
		fits, err := m.fits(ctx, id, src, track)
		switch {
		case errors.Is(err, source.ErrNotFound):
		case err != nil:
			failed = err
		case fits:
			same++
		default:
			different++
		}
	}
	if different >= 2 && different*2 > len(ids) {
		return true, nil
	}
	// A lookup that keeps failing doesn't hold up what the others show.
	if same*2 > len(ids) {
		return false, nil
	}
	return false, failed
}

// fits says whether the server's song of an id is the one the app holds.
func (m *Manager) fits(ctx context.Context, id string, src source.Source, track string) (bool, error) {
	kept, err := m.store.Track(ctx, id, track)
	if err != nil {
		return false, err
	}
	there, err := src.Track(ctx, track)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(there.Title, kept.Title) || kept.Artist != "" && strings.EqualFold(there.Artist, kept.Artist), nil
}

// forgetOtherServer drops what belongs to the old server, the waiting changes
// first so that none reaches the new one. The app's own marks stay, except on
// an id that names another song there; those lctx leaves no time to look up
// stay too.
func (m *Manager) forgetOtherServer(ctx, lctx context.Context, id string, src source.Source) error {
	log.Infof("library %s: another server at the new address", id)
	defer m.endWrites(id)()
	if run := m.catalog.Load(); run != nil {
		if run.hooks.DropPending != nil {
			run.hooks.DropPending(id)
		}
		if run.hooks.DropPlays != nil {
			// At the end, so plays held during the lookups below go too.
			defer run.hooks.DropPlays(id)
		}
	}
	if off := m.offline.Load(); off != nil {
		if err := (*off).Clear(ctx, id); err != nil {
			log.Warnf("library %s: can't forget the old server's downloads: %v", id, err)
		}
	}
	own, err := m.store.ownTracks(ctx, id)
	if err != nil {
		return err
	}
	var reused []string
	for _, track := range own {
		if fits, err := m.fits(lctx, id, src, track); err == nil && !fits {
			reused = append(reused, track)
		}
	}
	return m.store.dropServerMarks(ctx, id, reused)
}

// arrive ends the comparison of the server at url; with another one the old
// catalog goes as well.
func (m *Manager) arrive(ctx context.Context, id string, url any, other bool) error {
	m.cfgMu.Lock()
	lib, err := m.library(ctx, id)
	if err == nil && lib.Config["url"] != url {
		// Saved again meanwhile: that address is compared next.
		err = errUncompared
	}
	if err == nil {
		delete(lib.Config, source.ConfigUncompared)
		if other {
			lib.Config[source.ConfigOtherServer] = true
			keepHearts := true
			err = m.store.UpdateLibraryAccount(ctx, lib, &keepHearts)
		} else {
			err = m.store.UpdateLibrary(ctx, lib)
		}
	}
	m.cfgMu.Unlock()
	if err != nil {
		return err
	}
	if other {
		m.beginForget(id, true)
	}
	m.noteOptions(lib)
	err = m.forgetAccount(ctx, lib)
	m.PublishChanges(ctx)
	return err
}

func (s *Store) sampleTracks(ctx context.Context, libID string, n int) ([]string, error) {
	return s.queryStrings(ctx, `SELECT t.id FROM tracks t WHERE t.library_id = ?1 AND t.path = ''
		ORDER BY EXISTS (SELECT 1 FROM marks m WHERE m.library_id = ?1 AND m.kind = 'track' AND m.id = t.id) DESC, t.id LIMIT ?2`, libID, n)
}

// ownTracks are the tracks with a heart or rating of the app's own.
func (s *Store) ownTracks(ctx context.Context, libID string) ([]string, error) {
	return s.queryStrings(ctx, "SELECT id FROM marks WHERE library_id = ? AND kind = 'track' AND changed_at > 0 AND (favorite = 1 OR rating > 0)", libID)
}

// dropServerMarks removes what the old server's account was known to have, and
// the app's own marks on the reused track ids.
func (s *Store) dropServerMarks(ctx context.Context, libID string, reused []string) error {
	ids, err := json.Marshal(reused)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM marks WHERE library_id = ?1
		AND (changed_at = 0 OR kind = 'track' AND id IN (SELECT value FROM json_each(?2)))`, libID, string(ids))
	return err
}

func (s *Store) queryStrings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// beginForget marks a library's rows as another account's: what is being read
// for it is dropped and no walk starts until they are cleared.
func (m *Manager) beginForget(id string, keepHearts bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accounts[id]++
	m.forgetting[id] = keepHearts
	delete(m.checked, id)
	delete(m.nextWalk, id)
}
