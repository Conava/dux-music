package artists

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// maxCoverURL keeps a found URL within what Discord takes for an image.
const maxCoverURL = 256

type coverEntry struct {
	URL string `json:"url,omitempty"`
	At  int64  `json:"at"`
}

// CoverURL is a public https URL of the album's front cover, "" when none matches. It sends artist and album to
// MusicBrainz and the Cover Art Archive; answers are cached like the artist lookups.
func (s *Service) CoverURL(ctx context.Context, artist, album string) (string, error) {
	artist, album = strings.TrimSpace(artist), strings.TrimSpace(album)
	if artist == "" || album == "" {
		return "", nil
	}
	return s.online.cover(ctx, artist, album)
}

// Picture is a local copy of the image at u, fetched once, so the window
// need not ask for it itself and pass the app's proxy by.
func (s *Service) Picture(ctx context.Context, u string) (string, error) {
	return source.CachedCover(s.online.dir, u, 0, func() ([]byte, string, error) {
		data, err := s.online.get(ctx, u, source.MaxCover)
		if err != nil {
			return nil, "", err
		}
		kind := http.DetectContentType(data)
		if !strings.HasPrefix(kind, "image/") {
			return nil, "", source.ErrNoCover
		}
		return data, kind, nil
	})
}

func (o *online) cover(ctx context.Context, artist, album string) (string, error) {
	file := filepath.Join(o.dir, "cover-"+cacheKey(artist+"\x00"+album)+".json")
	var e coverEntry
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &e)
	}
	if fresh(e.At, e.URL != "", o.now()) {
		return e.URL, nil
	}
	release, err := o.take(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	u, err := o.coverArtArchive(ctx, artist, album)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(u, "https://") || len(u) > maxCoverURL {
		u = ""
	}
	data, err := json.Marshal(coverEntry{URL: u, At: o.now().Unix()})
	if err != nil {
		return "", err
	}
	return u, atomicfile.WriteFile(file, data, 0o600)
}

func (o *online) coverArtArchive(ctx context.Context, artist, album string) (string, error) {
	var r struct {
		Groups []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Score  int    `json:"score"`
			Credit []struct {
				Name string `json:"name"`
			} `json:"artist-credit"`
		} `json:"release-groups"`
	}
	quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, ``) + `"` }
	q := url.Values{"query": {"releasegroup:" + quote(album) + " AND artist:" + quote(artist)}, "fmt": {"json"}, "limit": {"3"}}
	if err := o.musicBrainz(ctx, "/ws/2/release-group/?"+q.Encode(), nil, &r); err != nil {
		return "", err
	}
	for _, g := range r.Groups {
		if g.Score < 90 || !strings.EqualFold(g.Title, album) || len(g.Credit) == 0 || !strings.EqualFold(g.Credit[0].Name, artist) {
			continue
		}
		var art struct {
			Images []struct {
				Front      bool              `json:"front"`
				Thumbnails map[string]string `json:"thumbnails"`
			} `json:"images"`
		}
		if err := o.getJSON(ctx, o.ep.CoverArt+"/release-group/"+url.PathEscape(g.ID), &art); err != nil {
			return "", err
		}
		for _, img := range art.Images {
			if u := img.Thumbnails["250"]; img.Front && u != "" {
				// the archive lists its own URLs as http
				return "https://" + strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://"), nil
			}
		}
		return "", nil
	}
	return "", nil
}
