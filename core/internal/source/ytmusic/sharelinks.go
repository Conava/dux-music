package ytmusic

import (
	"context"
	"net/url"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const maxLinkLen = 2048

// ParseLink implements source.ShareLinks.
func (s *Source) ParseLink(link string) (source.LinkTarget, bool) {
	link = strings.TrimSpace(link)
	if len(link) > maxLinkLen || strings.ContainsFunc(link, unicode.IsControl) {
		return source.LinkTarget{}, false
	}
	if t, ok := LinkedTrack(link); ok {
		return source.LinkTarget{Kind: source.ItemTrack, ID: t.ID}, true
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return source.LinkTarget{}, false
	}
	switch strings.ToLower(u.Host) {
	case "music.youtube.com", "youtube.com", "www.youtube.com", "m.youtube.com":
	default:
		return source.LinkTarget{}, false
	}
	section, id, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	switch section {
	case "playlist":
		return playlistTarget(u.Query().Get("list"))
	case "channel":
		return artistTarget(id)
	case "browse":
		switch {
		case strings.HasPrefix(id, "VL"):
			return playlistTarget(id)
		case strings.HasPrefix(id, "MPRE") && checkBrowseID(id):
			return source.LinkTarget{Kind: source.ItemAlbum, ID: id}, true
		}
		return artistTarget(id)
	}
	return source.LinkTarget{}, false
}

func playlistTarget(id string) (source.LinkTarget, bool) {
	id = innertube.PlaylistID(id)
	if !checkBrowseID(id) {
		return source.LinkTarget{}, false
	}
	return source.LinkTarget{Kind: source.ItemPlaylist, ID: id}, true
}

func artistTarget(id string) (source.LinkTarget, bool) {
	if !strings.HasPrefix(id, "UC") || !checkBrowseID(id) {
		return source.LinkTarget{}, false
	}
	return source.LinkTarget{Kind: source.ItemArtist, ID: id}, true
}

// ShareLink implements source.ShareLinks.
func (s *Source) ShareLink(kind, id string) (string, bool) {
	const base = accountURL + "/"
	switch kind {
	case source.ItemTrack:
		return base + "watch?v=" + id, checkVideoID(id)
	case source.ItemAlbum:
		return base + "browse/" + id, strings.HasPrefix(id, "MPRE") && checkBrowseID(id)
	case source.ItemArtist:
		_, ok := artistTarget(id)
		return base + "channel/" + id, ok
	case source.ItemPlaylist:
		// Liked Music is each account's own: the link would open the reader's.
		id = innertube.PlaylistID(id)
		return base + "playlist?list=" + id, id != "LM" && checkBrowseID(id)
	}
	return "", false
}

const maxSuggestions = 10

// SearchSuggestions implements source.SearchSuggester. It is asked without the session, so typing
// isn't tied to the account.
func (d *discovery) SearchSuggestions(ctx context.Context, query string) ([]string, error) {
	query = source.Clean(query)
	if query == "" {
		return nil, nil
	}
	n, err := d.c.Post(ctx, "music/get_search_suggestions", map[string]any{"input": query}, innertube.AuthNever)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range n.Find("searchSuggestionRenderer") {
		s := source.Clean(r.Get("navigationEndpoint", "searchEndpoint", "query").Str())
		if s != "" && !seen[s] && len(out) < maxSuggestions {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}
