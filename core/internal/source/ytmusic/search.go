package ytmusic

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	defaultSearchLimit = 10
	maxSearchLimit     = 50

	videoOfficial = "MUSIC_VIDEO_TYPE_OMV"
)

// CatalogSearch searches the whole catalog with one request; videos and
// podcasts are left out, each kind is cut to limit (1-50, default 10).
func (d *discovery) CatalogSearch(ctx context.Context, query string, limit int) (source.CatalogResult, error) {
	query = source.Clean(query)
	if query == "" {
		return source.CatalogResult{}, errors.New("empty search")
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	limit = min(limit, maxSearchLimit)
	d.hide.open()
	n, err := d.c.Search(ctx, query, "")
	if err != nil {
		return source.CatalogResult{}, err
	}
	res := source.CatalogResult{Artists: []source.Artist{}, Albums: []source.Album{}, Tracks: []source.Track{}, Playlists: []source.Playlist{}}
	// What the answer holds, before the filter: the labels of the tracks decide
	// about the albums and artists too, so everything is read first and cut to
	// the limit afterwards. Tracks past the limit still serve as evidence.
	var tracks []source.Track
	var albums []source.Album
	var artists []source.Artist
	seen := map[string]bool{}
	add := func(it innertube.Item) {
		switch it.Kind {
		case innertube.ItemTrack:
			t := d.track(it.Track)
			if !d.validTrack(t, it.Track.Greyed) || seen["t"+t.ID] || len(tracks) >= maxSearchCandidates {
				return
			}
			seen["t"+t.ID] = true
			tracks = append(tracks, t)
		case innertube.ItemAlbum, innertube.ItemSingle:
			a := d.album(it.Album)
			if catalogID(a.ID) && a.Name != "" && !seen["a"+a.ID] {
				seen["a"+a.ID] = true
				albums = append(albums, a)
			}
		case innertube.ItemArtist:
			a := d.artist(it.Artist)
			if catalogID(a.ID) && a.Name != "" && !seen["r"+a.ID] {
				seen["r"+a.ID] = true
				artists = append(artists, a)
			}
		case innertube.ItemPlaylist:
			p := d.playlist(it.Playlist)
			if catalogID(p.ID) && p.Name != "" && !seen["p"+p.ID] && len(res.Playlists) < limit {
				seen["p"+p.ID] = true
				res.Playlists = append(res.Playlists, p)
			}
		}
	}
	sections := n.First("sectionListRenderer").Get("contents")
	for _, card := range sections.Find("musicCardShelfRenderer") {
		top, ok := cardItem(card)
		if ok {
			add(top)
		}
		// A card's song rows leave the artist out: they are the card's.
		for _, r := range card.Get("contents").Arr() {
			if it, ok := searchRow(r.Get("musicResponsiveListItemRenderer")); ok {
				if top.Kind == innertube.ItemArtist && len(it.Track.Track.Artists) == 0 {
					ref := source.ArtistRef{ID: top.Artist.ID, Name: top.Artist.Name}
					it.Track.Track.Artists, it.Track.Track.Artist, it.Track.Track.ArtistID = []source.ArtistRef{ref}, ref.Name, ref.ID
				}
				add(it)
			}
		}
	}
	for _, r := range sections.Find("musicResponsiveListItemRenderer") {
		if it, ok := searchRow(r); ok {
			add(it)
		}
	}
	if !d.hide.active() {
		tracks, albums, artists = cut(tracks, limit), cut(albums, limit), cut(artists, limit)
	}
	// The labels are asked while the durations are.
	var checked sync.WaitGroup
	checked.Add(1)
	asked := slices.Clone(tracks)
	go func() {
		defer checked.Done()
		d.hide.verify(ctx, asked, aifilter.Search)
	}()
	d.fillDurations(ctx, tracks)
	checked.Wait()
	res.Tracks = cut(d.hide.tracks(tracks), limit)
	res.Albums = cut(d.hide.albums(albums), limit)
	res.Artists = cut(d.hide.artists(artists), limit)
	d.keep(res.Tracks)
	return res, nil
}

// maxSearchCandidates bounds the songs of one search answer that are read.
const maxSearchCandidates = 100

func cut[T any](in []T, n int) []T {
	if in == nil {
		return []T{}
	}
	return in[:min(n, len(in))]
}

// fillDurations gives the tracks a search listed without a length theirs, from
// one request. A failure leaves them blank.
func (d *discovery) fillDurations(ctx context.Context, tracks []source.Track) {
	var ids []string
	for _, t := range tracks {
		if t.Duration == 0 {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	got, err := d.c.Durations(ctx, ids)
	if err != nil {
		log.Warnf("youtube music: couldn't read track lengths: %v", err)
		return
	}
	for i := range tracks {
		if tracks[i].Duration == 0 {
			tracks[i].Duration = got[tracks[i].ID]
		}
	}
}

// cardItem reads the top result card of a search: a song or video, an artist
// or an album.
func cardItem(card innertube.Node) (innertube.Item, bool) {
	if musicVideoTypeOf(card) != videoPodcast {
		if lt, ok := innertube.TrackFromCard(card); ok {
			return innertube.Item{Kind: innertube.ItemTrack, Track: lt}, true
		}
	}
	be := card.Get("onTap", "browseEndpoint")
	id := be.Get("browseId").Str()
	name := source.Clean(card.Get("title").Runs())
	cover := innertube.Thumbnail(card.Get("thumbnail"))
	if id == "" || name == "" {
		return innertube.Item{}, false
	}
	switch be.Get("browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str() {
	case "MUSIC_PAGE_TYPE_ARTIST":
		return innertube.Item{Kind: innertube.ItemArtist, Artist: source.Artist{ID: id, Name: name, CoverID: cover}}, true
	case "MUSIC_PAGE_TYPE_ALBUM":
		refs := innertube.ArtistRuns(card.Get("subtitle"))
		a := source.Album{ID: id, Name: name, CoverID: cover, Artists: refs}
		if len(refs) > 0 {
			a.Artist, a.ArtistID = refs[0].Name, refs[0].ID
		}
		return innertube.Item{Kind: innertube.ItemAlbum, Album: a}, true
	}
	return innertube.Item{}, false
}

// searchRow reads a result row. Official music videos repeat their song and
// are dropped, as are podcasts, profiles and episodes; uploads stay, since
// bootlegs and remixes often exist nowhere else.
func searchRow(r innertube.Node) (innertube.Item, bool) {
	if v := musicVideoTypeOf(r); v == videoPodcast || v == videoOfficial {
		return innertube.Item{}, false
	}
	it, ok := innertube.ItemFromListRow(r)
	return it, ok && it.Type != "Profile" && it.Type != "Podcast" && it.Type != "Episode"
}

// playCount reads the "1.2B plays" part of a list row's byline columns;
// 0 when there is none.
func playCount(r innertube.Node) int64 {
	cols := r.Get("flexColumns").Arr()
	for i := 1; i < len(cols); i++ {
		if c := bylinePlayCount(cols[i].Get("musicResponsiveListItemFlexColumnRenderer", "text").Runs()); c > 0 {
			return c
		}
	}
	return 0
}

// bylinePlayCount reads the "<count> play(s)" part of a byline split at " • ".
func bylinePlayCount(text string) int64 {
	for _, part := range strings.Split(text, "•") {
		part = strings.TrimSpace(part)
		if strings.HasSuffix(part, " play") || strings.HasSuffix(part, " plays") {
			return innertube.ParseCount(part)
		}
	}
	return 0
}

var _ source.CatalogPager = (*discovery)(nil)

// Search filters (the chips of a search page) by kind.
var searchFilters = map[string]string{
	source.CatalogTracks:    "EgWKAQIIAWoSEAUQCRADEAQQChAQEBUQDhAR",
	source.CatalogAlbums:    "EgWKAQIYAWoSEAUQCRADEAQQChAQEBUQDhAR",
	source.CatalogArtists:   "EgWKAQIgAWoSEAUQCRADEAQQChAQEBUQDhAR",
	source.CatalogPlaylists: "EgeKAQQoAEABahIQBRAJEAMQBBAKEBAQFRAOEBE%3D",
}

var searchCursorChars = regexp.MustCompile(`^[A-Za-z0-9_%=-]+$`)

// validCursor accepts 1 to 4096 bytes of token characters (RE2 caps a repeat at 1000).
func validCursor(s string) bool {
	return len(s) > 0 && len(s) <= 4096 && searchCursorChars.MatchString(s)
}

// catalogPage reads one page of a single kind. The cursor is YouTube's
// continuation token; it is checked on the way in and out, and a page that
// repeats the one asked for ends the list.
func (d *discovery) catalogPage(ctx context.Context, query, kind, cursor string, prio aifilter.Priority) (source.CatalogPage, error) {
	query = source.Clean(query)
	if query == "" {
		return source.CatalogPage{}, errors.New("empty search")
	}
	filter, ok := searchFilters[kind]
	if !ok {
		return source.CatalogPage{}, errors.New("unknown search kind")
	}
	if cursor != "" && !validCursor(cursor) {
		return source.CatalogPage{}, errors.New("invalid cursor")
	}
	var n innertube.Node
	var err error
	shelf := func() innertube.Node { return n.First("musicShelfRenderer") }
	if cursor == "" {
		n, err = d.c.Search(ctx, query, filter)
	} else {
		n, err = d.c.Post(ctx, "search", map[string]any{"continuation": cursor}, innertube.AuthNever)
		shelf = func() innertube.Node { return n.Get("continuationContents", "musicShelfContinuation") }
	}
	if err != nil {
		return source.CatalogPage{}, err
	}
	sh := shelf()
	page := source.CatalogPage{}
	seen := map[string]bool{}
	for _, r := range sh.Get("contents").Arr() {
		it, ok := searchRow(r.Get("musicResponsiveListItemRenderer"))
		if !ok {
			continue
		}
		switch {
		case kind == source.CatalogTracks && it.Kind == innertube.ItemTrack:
			t := d.track(it.Track)
			if d.validTrack(t, it.Track.Greyed) && !seen[t.ID] && !d.hidesTrack(t) {
				seen[t.ID] = true
				page.Tracks = append(page.Tracks, t)
			}
		case kind == source.CatalogAlbums && (it.Kind == innertube.ItemAlbum || it.Kind == innertube.ItemSingle):
			a := d.album(it.Album)
			if catalogID(a.ID) && a.Name != "" && !seen[a.ID] && !d.hidesAlbum(a) {
				seen[a.ID] = true
				page.Albums = append(page.Albums, a)
			}
		case kind == source.CatalogArtists && it.Kind == innertube.ItemArtist:
			a := d.artist(it.Artist)
			if catalogID(a.ID) && a.Name != "" && !seen[a.ID] && !d.hidesArtist(a) {
				seen[a.ID] = true
				page.Artists = append(page.Artists, a)
			}
		case kind == source.CatalogPlaylists && it.Kind == innertube.ItemPlaylist:
			p := d.playlist(it.Playlist)
			if catalogID(p.ID) && p.Name != "" && !seen[p.ID] {
				seen[p.ID] = true
				page.Playlists = append(page.Playlists, p)
			}
		}
	}
	d.hide.verify(ctx, page.Tracks, prio)
	page.Tracks = d.hide.tracks(page.Tracks)
	d.keep(page.Tracks)
	next := sh.Get("continuations").Arr()
	if len(next) > 0 {
		token := next[0].Get("nextContinuationData", "continuation").Str()
		if token != cursor && validCursor(token) {
			page.Cursor = token
		}
	}
	return page, nil
}
