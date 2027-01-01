package ytmusic

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	// gridPages bounds the continuation walk of a discography, and
	// sectionAlbums the albums read from one section.
	gridPages         = 10
	sectionAlbums     = 500
	discographyPrefix = "MPAD"
	playlistPrefix    = "VL"

	// songsParams opens an artist's songs playlist as its Top songs link
	// does. maxArtistSongs and songPages bound one read of that list,
	// songsBudget its time, as it outlives the request that started it.
	songsParams    = "ggMCCAI%3D"
	maxArtistSongs = 1000
	songPages      = 10
	songsBudget    = 30 * time.Second
)

var (
	_ source.ArtistReleases = (*discovery)(nil)
	_ source.ArtistSongs    = (*discovery)(nil)
	_ source.LimitedSongs   = (*discovery)(nil)
)

// releaseType is the Album.ReleaseType of an item kind; singles include EPs.
func releaseType(k innertube.ItemKind) string {
	if k == innertube.ItemSingle {
		return source.ReleaseSingle
	}
	return source.ReleaseAlbum
}

// CatalogArtist reads an artist page: its top songs, the album sections
// (More says the whole discography is longer), the artist's own playlists and
// related artists.
func (d *discovery) CatalogArtist(ctx context.Context, id string) (source.ArtistPage, error) {
	page, err := d.catalogArtist(ctx, id)
	return d.hide.artistPage(ctx, page), err
}

func (d *discovery) catalogArtist(ctx context.Context, id string) (source.ArtistPage, error) {
	if !catalogID(id) {
		return source.ArtistPage{}, errors.New("invalid artist id")
	}
	return cachedLoad(d, "artist|"+id, func() (source.ArtistPage, error) { return d.readArtistPage(ctx, id, true) })
}

// peekArtist is catalogArtist for a page nobody opened: a kept one is used, a
// read one isn't kept, so going through many artists leaves the kept pages of
// the user's own visits alone. A page without sections is an error, not an
// artist without releases.
func (d *discovery) peekArtist(ctx context.Context, id string) (source.ArtistPage, error) {
	if v, ok := d.fresh("artist|" + id); ok {
		if page, isPage := v.(source.ArtistPage); isPage {
			return page, nil
		}
	}
	if !catalogID(id) {
		return source.ArtistPage{}, errors.New("invalid artist id")
	}
	n, err := d.c.BrowseAnon(ctx, id, "")
	if err != nil {
		return source.ArtistPage{}, notFoundErr(err, "artist "+id)
	}
	return d.parseArtist(id, n, false)
}

// readArtistPage reads an artist page; keep also keeps where its long
// sections continue.
func (d *discovery) readArtistPage(ctx context.Context, id string, keep bool) (source.ArtistPage, error) {
	n, err := d.c.BrowseAnon(ctx, id, "")
	if err != nil {
		return source.ArtistPage{}, notFoundErr(err, "artist "+id)
	}
	return d.parseArtist(id, n, keep)
}

// parseArtist is artistPage for a page that was asked for; its banner is noted.
func (d *discovery) parseArtist(id string, n innertube.Node, keep bool) (source.ArtistPage, error) {
	page, err := d.artistPage(id, n, keep)
	if err == nil {
		d.noteArtist(id, page.Artist.CoverID, bannerPicture)
	}
	return page, err
}

