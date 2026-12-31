package cache

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

type Entry struct {
	Track source.Track `json:"track"`
	Size  int64        `json:"size"`
	Added int64        `json:"added"`
	Used  int64        `json:"used"`
	// Played is when the track last started playing, or was downloaded ahead;
	// 0 for never.
	Played int64 `json:"played"`
	// Rules hold the copy; empty for a copy only the size limit decides on.
	Rules []RuleRef `json:"rules"`
}

// List returns the cached tracks, most recently used first, with the rules
// that hold each.
func (c *Cache) List(ctx context.Context, libID string) ([]Entry, error) {
	held := map[source.Ref][]RuleRef{}
	crows, err := c.db.QueryContext(ctx, `SELECT c.library_id, c.id, c.rule FROM covers c JOIN entries e USING (library_id, id)
		WHERE ? = '' OR c.library_id = ? ORDER BY c.rule`, libID, libID)
	if err != nil {
		return nil, err
	}
	for crows.Next() {
		var ref source.Ref
		var key string
		if crows.Scan(&ref.Library, &ref.ID, &key) == nil {
			held[ref] = append(held[ref], refOf(key))
		}
	}
	crows.Close()
	rows, err := c.db.QueryContext(ctx, `SELECT library_id, id, track, size, added, used, played FROM entries
		WHERE ? = '' OR library_id = ? ORDER BY used DESC`, libID, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var ref source.Ref
		var data string
		if err := rows.Scan(&ref.Library, &ref.ID, &data, &e.Size, &e.Added, &e.Used, &e.Played); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(data), &e.Track)
		e.Rules = held[ref]
		if e.Rules == nil {
			e.Rules = []RuleRef{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RuleStatus is a rule with what it covers: Tracks in its scope (for played,
// the copies it holds), Cached of them and their Size.
type RuleStatus struct {
	Rule
	Key string `json:"key"`
	// Name is the album's, artist's or server playlist's, as last known.
	Name   string `json:"name,omitempty"`
	Local  bool   `json:"local,omitempty"`
	Tracks int    `json:"tracks"`
	Cached int    `json:"cached"`
	Size   int64  `json:"size"`
}

// LibraryStatus is one server library's usage.
type LibraryStatus struct {
	Library  string `json:"library"`
	Used     int64  `json:"used"`
	Count    int    `json:"count"`
	Excluded int    `json:"excluded"`
}

type Status struct {
	Limit       int64         `json:"limit"`
	Used        int64         `json:"used"`
	Count       int           `json:"count"`
	Queued      int           `json:"queued"`
	Downloading *source.Track `json:"downloading"`
	// Full is set when a pinned copy didn't fit and syncing stopped.
	Full bool `json:"full"`
	// Waiting is the code of why queued downloads wait for their service.
	Waiting string `json:"waiting,omitempty"`
	// Pinned is the size of the copies static rules hold; PinnedOverLimit
	// says that alone is more than the limit.
	Pinned          int64           `json:"pinned"`
	PinnedOverLimit bool            `json:"pinnedOverLimit"`
	Libraries       []LibraryStatus `json:"libraries"`
	// Rules are the server rules, then the local playlists kept on this
	// device.
	Rules []RuleStatus `json:"rules"`
}

type usage struct {
	tracks, cached int
	size           int64
}

// ruleUsage adds up each rule's coverage per library ("" for local
// playlists and rules for all server libraries, summed over libraries).
func (c *Cache) ruleUsage(ctx context.Context) (map[string]map[string]usage, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT c.library_id, c.rule, count(*), count(e.id), coalesce(sum(e.size), 0)
		FROM covers c LEFT JOIN entries e USING (library_id, id) GROUP BY c.library_id, c.rule`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]usage{}
	for rows.Next() {
		var lib, key string
		var u usage
		if err := rows.Scan(&lib, &key, &u.tracks, &u.cached, &u.size); err != nil {
			return nil, err
		}
		if strings.HasPrefix(key, localPrefix) || strings.HasPrefix(key, allPrefix) {
			lib = ""
		}
		if out[lib] == nil {
			out[lib] = map[string]usage{}
		}
		sum := out[lib][key]
		out[lib][key] = usage{sum.tracks + u.tracks, sum.cached + u.cached, sum.size + u.size}
	}
	return out, rows.Err()
}

func ruleStatus(r Rule, u usage) RuleStatus {
	rs := RuleStatus{Rule: r, Key: r.key(), Tracks: u.tracks, Cached: u.cached, Size: u.size}
	if r.Kind == KindPlayed {
		rs.Tracks = u.cached
	}
	return rs
}

func (c *Cache) Status(ctx context.Context) (Status, error) {
	st := Status{Libraries: []LibraryStatus{}, Rules: []RuleStatus{}}
	usageOf := map[string]LibraryStatus{}
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, sum(size), count(*) FROM entries GROUP BY library_id")
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var u LibraryStatus
		if rows.Scan(&u.Library, &u.Used, &u.Count) == nil {
			usageOf[u.Library] = u
			st.Used += u.Used
			st.Count += u.Count
		}
	}
	rows.Close()
	if err := c.db.QueryRowContext(ctx, `SELECT coalesce(sum(size), 0) FROM entries e WHERE EXISTS
		(SELECT 1 FROM covers WHERE covers.library_id = e.library_id AND covers.id = e.id AND covers.static)`).Scan(&st.Pinned); err != nil {
		return st, err
	}
	excluded := map[string]int{}
	rows, err = c.db.QueryContext(ctx, "SELECT library_id, count(*) FROM excluded GROUP BY library_id")
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var lib string
		var n int
		if rows.Scan(&lib, &n) == nil {
			excluded[lib] = n
		}
	}
	rows.Close()
	rules, err := c.ruleUsage(ctx)
	if err != nil {
		return st, err
	}
	infos, err := c.cfg.Libraries.List(ctx)
	if err != nil {
		return st, err
	}
	for _, info := range infos {
		if !slices.Contains(info.Capabilities, source.CapPing) {
			continue
		}
		u := usageOf[info.ID]
		u.Library, u.Excluded = info.ID, excluded[info.ID]
		st.Libraries = append(st.Libraries, u)
	}
	c.mu.Lock()
	list := slices.Clone(c.ruleList)
	c.mu.Unlock()
	for _, r := range list {
		rs := ruleStatus(r, rules[r.Library][r.key()])
		rs.Name = c.ruleName(ctx, r)
		st.Rules = append(st.Rules, rs)
	}
	for _, id := range c.localPlaylists() {
		rs := ruleStatus(Rule{Kind: KindPlaylist, ID: id}, rules[""][localPrefix+id])
		rs.Key, rs.Local = localPrefix+id, true
		st.Rules = append(st.Rules, rs)
	}
	metered := c.meteredHold(ctx)
	c.mu.Lock()
	st.Limit, st.Queued, st.Full, st.Waiting = c.limit, len(c.queue), c.full, c.waitingLocked(metered)
	if c.current != nil {
		t := c.current.track
		st.Downloading = &t
	}
	c.mu.Unlock()
	st.PinnedOverLimit = st.Pinned > st.Limit
	return st, nil
}

// statusEvery is the least time between two "changed" events, as each has the
// app read the whole status.
const statusEvery = time.Second

// changed tells that the status changed, soon; it doesn't block.
func (c *Cache) changed() { c.status.Stale(nil) }

func (c *Cache) tellChanged([]transfer.Ref, []source.Ref, bool) {
	if c.cfg.Publish != nil {
		c.cfg.Publish(Topic, map[string]any{"type": "changed"})
	}
}
