package ytmusic

import (
	"context"
	"net/url"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// LinkedTrack implements source.Links.
func (s *Source) LinkedTrack(link string) (source.Track, bool) { return LinkedTrack(link) }

// LinkedTrack is the track a YouTube link names, which needs no library to
// tell. The cover is the video's still, whose middle is a song's album art.
func LinkedTrack(link string) (source.Track, bool) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return source.Track{}, false
	}
	var id string
	switch strings.ToLower(u.Host) {
	case "youtu.be":
		id = strings.TrimPrefix(u.Path, "/")
	case "music.youtube.com", "youtube.com", "www.youtube.com", "m.youtube.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		}
	}
	if !checkVideoID(id) {
		return source.Track{}, false
	}
	return source.Track{ID: id, CoverID: "https://i.ytimg.com/vi/" + id + "/mqdefault.jpg"}, true
}

// LinkedCover implements source.Links.
func (s *Source) LinkedCover(picture string) (string, bool) {
	id := innertube.Unsized(picture)
	u, err := url.Parse(id)
	if err != nil || !s.coverHost(u) {
		return "", false
	}
	return id, true
}

// TracksByID implements source.TrackBatch.
func (s *Source) TracksByID(ctx context.Context, ids []string) ([]source.Track, error) {
	var asked []string
	for _, id := range ids {
		if checkVideoID(id) {
			asked = append(asked, id)
		}
	}
	if len(asked) == 0 {
		return nil, nil
	}
	n, err := s.client.Queue(ctx, asked)
	if err != nil {
		return nil, s.fail(err)
	}
	var out []source.Track
	for _, item := range n.Get("queueDatas").Arr() {
		if lt, ok := innertube.TrackFromPlaylistPanel(item.Get("content")); ok {
			out = append(out, s.fillTrack(lt))
		}
	}
	s.remember(out)
	return out, nil
}

// SetDislike is the writer's, with a dead session told apart.
func (s *Source) SetDislike(ctx context.Context, id string, disliked bool) error {
	if err := s.writer.SetDislike(ctx, id, disliked); err != nil {
		return s.fail(err)
	}
	if t, ok := s.tracks.get(id); ok {
		t.Disliked = disliked
		s.tracks.put([]source.Track{t})
	}
	return nil
}

// KnownDisliked implements source.KnownDislikes from the rows read lately.
func (s *Source) KnownDisliked(id string) bool {
	t, ok := s.tracks.get(id)
	return ok && t.Disliked
}

// SetFavorite is the writer's, with a dead session told apart.
func (s *Source) SetFavorite(ctx context.Context, kind, id string, favorite bool) error {
	if err := s.writer.SetFavorite(ctx, kind, id, favorite); err != nil {
		return s.fail(err)
	}
	// A like replaces a dislike.
	if t, ok := s.tracks.get(id); ok && favorite && kind == source.ItemTrack {
		t.Disliked = false
		s.tracks.put([]source.Track{t})
	}
	return nil
}
