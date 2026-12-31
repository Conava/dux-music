package ytmusic

import (
	"context"
	"fmt"
	"strings"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const pageTrackLyrics = "MUSIC_PAGE_TYPE_TRACK_LYRICS"

// Lyrics reads the lyrics tab of a track: plain text, no timing. A track
// without lyrics gives empty ones.
func (s *Source) Lyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error) {
	if !checkVideoID(id) {
		return nil, fmt.Errorf("track %q: %w", id, source.ErrNotFound)
	}
	next, err := s.client.Next(ctx, id, "", "")
	if err != nil {
		return nil, s.fail(err)
	}
	var browseID string
	for _, tab := range next.Find("tabRenderer") {
		be := tab.Get("endpoint", "browseEndpoint")
		page := be.Get("browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str()
		if page == pageTrackLyrics && checkBrowseID(be.Get("browseId").Str()) {
			browseID = be.Get("browseId").Str()
			break
		}
	}
	if browseID == "" {
		return &duxlyrics.Lyrics{}, nil
	}
	page, err := s.client.Browse(ctx, browseID, "")
	if err != nil {
		return nil, s.fail(err)
	}
	text := page.First("musicDescriptionShelfRenderer").Get("description").Runs()
	return plainLyrics(text), nil
}

// plainLyrics makes lines of the text, each cleaned; trailing blank lines go.
func plainLyrics(text string) *duxlyrics.Lyrics {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = source.Clean(l)
	}
	return &duxlyrics.Lyrics{Plain: strings.TrimSpace(strings.Join(lines, "\n"))}
}
