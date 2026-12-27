package library

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/logtext"
	"github.com/Conava/dux-music/core/internal/source"
)

// With Sync favorites off, the artists an account follows are still the
// account's: its subscriptions are read and nothing is sent. A follow or
// unfollow made in the app meanwhile stays over what the account says. Such a
// mark has changed_at > 0; an unfollow also has hearted_at = 0, which tells it
// from a follow that earlier versions cleared with the likes.

// keepsFollows is the source's followed list, for one whose artist hearts are
// subscriptions.
func keepsFollows(src source.Source) (source.Follows, bool) {
	f, ok := src.(source.Follows)
	return f, ok && slices.Contains(source.Capabilities(src), source.CapSubscribe)
}

// takeFollows is takeFavorites for a library with Sync favorites off.
func (m *Manager) takeFollows(ctx context.Context, id string, src source.Source, hooks CatalogHooks, force bool) error {
	f, ok := keepsFollows(src)
	if !ok {
		return nil
	}
	account := m.account(id)
	followed, err := f.FollowedArtists(ctx)
	if errors.Is(err, source.ErrSignInRefused) {
		return err
	}
	if err != nil {
		log.Infof("library %s: followed artists: %s", id, logtext.Clean(err.Error()))
		if force {
			return err
		}
		return nil
	}
	m.applyFollows(ctx, id, src, account, followed, hooks, force)
	return nil
}

// applyFollows stores the account's followed artists unless Sync favorites
// went on or the account changed while they were read.
func (m *Manager) applyFollows(ctx context.Context, id string, src source.Source, account int, followed []source.Artist, hooks CatalogHooks, force bool) {
	if !m.optMu.LockLive(ctx) {
		return
	}
	var changes []MarkChange
	var err error
	if !m.SyncFavorites(id) && m.current(id, src, account) {
		force = m.seenShortAgain(ctx, id, followed) || force
		changes, err = m.store.ApplyFollows(ctx, id, followed, force)
	}
	m.optMu.Unlock()
	if err != nil {
		log.Warnf("library %s: store followed artists: %v", id, err)
	}
	// Outside the lock: listeners list the libraries again.
	if len(changes) > 0 {
		m.store.Changed(id, nil)
	}
	m.marked(ctx, id, changes, hooks)
}

// Up to this many stored follows, a short list is believed at once.
const handfulOfFollows = 5

// shortFollowsSeen is a short list of follows and when it was first read.
type shortFollowsSeen struct {
	ids string
	at  time.Time
}

func followedKey(followed []source.Artist) string {
	ids := make([]string, 0, len(followed))
	for _, a := range followed {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), "\n")
}

// believesShort says whether this short list was already read long enough ago.
func (m *Manager) believesShort(id string, followed []source.Artist) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen, ok := m.shorts[id]
	return ok && seen.ids == followedKey(followed) && time.Since(seen.at) >= m.confirmShortAfter
}

// seenShortAgain is believesShort that notes a short list it hasn't seen, and
// forgets the last one once a list isn't short.
func (m *Manager) seenShortAgain(ctx context.Context, id string, followed []source.Artist) bool {
	_, short, err := m.store.FollowsShort(ctx, id, followed)
	again := short && m.believesShort(id, followed)
	key := followedKey(followed)
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case err != nil:
	case !short || again:
		delete(m.shorts, id)
	case m.shorts[id].ids != key:
		m.shorts[id] = shortFollowsSeen{key, time.Now()}
	}
	return again
}

// LocalFollows are the artists followed and unfollowed in the app that the
// account doesn't hear of; none with Sync favorites on.
func (m *Manager) LocalFollows(ctx context.Context, id string) (followed, unfollowed []string, err error) {
	if m.SyncFavorites(id) {
		return nil, nil, nil
	}
	return m.store.LocalFollows(ctx, id)
}

