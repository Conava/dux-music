package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	defaultCoverSize = 544
	minCoverSize     = 32
	maxCoverSize     = 1200
	maxCoverRedirect = 5
	// mixArtPath is where a mix's composed cover is drawn, on music.youtube.com
	// itself, at the size its r parameter asks for.
	mixArtPath = "/image/mixart"
	// placeholderHost has YouTube Music's own artwork and no cover of any
	// music. A cover request redirected there found nothing.
	placeholderHost = "www.gstatic.com"
)

// errGone is a picture address that no longer leads anywhere.
var errGone = fmt.Errorf("the address is gone: %w", source.ErrNotFound)

// coverHost says whether a cover may be fetched from u: the hosts YouTube
// Music serves thumbnails from, and the base host of a test server.
func (s *Source) coverHost(u *url.URL) bool {
	if u.User != nil || u.Host == "" {
		return false
	}
	if s.base != nil && u.Host == s.base.Host && u.Scheme == s.base.Scheme {
		return true
	}
	h := strings.ToLower(u.Hostname())
	if h == "music.youtube.com" {
		return u.Scheme == "https" && u.Path == mixArtPath
	}
	return u.Scheme == "https" && (strings.HasSuffix(h, ".googleusercontent.com") || strings.HasSuffix(h, ".ggpht.com") || h == "i.ytimg.com")
}

func (s *Source) coverRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxCoverRedirect {
		return errors.New("stopped after too many redirects")
	}
	if strings.EqualFold(req.URL.Hostname(), placeholderHost) {
		return source.ErrNoCover
	}
	if !s.coverHost(req.URL) {
		return fmt.Errorf("%w (%s)", source.ErrRedirected, source.Clean(req.URL.Hostname()))
	}
	return nil
}

// coverURL is the image address for a cover id (the thumbnail URL without its
// size suffix) at a size. i.ytimg.com thumbnails and mix covers have fixed
// sizes; a suffix would end up inside a mix cover's r parameter.
func (s *Source) coverURL(coverID string, size int) (string, error) {
	// ids stored with a suffix that wasn't recognised then
	u, err := url.Parse(innertube.Unsized(coverID))
	if err != nil || !s.coverHost(u) {
		return "", fmt.Errorf("cover: %w", source.ErrNotFound)
	}
	if strings.EqualFold(u.Hostname(), "i.ytimg.com") || u.Path == mixArtPath {
		return u.String(), nil
	}
	if size <= 0 {
		size = defaultCoverSize
	}
	size = min(max(size, minCoverSize), maxCoverSize)
	return fmt.Sprintf("%s=w%d-h%d-l90-rj", u.String(), size, size), nil
}

// SharedCoverHost marks the covers as YouTube's own, see source.SharedHostCover.
func (s *Source) SharedCoverHost() {}

// PublicCoverURL is the thumbnail's own address: YouTube Music's covers need no sign-in.
func (s *Source) PublicCoverURL(_ context.Context, t source.Track) (string, error) {
	if t.CoverID == "" {
		return "", nil
	}
	raw, err := s.coverURL(t.CoverID, source.PublicCoverSize)
	if err != nil {
		return "", nil
	}
	return source.PublicURL(raw), nil
}

// Cover downloads a cover once and keeps it in the cache directory.
func (s *Source) Cover(ctx context.Context, coverID string, size int) (string, error) {
	raw, err := s.coverURL(coverID, size)
	if err != nil {
		return "", err
	}
	return source.CachedCover(s.coverDir, coverID, size, func() ([]byte, string, error) {
		ctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, "", errors.New("cover: couldn't build the request")
		}
		resp, err := s.covers.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return nil, "", fmt.Errorf("cover: %w", err)
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound, http.StatusGone:
			// Any other status, a 403 included, can be passing.
			return nil, "", fmt.Errorf("cover: status %d: %w", resp.StatusCode, errGone)
		default:
			return nil, "", fmt.Errorf("cover: status %d", resp.StatusCode)
		}
		data, err := source.ReadCapped(resp.Body, source.MaxCover)
		if err != nil {
			return nil, "", fmt.Errorf("cover: %w", err)
		}
		ct := http.DetectContentType(data)
		if !strings.HasPrefix(ct, "image/") {
			return nil, "", fmt.Errorf("cover: unexpected %s", ct)
		}
		return data, ct, nil
	})
}

var _ source.SharedHostCover = (*Source)(nil)
