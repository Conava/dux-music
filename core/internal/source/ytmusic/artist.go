package ytmusic

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/innertube"
)

const (
	// gridPages bounds the continuation walk of a discography, and
	// sectionAlbums the albums read from one section.
	gridPages         = 10
	sectionAlbums     = 500
	discographyPrefix = "MPAD"
	playlistPrefix    = "VL"
)

var _ source.ArtistReleases = (*discovery)(nil)

// releaseType is the Album.ReleaseType of an item kind; singles include EPs.
func releaseType(k innertube.ItemKind) string {
	if k == innertube.ItemSingle {
		return source.ReleaseSingle
	}
	return source.ReleaseAlbum
}

// CatalogArtist reads an artist page: its top songs, the album sections
// (More says the whole discography is longer) and related artists.
func (d *discovery) CatalogArtist(ctx context.Context, id string) (source.ArtistPage, error) {
	if !catalogID(id) {
		return source.ArtistPage{}, errors.New("invalid artist id")
	}
	return cachedLoad(d, "artist|"+id, func() (source.ArtistPage, error) {
		n, err := d.c.BrowseAnon(ctx, id, "")
		if err != nil {
			return source.ArtistPage{}, err
		}
		return d.parseArtist(id, n)
	})
}

func (d *discovery) parseArtist(id string, n innertube.Node) (source.ArtistPage, error) {
	h := n.Get("header").First("musicImmersiveHeaderRenderer")
	if !h.Has() {
		h = n.Get("header").First("musicVisualHeaderRenderer")
	}
	name := source.Clean(h.Get("title").Runs())
	if name == "" {
		return source.ArtistPage{}, errors.New("artist not found")
	}
	page := source.ArtistPage{
		Artist: source.Artist{
			Library:  d.library,
			ID:       id,
			Name:     name,
			CoverID:  innertube.Thumbnail(h.Get("thumbnail")),
			Favorite: h.First("subscribeButtonRenderer").Get("subscribed").Bool(),
		},
		TopTracks: []source.Track{},
		Sections:  []source.ArtistSection{},
		Related:   []source.Artist{},
	}
	page.SongsID = songsPlaylistID(n)
	ref := source.ArtistRef{ID: id, Name: name}
	used := map[string]bool{}
	var tracks []source.Track
	for _, sec := range n.First("sectionListRenderer").Get("contents").Arr() {
		if shelf := sec.Get("musicShelfRenderer"); shelf.Has() {
			if len(page.TopTracks) > 0 {
				continue
			}
			for _, row := range shelf.Get("contents").Arr() {
				if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok && !isPodcastRow(row) {
					if t := d.track(lt); d.validTrack(t, lt.Greyed) {
						page.TopTracks = append(page.TopTracks, t)
					}
				}
			}
			tracks = append(tracks, page.TopTracks...)
			continue
		}
		car := sec.Get("musicCarouselShelfRenderer")
		if !car.Has() {
			continue
		}
		head := car.Get("header", "musicCarouselShelfBasicHeaderRenderer")
		var albums []source.Album
		var related []source.Artist
		for _, c := range car.Get("contents").Arr() {
			it, ok := innertube.ItemFromTwoRow(c.Get("musicTwoRowItemRenderer"))
			if !ok {
				continue
			}
			switch it.Kind {
			case innertube.ItemAlbum, innertube.ItemSingle:
				a := d.album(it.Album)
				a.ReleaseType = releaseType(it.Kind)
				if len(a.Artists) == 0 {
					a.Artists, a.Artist, a.ArtistID = []source.ArtistRef{ref}, name, id
				}
				if catalogID(a.ID) && a.Name != "" {
					albums = append(albums, a)
				}
			case innertube.ItemArtist:
				if a := d.artist(it.Artist); catalogID(a.ID) && a.Name != "" {
					related = append(related, a)
				}
			}
		}
		page.Related = append(page.Related, related...)
		if len(albums) == 0 {
			continue
		}
		title := source.Clean(head.Get("title").Runs())
		sec := source.ArtistSection{ID: shelfSlug(title), Title: title, Albums: albums}
		if more := head.Get("moreContentButton", "buttonRenderer", "navigationEndpoint", "browseEndpoint"); more.Get("params").Str() != "" {
			sec.More, sec.ID = true, more.Get("params").Str()
			d.store("section|"+id+"|"+sec.ID, more.Get("browseId").Str())
		}
		for used[sec.ID] {
			sec.ID += "-2"
		}
		used[sec.ID] = true
		page.Sections = append(page.Sections, sec)
	}
	d.keep(tracks)
	return page, nil
}

