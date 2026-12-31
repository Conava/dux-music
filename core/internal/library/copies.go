package library

import (
	"cmp"
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/match"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The same song can be in several libraries. A queue entry keeps the song that
// was added; which library its audio comes from is decided as its stream is
// looked up.

func init() {
	// match_key(title, artist, first credited artist or "") fills the column
	// for rows indexed before it existed.
	sqlite.MustRegisterDeterministicScalarFunction("match_key", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		t := source.Track{}
		t.Title, _ = args[0].(string)
		t.Artist, _ = args[1].(string)
		if first, _ := args[2].(string); first != "" {
			t.Artists = []source.ArtistRef{{Name: first}}
		}
		return match.Key(t), nil
	})
}

// matchKey is what tracks.match_key holds: as the row reads back, with the
// first artist of its list.
func matchKey(t source.Track) string {
	if len(t.Artists) > 0 {
		t.Artists = t.Artists[:1]
	} else if t.Artist != "" {
		t.Artists = []source.ArtistRef{{Name: t.Artist}}
	}
	return match.Key(t)
}

// lookupKeys are the keys copies of t may be stored under: a library lists a
// song's artists, or has them as one name that may hold commas and "&".
func lookupKeys(t source.Track) []string {
	split := t
	split.Artists = nil
	keys := []string{matchKey(t), match.Key(split), matchKey(split)}
	slices.Sort(keys)
	return slices.DeleteFunc(slices.Compact(keys), func(k string) bool { return k == "" })
}

// Copy is one library's version of a queue entry's song.
type Copy struct {
	source.Track
	// Own is the entry itself, Plays the one its audio comes from.
	Own, Plays bool
	// tier is how near its audio is: a file on this device, a server, a stream.
	tier int
}

const (
	tierFile = iota
	tierServer
	tierStream
	// tierGone is the entry's own song while it can't play.
	tierGone
)

var lossless = map[string]bool{"flac": true, "alac": true, "wav": true, "aiff": true, "aif": true, "ape": true, "wv": true, "dsf": true, "dff": true, "tta": true}

// better orders copies for Best quality.
func better(a, b Copy) int {
	quality := func(c Copy) int {
		if lossless[strings.ToLower(c.Format)] {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.tier, b.tier), cmp.Compare(quality(a), quality(b)), cmp.Compare(b.Bitrate, a.Bitrate))
}

// SetPreferred names the library to play from where it has the song; "" is the
// best quality.
func (m *Manager) SetPreferred(id string) { m.preferred.Store(&id) }

// tier says how near a track's audio is; ok is false when its library isn't
// built.
func (m *Manager) tier(ref source.Ref) (tier int, ok bool) {
	src := source.Source(nil)
	if b, builtin := m.builtin[ref.Library]; builtin {
		src = b
	} else {
		m.mu.RLock()
		src = m.sources[ref.Library]
		m.mu.RUnlock()
	}
	if src == nil {
		return tierGone, false
	}
	if _, remote := src.(source.Pinger); !remote {
		return tierFile, true
	}
	if m.hasCopy(ref) {
		return tierFile, true
	}
	if _, gated := src.(source.StreamGate); gated {
		return tierStream, true
	}
	return tierServer, true
}

// canOpen says whether a copy can be opened as far as is known, without
// asking anything over the network.
func (m *Manager) canOpen(ctx context.Context, t source.Track) bool {
	ref := t.Ref()
	// t is an index row, which already says what its file does: only the
	// library is left to ask, without another query.
	off := false
	if _, builtin := m.builtin[ref.Library]; !builtin {
		_, reason := m.libraryReason(ref.Library)
		off = reason.Code != ""
	}
	if (t.Unavailable != "" || off) && !m.hasCopy(ref) || m.Held(ref) {
		return false
	}
	m.mu.RLock()
	bad, suspect := m.badCopy[ref], m.suspect[ref.Library]
	h := m.copyHolds[ref.Library]
	away := suspect || h != nil && time.Now().Before(h.until)
	m.mu.RUnlock()
	return !bad && (!away || m.hasCopy(ref))
}