// ApplyFollows makes a library's followed artists what its account lists and
// gives new ones their row. Follows and unfollows made in the app stay. A list
// too short to believe is an error unless force is set.
func (s *Store) ApplyFollows(ctx context.Context, libID string, followed []source.Artist, force bool) ([]MarkChange, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	have, err := accountFollows(ctx, tx, libID)
	if err != nil {
		return nil, err
	}
	if _, short := shortFollows(followed, have); short && !force {
		return nil, fmt.Errorf("the account lists %d followed artists, %d are stored; nothing changed", len(followed), len(have))
	}
	var changes []MarkChange
	listed := map[string]bool{}
	for _, a := range followed {
		if !validID(a.ID) {
			continue
		}
		listed[a.ID] = true
		res, err := tx.ExecContext(ctx, `INSERT INTO marks (library_id, kind, id, favorite, changed_at) VALUES (?1, ?2, ?3, 1, 0)
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = 1, changed_at = 0
			WHERE marks.favorite = 0 AND (marks.changed_at = 0 OR marks.hearted_at > 0)`, libID, source.ItemArtist, a.ID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changes = append(changes, MarkChange{source.ItemArtist, a.ID, true})
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO artists (library_id, id, name, cover_id)
			SELECT ?1, ?3, ?4, ?5 FROM marks WHERE library_id = ?1 AND kind = ?2 AND id = ?3 AND favorite = 1`,
			libID, source.ItemArtist, a.ID, a.Name, a.CoverID); err != nil {
			return nil, err
		}
	}
	for it := range have {
		if listed[it.id] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE marks SET favorite = 0 WHERE library_id = ? AND kind = ? AND id = ?",
			libID, it.kind, it.id); err != nil {
			return nil, err
		}
		changes = append(changes, MarkChange{it.kind, it.id, false})
	}
	return changes, tx.Commit()
}

// FollowsShort is FavoritesShort for the followed artists alone.
func (s *Store) FollowsShort(ctx context.Context, libID string, followed []source.Artist) (dropped int, short bool, err error) {
	have, err := accountFollows(ctx, s.db, libID)
	if err != nil {
		return 0, false, err
	}
	dropped, short = shortFollows(followed, have)
	return dropped, short, nil
}

func shortFollows(followed []source.Artist, have map[favoriteItem]bool) (dropped int, short bool) {
	dropped, short = shortFavorites(followedItems(followed), have)
	return dropped, short && len(have) > handfulOfFollows
}

func followedItems(followed []source.Artist) map[favoriteItem]bool {
	return listedItems(source.SearchResult{Artists: followed})
}

// accountFollows are the followed artists the account told of.
func accountFollows(ctx context.Context, q queryer, libID string) (map[favoriteItem]bool, error) {
	ids, err := artistMarks(ctx, q, libID, "favorite = 1 AND changed_at = 0")
	have := map[favoriteItem]bool{}
	for _, id := range ids {
		have[favoriteItem{source.ItemArtist, id}] = true
	}
	return have, err
}

// LocalFollows are the artists followed and unfollowed in the app.
func (s *Store) LocalFollows(ctx context.Context, libID string) (followed, unfollowed []string, err error) {
	if followed, err = artistMarks(ctx, s.db, libID, "favorite = 1 AND changed_at > 0"); err != nil {
		return nil, nil, err
	}
	unfollowed, err = artistMarks(ctx, s.db, libID, "favorite = 0 AND changed_at > 0 AND hearted_at = 0")
	return followed, unfollowed, err
}

// AdoptFollows takes the artist marks as the account's, which they are while
// Sync favorites is on; those keep names still wait to be sent.
func (s *Store) AdoptFollows(ctx context.Context, libID string, keep map[MarkRef]bool) error {
	ids, err := artistMarks(ctx, s.db, libID, "changed_at > 0")
	if err != nil {
		return err
	}
	for _, id := range ids {
		if keep[MarkRef{source.ItemArtist, id}] {
			continue
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE marks SET changed_at = 0 WHERE library_id = ? AND kind = ? AND id = ?",
			libID, source.ItemArtist, id); err != nil {
			return err
		}
	}
	return nil
}

func artistMarks(ctx context.Context, q queryer, libID, where string) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT id FROM marks WHERE library_id = ? AND kind = ? AND "+where+" ORDER BY id",
		libID, source.ItemArtist)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
