package subsonic

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// indexBasedQueue is the OpenSubsonic extension that names the current entry
// by its place, which holds for a queue with a track in it twice.
const indexBasedQueue = "indexBasedQueue"

const (
	// A queue longer than this is cut; without formPost the ids go into the
	// URL, which servers and proxies bound.
	formQueue = 500
	urlQueue  = 100
	// keptBehind is how many played entries a cut queue keeps.
	keptBehind = 20
	// maxPosition, in milliseconds, bounds what a server says.
	maxPosition = 24 * 60 * 60 * 1000
)

type playQueue struct {
	Current      str        `json:"current"`
	CurrentIndex num        `json:"currentIndex"`
	Position     num        `json:"position"`
	Changed      string     `json:"changed"`
	Entry        list[Song] `json:"entry"`
}

// queueExtensions are the extensions that shape the play queue calls.
func (c *Client) queueExtensions(ctx context.Context) (byIndex, form bool, err error) {
	if err := c.ensureProbed(ctx); err != nil {
		return false, false, err
	}
	ext := c.state().Extensions
	return slices.Contains(ext, indexBasedQueue), slices.Contains(ext, "formPost"), nil
}

// SavedQueue implements source.QueueStore.
func (s *Source) SavedQueue(ctx context.Context) (source.SavedQueue, error) {
	byIndex, _, err := s.client.queueExtensions(ctx)
	if err != nil {
		return source.SavedQueue{}, err
	}
	method := "getPlayQueue"
	if byIndex {
		method = "getPlayQueueByIndex"
	}
	var out struct {
		Queue   playQueue `json:"playQueue"`
		ByIndex playQueue `json:"playQueueByIndex"`
	}
	if _, err := s.client.call(ctx, method, nil, &out); err != nil {
		if apiCode(err) == 70 { // 70: nothing saved
			err = nil
		}
		return source.SavedQueue{}, err
	}
	q := out.Queue
	if byIndex {
		q = out.ByIndex
	}
	current := q.CurrentIndex.int()
	if !byIndex {
		current = slices.IndexFunc(q.Entry, func(x Song) bool { return x.ID == q.Current })
	}
	changed, _ := time.Parse(time.RFC3339, q.Changed)
	return source.SavedQueue{Tracks: s.tracks(q.Entry), Current: min(max(current, 0), max(len(q.Entry)-1, 0)),
		Position: time.Duration(min(max(float64(q.Position), 0), maxPosition)) * time.Millisecond, Changed: changed}, nil
}

// SaveQueue implements source.QueueStore.
func (s *Source) SaveQueue(ctx context.Context, ids []string, current int, position time.Duration) error {
	if current < 0 || current >= len(ids) {
		return nil
	}
	byIndex, form, err := s.client.queueExtensions(ctx)
	if err != nil {
		return err
	}
	limit := urlQueue
	if form {
		limit = formQueue
	}
	first := max(min(current-keptBehind, len(ids)-limit), 0)
	params := url.Values{"id": ids[first:min(first+limit, len(ids))], "position": {strconv.FormatInt(position.Milliseconds(), 10)}}
	method := "savePlayQueue"
	if byIndex {
		method = "savePlayQueueByIndex"
		params.Set("currentIndex", strconv.Itoa(current-first))
	} else {
		params.Set("current", ids[current])
	}
	_, err = s.client.callForm(ctx, method, params, nil)
	return err
}
