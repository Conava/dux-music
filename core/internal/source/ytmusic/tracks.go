package ytmusic

import (
	"container/list"
	"context"
	"fmt"
	"sync"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

// trackCacheSize bounds how many tracks the source keeps for lookups by id.
const trackCacheSize = 10_000

// trackCache is a least recently used map of tracks by video id.
type trackCache struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[string]*list.Element
}

func newTrackCache(max int) *trackCache {
	return &trackCache{max: max, ll: list.New(), m: map[string]*list.Element{}}
}

func (c *trackCache) put(ts []source.Track) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range ts {
		if t.ID == "" {
			continue
		}
		if el, ok := c.m[t.ID]; ok {
			el.Value = t
			c.ll.MoveToFront(el)
			continue
		}
		c.m[t.ID] = c.ll.PushFront(t)
	}
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		delete(c.m, last.Value.(source.Track).ID)
		c.ll.Remove(last)
	}
}

func (c *trackCache) get(id string) (source.Track, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.m[id]
	if !ok {
		return source.Track{}, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(source.Track), true
}

// remember keeps tracks any parser produced, so playing a search result, a
// radio or a live album costs no request. It fills in the library id.
func (s *Source) remember(ts []source.Track) {
	out := make([]source.Track, len(ts))
	for i, t := range ts {
		t.Library = s.lib.ID
		out[i] = t
	}
	s.tracks.put(out)
}

// Track answers from what earlier pages showed, else asks for the track's own
// up-next list, which starts with the track itself.
func (s *Source) Track(ctx context.Context, id string) (source.Track, error) {
	if !checkVideoID(id) {
		return source.Track{}, fmt.Errorf("track %q: %w", id, source.ErrNotFound)
	}
	if t, ok := s.tracks.get(id); ok {
		return t, nil
	}
	n, err := s.client.Next(ctx, id, "", "")
	if err != nil {
		return source.Track{}, s.fail(notFoundErr(err, "track "+id))
	}
	var found []source.Track
	for _, panel := range n.Find("playlistPanelRenderer") {
		for _, item := range panel.Get("contents").Arr() {
			if lt, ok := innertube.TrackFromPlaylistPanel(item); ok {
				found = append(found, s.fillTrack(lt))
			}
		}
	}
	s.remember(found)
	for _, t := range found {
		if t.ID == id {
			return t, nil
		}
	}
	return source.Track{}, fmt.Errorf("track %s: %w", id, source.ErrNotFound)
}

// MusicVideo says whether the id is a music video rather than the song.
func (s *Source) MusicVideo(ctx context.Context, id string) bool {
	t, err := s.Track(ctx, id)
	return err == nil && t.Video
}
