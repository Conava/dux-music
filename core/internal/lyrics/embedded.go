package lyrics

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"
	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// EmbeddedSource is Result.source for lyrics stored in the track's file.
const EmbeddedSource = duxlyrics.Provider("embedded")

// fileLyrics is what the track's own file holds, for a local track with the
// file URL fileURL. Nil when it holds none or a lyrics file beside it, which
// goes first, exists.
func (s *Service) fileLyrics(ctx context.Context, t source.Track, fileURL string) *duxlyrics.Result {
	if fileURL == "" {
		return nil
	}
	src, err := s.cfg.Libraries.Get(t.Library)
	if err != nil {
		return nil
	}
	files, ok := src.(source.FileLyrics)
	if !ok {
		return nil
	}
	l, err := files.FileLyrics(ctx, t.ID)
	if err != nil {
		log.Debugf("lyrics: %q in its file: %v", t.Title, err)
	}
	if err != nil || l.Empty() {
		return nil
	}
	beside, err := s.client.Lookup(ctx, duxlyrics.Request{FileURL: fileURL, Providers: []duxlyrics.Provider{}})
	if err == nil && beside.Found {
		return nil
	}
	return &duxlyrics.Result{Found: true, Source: EmbeddedSource, Lyrics: *l}
}

// superseded says an earlier match of t is outdated by the lyrics in its file.
func (s *Service) superseded(ctx context.Context, t source.Track) bool {
	if _, ok := s.matchedFor(t); !ok {
		return false
	}
	req, _ := s.request(ctx, t, nil)
	return s.fileLyrics(ctx, t, req.FileURL) != nil
}

// ofTheTrack says r is the user's own: a lyrics file or the track's tags.
// Such lyrics show as they are, never measured or moved.
func ofTheTrack(r *duxlyrics.Result) bool {
	return r.Source == duxlyrics.Sidecar || r.Source == EmbeddedSource
}