// Copies are the other libraries' versions of a song that can play now, the
// best one of each library. It reads the index only.
func (m *Manager) Copies(ctx context.Context, t source.Track) ([]Copy, error) {
	keys := lookupKeys(t)
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := m.matching(ctx, keys, t.Library)
	if err != nil {
		return nil, err
	}
	song := match.Parse(t)
	var out []Copy
	for _, row := range rows {
		if song.Compare(match.Parse(row)) != match.Same {
			continue
		}
		c := Copy{Track: row}
		var built bool
		if c.tier, built = m.tier(row.Ref()); !built || !m.canOpen(ctx, row) {
			continue
		}
		if last := len(out) - 1; last >= 0 && out[last].Library == row.Library {
			if better(c, out[last]) < 0 {
				out[last] = c
			}
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// matching are the tracks of the enabled libraries but not filed under any of
// keys.
func (m *Manager) matching(ctx context.Context, keys []string, not string) ([]source.Track, error) {
	rows, err := m.store.queryTracks(ctx, `t.match_key IN (SELECT value FROM json_each(?1)) AND +t.library_id <> ?2
		AND +t.library_id IN (SELECT id FROM libraries WHERE enabled = 1) ORDER BY t.library_id, t.id`, jsonIDs(keys), not)
	if err != nil {
		return nil, fmt.Errorf("copies: %w", err)
	}
	return rows, nil
}

// ownPlays says whether a song can play from its own library, as far as is
// known.
func (m *Manager) ownPlays(ctx context.Context, ref source.Ref) bool {
	if m.hasCopy(ref) {
		return true
	}
	if m.Unavailable(ctx, ref).Code != "" || m.Held(ref) {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.suspect[ref.Library]
}

// standIns remembers which songs a copy stands in for, until what can play
// changes.
type standIns struct {
	mu    sync.Mutex
	stamp uint64
	has   map[source.Ref]bool
}

// StandsIn implements player.CopyFinder: t's own library can't play it and
// another one's copy can.
func (m *Manager) StandsIn(t source.Track) bool {
	ctx := context.Background()
	ref := t.Ref()
	if m.ownPlays(ctx, ref) {
		return false
	}
	stamp := m.standInStamp()
	if has, known := m.standIns.get(stamp, ref); known {
		return has
	}
	copies, err := m.Copies(ctx, t)
	if err != nil {
		log.Warnf("%v", err)
		return false
	}
	m.standIns.put(stamp, ref, len(copies) > 0)
	return len(copies) > 0
}

// StandInsAhead implements player.CopyBatcher: one query for all of them.
func (m *Manager) StandInsAhead(tracks []source.Track) {
	ctx := context.Background()
	stamp := m.standInStamp()
	var ask []source.Track
	var keys []string
	for _, t := range tracks {
		if _, known := m.standIns.get(stamp, t.Ref()); !known && !m.ownPlays(ctx, t.Ref()) {
			ask = append(ask, t)
			keys = append(keys, lookupKeys(t)...)
		}
	}
	if len(ask) == 0 {
		return
	}
	rows, err := m.matching(ctx, keys, "")
	if err != nil {
		log.Warnf("%v", err)
		return
	}
	filed := map[string][]source.Track{}
	for _, row := range rows {
		for _, key := range lookupKeys(row) {
			filed[key] = append(filed[key], row)
		}
	}
	for _, t := range ask {
		song := match.Parse(t)
		stands := func(row source.Track) bool {
			if row.Library == t.Library || song.Compare(match.Parse(row)) != match.Same {
				return false
			}
			_, built := m.tier(row.Ref())
			return built && m.canOpen(ctx, row)
		}
		has := slices.ContainsFunc(lookupKeys(t), func(key string) bool { return slices.ContainsFunc(filed[key], stands) })
		m.standIns.put(stamp, t.Ref(), has)
	}
}

// standInStamp changes whenever what can play does.
func (m *Manager) standInStamp() uint64 {
	stamp := m.changes.Load()
	if off := m.offline.Load(); off != nil {
		stamp += (*off).Changes() // both only grow
	}
	return stamp
}

func (c *standIns) get(stamp uint64, ref source.Ref) (has, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.has == nil || c.stamp != stamp || len(c.has) >= maxCopies {
		c.stamp, c.has = stamp, map[source.Ref]bool{}
	}
	has, known = c.has[ref]
	return has, known
}

// put keeps an answer unless what can play changed since it was asked for.
func (c *standIns) put(stamp uint64, ref source.Ref, has bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stamp == stamp {
		c.has[ref] = has
	}
}

// Versions is the entry and its copies, the one that plays marked; the entry
// alone when there is no other.
func (m *Manager) Versions(ctx context.Context, entry source.Track) ([]Copy, error) {
	return m.versions(ctx, entry, nil)
}

// versions is Versions without the copies in not.
func (m *Manager) versions(ctx context.Context, entry source.Track, not []source.Ref) ([]Copy, error) {
	others, err := m.Copies(ctx, entry)
	if err != nil {
		return nil, err
	}
	others = slices.DeleteFunc(others, func(c Copy) bool { return slices.Contains(not, c.Ref()) })
	own := Copy{Track: entry, Own: true}
	if row, err := m.store.Track(ctx, entry.Library, entry.ID); err == nil {
		own.Track = row.Track
	}
	if tier, built := m.tier(entry.Ref()); built && m.ownPlays(ctx, entry.Ref()) {
		own.tier = tier
	} else {
		own.tier = tierGone
	}
	all := append([]Copy{own}, others...)
	all[m.chosen(ctx, all)].Plays = true
	return all, nil
}

// chosen is the index of the version that plays: the remembered choice, the
// preferred library's, else the best; the entry's own wins a tie, and is left
// out while it can't play.
func (m *Manager) chosen(ctx context.Context, all []Copy) int {
	if len(all) < 2 {
		return 0
	}
	from := 0
	if all[0].tier == tierGone {
		from = 1
	}
	if ref, ok := m.store.Pick(ctx, all[0].Ref()); ok {
		if i := slices.IndexFunc(all[from:], func(c Copy) bool { return c.Ref() == ref }); i >= 0 {
			return from + i
		}
	}
	if p := m.preferred.Load(); p != nil && *p != "" {
		if i := slices.IndexFunc(all[from:], func(c Copy) bool { return c.Library == *p }); i >= 0 {
			return from + i
		}
	}
	best := from
	for i := from; i < len(all); i++ {
		if better(all[i], all[best]) < 0 {
			best = i
		}
	}
	return best
}

// PickCopy remembers that the entry's song plays from library. Every version
// gets the choice, so it holds whichever of them is queued.
func (m *Manager) PickCopy(ctx context.Context, entry source.Track, library string) error {
	all, err := m.Versions(ctx, entry)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(c Copy) bool { return c.Library == library })
	if i < 0 {
		return errors.New("that source has no copy of this song that can play")
	}
	refs := make([]source.Ref, len(all))
	for j, c := range all {
		refs[j] = c.Ref()
	}
	m.mu.Lock()
	delete(m.badCopy, all[i].Ref())
	delete(m.copyHolds, all[i].Library)
	m.mu.Unlock()
	m.changes.Add(1)
	return m.store.SetPicks(ctx, refs, all[i].Ref())
}

// ForgetPicks drops every remembered choice.
func (m *Manager) ForgetPicks(ctx context.Context) error {
	_, err := m.store.db.ExecContext(ctx, "DELETE FROM copy_picks")
	return err
}

// copyHold is how long a library's copies are left out, longer each time one
// breaks again soon after.
type copyHold struct {
	until time.Time
	wait  time.Duration
}

const (
	minCopyHold = time.Minute
	maxCopyHold = 15 * time.Minute
)

// CopyBroke implements player.CopyTeller.
func (m *Manager) CopyBroke(ref source.Ref) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	h := m.copyHolds[ref.Library]
	switch {
	case h == nil || now.Sub(h.until) > maxCopyHold:
		h = &copyHold{wait: minCopyHold}
		m.copyHolds[ref.Library] = h
	case now.Before(h.until):
		return
	default:
		h.wait = min(2*h.wait, maxCopyHold)
	}
	h.until = now.Add(h.wait)
	log.Warnf("library %s: a copy didn't arrive, its copies are left out for %s", ref.Library, h.wait)
	time.AfterFunc(h.wait, func() { m.changes.Add(1) })
	m.changes.Add(1)
}

// CopyFailed implements player.CopyTeller: the copy is gone or can't be
// decoded, and is left alone until the daemon restarts.
func (m *Manager) CopyFailed(ref source.Ref) {
	log.Warnf("library %s: a copy couldn't be opened, not used again", ref.Library)
	m.mu.Lock()
	m.badCopy[ref] = true
	m.mu.Unlock()
	m.changes.Add(1)
}

// substitute is the copy the entry plays from, if not from itself, leaving out
// those in not.
func (m *Manager) substitute(ctx context.Context, ref source.Ref, not ...source.Ref) (source.Track, bool) {
	entry, ok := player.EntryOf(ctx)
	if !ok || entry.Ref() != ref {
		return source.Track{}, false
	}
	all, err := m.versions(ctx, entry, not)
	if err != nil {
		log.Warnf("%v", err)
		return source.Track{}, false
	}
	i := slices.IndexFunc(all, func(c Copy) bool { return c.Plays })
	if i <= 0 {
		return source.Track{}, false
	}
	return all[i].Track, true
}

// PlaysCopy says whether the entry's audio comes from another library.
func (m *Manager) PlaysCopy(ctx context.Context, entry source.Track) bool {
	_, ok := m.substitute(player.WithEntry(ctx, entry), entry.Ref())
	return ok
}

// openable says a stream that is a file is still there.
func openable(st player.Stream) bool {
	if !filepath.IsAbs(st.URL) {
		return true
	}
	_, err := os.Stat(st.URL)
	return err == nil
}

// Pick is the version chosen for a song.
func (s *Store) Pick(ctx context.Context, ref source.Ref) (source.Ref, bool) {
	var p source.Ref
	err := s.db.QueryRowContext(ctx, "SELECT pick_library, pick_id FROM copy_picks WHERE library_id = ? AND track_id = ?",
		ref.Library, ref.ID).Scan(&p.Library, &p.ID)
	return p, err == nil
}

// SetPicks stores pick as the choice of every ref whose library is stored;
// opened files belong to none.
func (s *Store) SetPicks(ctx context.Context, refs []source.Ref, pick source.Ref) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range refs {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO copy_picks (library_id, track_id, pick_library, pick_id)
			SELECT ?1, ?2, ?3, ?4 WHERE (SELECT count(*) FROM libraries WHERE id IN (?1, ?3)) = 1 + (?1 <> ?3)`,
			r.Library, r.ID, pick.Library, pick.ID); err != nil {
			return fmt.Errorf("remember the copy: %w", err)
		}
	}
	return tx.Commit()
}