// artistPage reads an artist page; the related artists' pictures are noted.
func (d *discovery) artistPage(id string, n innertube.Node, keep bool) (source.ArtistPage, error) {
	h, name := artistHeader(n)
	if name == "" {
		return source.ArtistPage{}, fmt.Errorf("artist %s: %w", id, source.ErrNotFound)
	}
	sub := h.First("subscribeButtonRenderer")
	page := source.ArtistPage{
		Artist: source.Artist{
			Library:     d.library,
			ID:          id,
			Name:        name,
			CoverID:     innertube.Thumbnail(h.Get("thumbnail")),
			Favorite:    sub.Get("subscribed").Bool(),
			Subscribers: innertube.ParseCount(sub.Get("shortSubscriberCountText").Runs()),
		},
		TopTracks: []source.Track{},
		Sections:  []source.ArtistSection{},
		Playlists: []source.Playlist{},
		Related:   []source.Artist{},
	}
	page.SongsID = songsPlaylistID(n)
	ref := source.ArtistRef{ID: id, Name: name}
	used := map[string]bool{}
	listed := map[string]bool{}
	channel := sub.Get("channelId").Str()
	var tracks []source.Track
	sections := n.First("sectionListRenderer").Get("contents")
	if !sections.Has() {
		return source.ArtistPage{}, fmt.Errorf("artist %s: the page wasn't understood", id)
	}
	for _, sec := range sections.Arr() {
		if shelf := sec.Get("musicShelfRenderer"); shelf.Has() {
			if len(page.TopTracks) > 0 {
				continue
			}
			for _, row := range shelf.Get("contents").Arr() {
				r := row.Get("musicResponsiveListItemRenderer")
				if lt, ok := innertube.TrackFromListItem(r); ok && !isPodcastRow(row) {
					if t := d.track(lt); d.validTrack(t, lt.Greyed) {
						t.Plays = playCount(r)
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
			r := c.Get("musicTwoRowItemRenderer")
			it, ok := innertube.ItemFromTwoRow(r)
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
			case innertube.ItemPlaylist:
				// "Featured on" holds other people's playlists; shelf titles are localized, the owner's link isn't.
				if p := d.playlist(it.Playlist); ownedBy(r, channel) && catalogID(p.ID) && p.Name != "" && !listed[p.ID] {
					listed[p.ID] = true
					page.Playlists = append(page.Playlists, p)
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
			if keep {
				d.store("section|"+id+"|"+sec.ID, more.Get("browseId").Str())
			}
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

// ownedBy reports whether a card's subtitle links the channel behind the
// artist's Subscribe button.
func ownedBy(card innertube.Node, channel string) bool {
	return channel != "" && slices.ContainsFunc(card.Get("subtitle", "runs").Arr(), func(run innertube.Node) bool {
		return run.Get("navigationEndpoint", "browseEndpoint", "browseId").Str() == channel
	})
}

// artistHeader is an artist page's header and the name in it, "" when the page
// has none.
func artistHeader(n innertube.Node) (innertube.Node, string) {
	h := n.Get("header").First("musicImmersiveHeaderRenderer")
	if !h.Has() {
		h = n.Get("header").First("musicVisualHeaderRenderer")
	}
	return h, source.Clean(h.Get("title").Runs())
}

// CatalogArtistAlbums returns a whole section of an artist's discography;
// section is the id CatalogArtist gave it. A failed continuation page fails
// the call, so a cut-short list never passes for the whole section.
func (d *discovery) CatalogArtistAlbums(ctx context.Context, artistID, section string) ([]source.Album, error) {
	albums, err := d.catalogArtistAlbums(ctx, artistID, section)
	if !d.hide.onFor(ctx, artistID) {
		return albums, err
	}
	return d.hide.albums(albums), err
}

func (d *discovery) catalogArtistAlbums(ctx context.Context, artistID, section string) ([]source.Album, error) {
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
// newest first or popular.
func (d *discovery) CatalogArtistReleases(ctx context.Context, artistID, sort string) ([]source.Album, error) {
	albums, err := d.catalogArtistReleases(ctx, artistID, sort)
	if !d.hide.onFor(ctx, artistID) {
		return albums, err
	}
	return d.hide.albums(albums), err
}

func (d *discovery) catalogArtistReleases(ctx context.Context, artistID, sort string) ([]source.Album, error) {
	if !catalogID(artistID) {
		return nil, errors.New("invalid artist id")
	}
	switch sort {
	case source.SortNewest:
		return d.releases(ctx, artistID)
	case source.SortPopular:
		return d.popularReleases(ctx, artistID)
	}
	return nil, errors.New("unknown sort")
}

// releases are the artist's releases newest first. A section that fails
// fails the call, so a partial discography never passes for the whole one.
func (d *discovery) releases(ctx context.Context, artistID string) ([]source.Album, error) {
	return cachedLoad(d, "releases|"+artistID, func() ([]source.Album, error) {
		page, err := d.catalogArtist(ctx, artistID)
		if err != nil {
			return nil, err
		}
		out := []source.Album{}
		seen := map[string]bool{}
		for _, sec := range page.Sections {
			albums := sec.Albums
			if sec.More {
				if albums, err = d.catalogArtistAlbums(ctx, artistID, sec.ID); err != nil {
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
		slices.SortStableFunc(out, func(a, b source.Album) int { return newestFirst(a.Year, b.Year) })
		return out, nil
	})
}

// popularReleases orders the releases by the summed plays of the artist's
// songs on each; YouTube Music has no popularity of its own for a release.
// Releases without such plays follow, newest first.
func (d *discovery) popularReleases(ctx context.Context, artistID string) ([]source.Album, error) {
	rel, err := d.releases(ctx, artistID)
	if err != nil {
		return nil, err
	}
	songs, err := d.artistSongs(ctx, artistID)
	if err != nil {
		return nil, err
	}
	plays := map[string]int64{}
	for _, t := range songs {
		plays[t.AlbumID] += t.Plays
	}
	out := slices.Clone(rel)
	slices.SortStableFunc(out, func(a, b source.Album) int { return cmp.Compare(plays[b.ID], plays[a.ID]) })
	return out, nil
}

// newestFirst orders years newest first, unknown (0) ones last.
func newestFirst(a, b int) int {
	switch {
	case a == b:
		return 0
	case a == 0:
		return 1
	case b == 0:
		return -1
	}
	return b - a
}

// CatalogArtistSongs serves a page of the artist's songs list in the
// sort's order. The list is read once and kept like the other catalog
// pages, so the order holds while the pages load.
func (d *discovery) CatalogArtistSongs(ctx context.Context, artistID, sort string, offset, limit int) ([]source.Track, int, error) {
	switch {
	case !catalogID(artistID):
		return nil, 0, errors.New("invalid artist id")
	case sort != source.SortNewest && sort != source.SortPlays:
		return nil, 0, errors.New("unknown sort")
	case offset < 0:
		return nil, 0, errors.New("invalid cursor")
	case limit < 1:
		return nil, 0, errors.New("invalid page size")
	}
	songs, err := d.sortedSongs(ctx, artistID, sort)
	if err != nil {
		return nil, 0, err
	}
	if offset > len(songs) {
		return nil, 0, errors.New("invalid cursor")
	}
	end := offset + min(limit, len(songs)-offset)
	page := slices.Clone(songs[offset:end])
	// Pages are cut from the whole list and filtered after, so a verdict
	// that comes between two pages never moves the offsets.
	if d.hide.onFor(ctx, artistID) {
		d.hide.verify(ctx, page, aifilter.Display)
		page = d.hide.tracks(page)
	}
	d.keep(page)
	if end == len(songs) {
		return page, -1, nil
	}
	return page, end, nil
}

// sortedSongs is the artist's songs list in the sort's order. The songs
// carry no year: newest takes each one's from the artist's releases.
func (d *discovery) sortedSongs(ctx context.Context, artistID, sort string) ([]source.Track, error) {
	songs, err := d.artistSongs(ctx, artistID)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(songs)
	if sort == source.SortPlays {
		slices.SortStableFunc(out, func(a, b source.Track) int { return cmp.Compare(b.Plays, a.Plays) })
		return out, nil
	}
	rel, err := d.releases(ctx, artistID)
	if err != nil {
		return nil, err
	}
	years := make(map[string]int, len(rel))
	for _, a := range rel {
		years[a.ID] = a.Year
	}
	for i := range out {
		if out[i].Year == 0 {
			out[i].Year = years[out[i].AlbumID]
		}
	}
	slices.SortStableFunc(out, func(a, b source.Track) int { return newestFirst(a.Year, b.Year) })
	return out, nil
}

// songsRead is a read of an artist's songs list that concurrent callers share.
type songsRead struct {
	done   chan struct{}
	tracks []source.Track
	err    error
}

// artistSongs is the artist's songs list in playlist order, read at most
// once per discoveryTTL: callers that miss together wait for one read.
func (d *discovery) artistSongs(ctx context.Context, artistID string) ([]source.Track, error) {
	key := "songs|" + artistID
	d.mu.Lock()
	if e, ok := d.cache[key]; ok && d.now().Sub(e.at) < discoveryTTL {
		if songs, isList := e.val.([]source.Track); isList {
			d.mu.Unlock()
			return songs, nil
		}
	}
	r := d.songReads[artistID]
	if r == nil {
		r = &songsRead{done: make(chan struct{})}
		if d.songReads == nil {
			d.songReads = map[string]*songsRead{}
		}
		d.songReads[artistID] = r
		if !d.work.Go(func() { d.runSongsRead(ctx, artistID, r) }) {
			delete(d.songReads, artistID)
			r.err = errClosed
			close(r.done)
		}
	}
	d.mu.Unlock()
	select {
	case <-r.done:
		return r.tracks, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// runSongsRead keeps the first caller's context values but not its
// cancellation, so one caller giving up doesn't fail the others.
func (d *discovery) runSongsRead(ctx context.Context, artistID string, r *songsRead) {
	ctx, done := d.work.Detach(ctx)
	defer done()
	ctx, cancel := context.WithTimeout(ctx, songsBudget)
	defer cancel()
	tracks, err := d.readArtistSongs(ctx, artistID)
	if err == nil {
		d.store("songs|"+artistID, tracks)
	}
	d.mu.Lock()
	delete(d.songReads, artistID)
	d.mu.Unlock()
	r.tracks, r.err = tracks, err
	close(r.done)
}

// limitedKey keeps whether an artist's songs list was cut off.
const limitedKey = "limited|"

// ArtistSongsLimited implements source.LimitedSongs.
func (d *discovery) ArtistSongsLimited(artistID string) bool {
	v, _ := d.fresh(limitedKey + artistID)
	limited, _ := v.(bool)
	return limited
}

// readArtistSongs reads the playlist behind the artist's Top songs, up to
// maxArtistSongs songs in songPages requests. A failed continuation fails
// the read, so a cut-short list never passes for the whole one.
func (d *discovery) readArtistSongs(ctx context.Context, artistID string) ([]source.Track, error) {
	artist, err := d.catalogArtist(ctx, artistID)
	if err != nil {
		return nil, err
	}
	out := []source.Track{}
	d.store(limitedKey+artistID, false)
	if artist.SongsID == "" {
		return out, nil
	}
	n, err := d.c.BrowseAnonEnglish(ctx, playlistPrefix+artist.SongsID, songsParams)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		rows, next := shelfRows(n)
		for _, row := range rows {
			r := row.Get("musicResponsiveListItemRenderer")
			lt, ok := innertube.TrackFromListItem(r)
			if !ok || isPodcastRow(row) {
				continue
			}
			t := d.track(lt)
			if !d.validTrack(t, lt.Greyed) || seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			t.Plays = playCount(r)
			if out = append(out, t); len(out) == maxArtistSongs {
				d.store(limitedKey+artistID, true)
				return out, nil
			}
		}
		if next == "" {
			return out, nil
		}
		if page >= songPages {
			d.store(limitedKey+artistID, true)
			return out, nil
		}
		if n, err = d.c.ContinueAnonEnglish(ctx, next); err != nil {
			return nil, err
		}
	}
}
