package jellyfin

import (
	"context"
	"net/http"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var _ source.StreamReplies = (*Source)(nil)

// StreamReply implements source.StreamReplies. Jellyfin answers 404 with these
// words when it can't open an item's file; an unknown item answers otherwise.
func (s *Source) StreamReply(_ context.Context, id string, status int, body []byte) error {
	if status != http.StatusNotFound || strings.TrimSpace(string(body)) != "Error processing request." {
		return nil
	}
	log.Warnf("%s: the server can't open the file of %s", s.lib.Name, logtext.Clean(id))
	if s.music.Empty() {
		return source.ErrNoMusic
	}
	return source.ErrFileMissing
}

// Empty implements source.Emptiable.
func (s *Source) Empty() bool { return s.music.Empty() }