// CatalogArtistAlbums returns a whole section of an artist's discography;
// section is the id CatalogArtist gave it. A failed continuation page fails
// the call, so a cut-short list never passes for the whole section.
func (d *discovery) CatalogArtistAlbums(ctx context.Context, artistID, section string) ([]source.Album, error) {
	if !catalogID(artistID) || !browseParamsPattern.MatchString(section) {
		return nil, errors.New("invalid artist section")
	}
	return cachedLoad(d, "albums|"+artistID+"|"+section, func() ([]source.Album, error) {
		browseID := discographyPrefix + artistID
		d.mu.Lock()
		if e, ok := d.cache["section|"+artistID+"|"+section]; ok {
			if s, isStr := e.val.(string); isStr && catalogID(s) {
				browseID = s
			}
		}
		d.mu.Unlock()
		n, err := d.c.BrowseAnon(ctx, browseID, section)
		if err != nil {
			return nil, err
		}
		out := []source.Album{}
		seen := map[string]bool{}
		for page := 0; ; page++ {
			for _, r := range n.Find("musicTwoRowItemRenderer") {
				it, ok := innertube.ItemFromTwoRow(r)
				if !ok || (it.Kind != innertube.ItemAlbum && it.Kind != innertube.ItemSingle) {
					continue
				}
				if a := d.album(it.Album); catalogID(a.ID) && a.Name != "" && !seen[a.ID] {
					a.ReleaseType = releaseType(it.Kind)
					seen[a.ID] = true
					out = append(out, a)
				}
			}
			if len(out) >= sectionAlbums {
				return out[:sectionAlbums], nil
			}
			token := n.First("nextContinuationData").Get("continuation").Str()
			if token == "" || page >= gridPages {
				return out, nil
			}
			if n, err = d.c.ContinueAnon(ctx, token); err != nil {
				return nil, err
			}
		}
	})
}

// songsPlaylistID is the playlist behind the Top songs shelf, which holds
// all the artist's songs.
func songsPlaylistID(n innertube.Node) string {
	shelf := n.First("sectionListRenderer").Get("contents", 0, "musicShelfRenderer")
	for _, e := range []innertube.Node{
		shelf.Get("title").First("browseEndpoint"),
		shelf.Get("bottomEndpoint", "browseEndpoint"),
	} {
		if id := strings.TrimPrefix(e.Get("browseId").Str(), playlistPrefix); catalogID(id) {
			return id
		}
	}
	return ""
}

// isBy reports whether the artist is credited on the album. Only linked
// credits count: an unlinked one is a guessed name (a localized type word, a
// plain segment) and says nothing about who made it. An album with no linked
// credit is taken to be theirs, as it came from their own page.
func isBy(a source.Album, artistID string) bool {
	linked := false
	for _, r := range a.Artists {
		if r.ID == "" {
			continue
		}
		if r.ID == artistID {
			return true
		}
		linked = true
	}
	return !linked
}

// CatalogArtistReleases lists every album, single and EP of an artist,
// newest first. A section that fails fails the call, so a partial
// discography never passes for the whole one.
func (d *discovery) CatalogArtistReleases(ctx context.Context, artistID string) ([]source.Album, error) {
	if !catalogID(artistID) {
		return nil, errors.New("invalid artist id")
	}
	return cachedLoad(d, "releases|"+artistID, func() ([]source.Album, error) {
		page, err := d.CatalogArtist(ctx, artistID)
		if err != nil {
			return nil, err
		}
		out := []source.Album{}
		seen := map[string]bool{}
		for _, sec := range page.Sections {
			albums := sec.Albums
			if sec.More {
				if albums, err = d.CatalogArtistAlbums(ctx, artistID, sec.ID); err != nil {
					return nil, err
				}
			}
			for _, a := range albums {
				if !seen[a.ID] && isBy(a, artistID) {
					seen[a.ID] = true
					out = append(out, a)
				}
			}
		}
		slices.SortStableFunc(out, func(a, b source.Album) int {
			switch {
			case a.Year == b.Year:
				return 0
			case a.Year == 0:
				return 1
			case b.Year == 0:
				return -1
			}
			return b.Year - a.Year
		})
		return out, nil
	})
}
