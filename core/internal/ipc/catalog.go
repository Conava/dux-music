package ipc

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// catalogTimeout bounds one source's answer; a search gives each library its own.
const catalogTimeout = 30 * time.Second

// homeShelfTimeout covers a Home shelf that reads many artist pages through
// the service's rate limit.
const homeShelfTimeout = 5*time.Minute + 5*time.Second

// artistSongsPage is the page size of catalog.artistSongs, whose cursor is
// the decimal offset of the next song.
const artistSongsPage = 100

const codeOnlineSearchOff = "onlineSearchOff"

var songsCursor = regexp.MustCompile(`^[0-9]{1,7}$`)

const (
	defaultCatalogSearch = 10
	maxCatalogSearch     = 50
	defaultRadioTracks   = 50
)

// firstDesc describes the first param of the playlist reads.
const firstDesc = "true: answer with the first page when more follows (partial), then publish playlistComplete or playlistFailed on topic playlistLoad"

// RegisterCatalog adds the methods that open a source's online catalog,
// recommendations, explore pages and radio.
func RegisterCatalog(r *Registry, d *Deps) {
	r.Topics(TopicPlaylistLoad)
	r.Group("catalog", func(ctx context.Context, w *ConnWriter, req Request) { handleCatalog(ctx, w, req, *d) },
		MethodSpec{Name: "catalog.search", Desc: "Search the whole catalog of every source that has one", Params: []ParamSpec{Req("query", ""), Opt("limit", "per kind, 1-50, default 10")}, Read: true},
		MethodSpec{Name: "catalog.searchPage", Desc: "One page of a source's catalog search for one kind", Params: []ParamSpec{Req("library", ""), Req("query", ""), Req("type", "tracks, albums, artists or playlists"), Opt("cursor", "cursor of the previous page, empty for the first")}, Read: true},
		MethodSpec{Name: "catalog.artistReleases", Desc: "Every album, single and EP of an online artist", Params: []ParamSpec{Req("library", ""), Req("id", "artist id"), Opt("sort", "newest (default) or popular")}, Read: true},
		MethodSpec{Name: "catalog.artistSongs", Desc: "One page of all songs of an online artist", Params: []ParamSpec{Req("library", ""), Req("id", "artist id"), Opt("sort", "newest (default) or plays"), Opt("cursor", "cursor of the previous page, empty for the first")}, Read: true},
		MethodSpec{Name: "catalog.homeShelf", Desc: "One of Home's shelves for a source's account; empty when the account has none", Params: []ParamSpec{Req("library", ""), Req("id", "new-from-artists, mixes, discover or new-releases"), Opt("cursor", "cursor of the previous page of a shelf that has more; empty for the first page"), Opt("page", "true: the shelf's own page is open, so it is read ahead of background loads"), Opt("refresh", "true: ask the service again rather than answer from what was kept, at most every 30 seconds")}, Read: true},
		MethodSpec{Name: "catalog.album", Desc: "An album of a source's online catalog with its tracks", Params: []ParamSpec{Req("library", ""), Req("id", "album id")}, Read: true},
		MethodSpec{Name: "catalog.artist", Desc: "An artist of a source's online catalog: top tracks, album sections, own playlists, related artists", Params: []ParamSpec{Req("library", ""), Req("id", "artist id")}, Read: true},
		MethodSpec{Name: "catalog.artistAlbums", Desc: "The whole album section of an online artist", Params: []ParamSpec{Req("library", ""), Req("id", "artist id"), Req("section", "section id from catalog.artist")}, Read: true},
		MethodSpec{Name: "catalog.playlist", Desc: "A playlist of a source's online catalog with its tracks", Params: []ParamSpec{Req("library", ""), Req("id", "playlist id"), Opt("first", firstDesc)}, Read: true},
		MethodSpec{Name: "catalog.recommendations", Desc: "Suggested shelves for a source's account; where known, kind names a shelf in every language, kindPending says it may still come and kindUnknown that it was never looked up", Params: []ParamSpec{Req("library", ""), Opt("refresh", "true: ask the service again rather than answer from what was kept, at most every 30 seconds")}, Read: true},
		MethodSpec{Name: "catalog.explore", Desc: "A source's explore page: charts, new releases, moods, genres", Params: []ParamSpec{Req("library", ""), Opt("refresh", "true: ask the service again rather than answer from what was kept, at most every 30 seconds")}, Read: true},
		MethodSpec{Name: "catalog.category", Desc: "The shelves of one mood or genre of the explore page", Params: []ParamSpec{Req("library", ""), Req("id", "mood or genre id from catalog.explore")}, Read: true},
		MethodSpec{Name: "catalog.aiMarks", Desc: "Which of the shown tracks and artists are known as AI-generated, answered at once from what is known; the others are checked in the background and a catalog.ai event follows with what is found. Empty while the source hides AI-generated music", Params: []ParamSpec{Req("library", ""), Opt("tracks", "[{id, artist, album}], up to 100"), Opt("artists", "artist ids, up to 100")}, Read: true},
		MethodSpec{Name: "catalog.radio", Desc: "A mix of tracks like a seed track, the seed first", Params: []ParamSpec{Req("library", ""), Req("id", "seed track id"), Opt("limit", "1-100, default 50")}, Read: true},
	)
}

func handleCatalog(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	searching := req.Method == "catalog.search" || req.Method == "catalog.searchPage"
	if searching && deps.Settings != nil && !deps.Settings.Get().Allows(settings.Search) {
		_ = w.WriteResponse(codedError{ID: req.ID, Error: "online search is turned off", Code: codeOnlineSearchOff})
		return
	}
	if req.Method == "catalog.search" {
		catalogSearch(ctx, w, req, deps)
		return
	}
	lib := Str(p, "library")
	if lib == "" {
		w.RespondError(req.ID, "library is required")
		return
	}
	if req.Method == "catalog.aiMarks" {
		catalogAIMarks(w, req, deps, lib)
		return
	}
	if req.Method == "catalog.searchPage" {
		catalogSearchPage(ctx, w, req, deps, lib)
		return
	}
	id := source.Clean(Str(p, "id"))
	if id == "" && req.Method != "catalog.recommendations" && req.Method != "catalog.explore" {
		w.RespondError(req.ID, "id is required")
		return
	}
	if anew, _ := Bool(p, "refresh"); anew {
		ctx = source.WithRefresh(ctx)
	}
	if req.Method == "catalog.homeShelf" {
		catalogHomeShelf(ctx, w, req, deps, lib, id)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()
	switch req.Method {
	case "catalog.artistReleases":
		sort := sortParam(p, source.SortPopular)
		if sort == "" {
			w.RespondError(req.ID, "sort must be newest or popular")
			return
		}
		c, err := Capability[source.ArtistReleases](deps.Libraries, lib, "artist releases")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		albums, err := c.CatalogArtistReleases(ctx, id, sort)
		replyServer(w, req.ID)(albumsReply(deps, albums), err)
	case "catalog.artistSongs":
		catalogArtistSongs(ctx, w, req, deps, lib, id)
	case "catalog.album":
		c, err := Capability[source.OnlineCatalog](deps.Libraries, lib, "an online catalog")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		a, err := c.CatalogAlbum(ctx, id)
		replyServer(w, req.ID)(albumReply(deps, a), err)
	case "catalog.artist":
		c, err := Capability[source.OnlineCatalog](deps.Libraries, lib, "an online catalog")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		page, err := c.CatalogArtist(ctx, id)
		replyServer(w, req.ID)(artistReply(deps, page), err)
	case "catalog.artistAlbums":
		section := source.Clean(Str(p, "section"))
		if section == "" {
			w.RespondError(req.ID, "section is required")
			return
		}
		c, err := Capability[source.OnlineCatalog](deps.Libraries, lib, "an online catalog")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		albums, err := c.CatalogArtistAlbums(ctx, id, section)
		replyServer(w, req.ID)(albumsReply(deps, albums), err)
	case "catalog.playlist":
		c, err := Capability[source.OnlineCatalog](deps.Libraries, lib, "an online catalog")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		pl, err := readPlaylist(ctx, deps, c, lib, id, true, first(p), func() (source.Playlist, error) { return c.CatalogPlaylist(ctx, id) })
		reply := playlistReply(deps, pl)
		if err == nil {
			deps.Libraries.DatePlaylist(ctx, lib, &reply)
		}
		replyServer(w, req.ID)(reply, err)
	case "catalog.recommendations":
		rec, err := Capability[source.Recommendations](deps.Libraries, lib, "recommendations")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		shelves, err := rec.Recommendations(ctx)
		replyServer(w, req.ID)(shelvesReply(deps, shelves), err)
	case "catalog.explore":
		ex, err := Capability[source.Explorer](deps.Libraries, lib, "an explore page")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		page, err := ex.Explore(ctx)
		replyServer(w, req.ID)(exploreReply(deps, page), err)
	case "catalog.category":
		ex, err := Capability[source.Explorer](deps.Libraries, lib, "an explore page")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		shelves, err := ex.ExploreCategory(ctx, id)
		replyServer(w, req.ID)(shelvesReply(deps, shelves), err)
	case "catalog.radio":
		limit, err := Int(p, "limit", defaultRadioTracks)
		if err == nil && (limit < 1 || limit > source.MaxRadioTracks) {
			err = fmt.Errorf("limit must be 1-%d", source.MaxRadioTracks)
		}
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		rd, err := Capability[source.Radio](deps.Libraries, lib, "radio")
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		tracks, err := rd.Radio(ctx, id, limit)
		replyServer(w, req.ID)(trackList(deps, tracks), err)
	}
}

func catalogSearchPage(ctx context.Context, w *ConnWriter, req Request, deps Deps, lib string) {
	p := req.Params
	kind := Str(p, "type")
	if !source.ValidCatalogKind(kind) {
		w.RespondError(req.ID, "type must be tracks, albums, artists or playlists")
		return
	}
	query := source.Clean(Str(p, "query"))
	if query == "" {
		w.RespondError(req.ID, "query is required")
		return
	}
	c, err := Capability[source.CatalogPager](deps.Libraries, lib, "paged search")
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()
	page, err := c.CatalogSearchPage(ctx, query, kind, Str(p, "cursor"))
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	var items any
	switch kind {
	case source.CatalogTracks:
		items = trackList(deps, page.Tracks)
	case source.CatalogAlbums:
		items = albumsReply(deps, page.Albums)
	case source.CatalogArtists:
		items = artistsReply(deps, page.Artists)
	default:
		items = playlistsReply(deps, page.Playlists)
	}
	w.Respond(req.ID, map[string]any{"library": lib, "type": kind, "cursor": page.Cursor, "items": items})
}

// sortParam is the request's sort: newest when it names none, else the one
// other order the method knows; "" for anything else.
func sortParam(p map[string]any, other string) string {
	switch sort := Str(p, "sort"); sort {
	case "", source.SortNewest:
		return source.SortNewest
	case other:
		return sort
	}
	return ""
}

func catalogArtistSongs(ctx context.Context, w *ConnWriter, req Request, deps Deps, lib, id string) {
	p := req.Params
	sort := sortParam(p, source.SortPlays)
	if sort == "" {
		w.RespondError(req.ID, "sort must be newest or plays")
		return
	}
	cursor := Str(p, "cursor")
	offset := 0
	if cursor != "" {
		if !songsCursor.MatchString(cursor) {
			w.RespondError(req.ID, "invalid cursor")
			return
		}
		offset, _ = strconv.Atoi(cursor)
	}
	c, err := Capability[source.ArtistSongs](deps.Libraries, lib, "artist songs")
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	songs, next, err := c.CatalogArtistSongs(ctx, id, sort, offset, artistSongsPage)
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	cursor = ""
	if next >= 0 {
		cursor = strconv.Itoa(next)
	}
	w.Respond(req.ID, map[string]any{"library": lib, "cursor": cursor, "items": trackList(deps, songs)})
}

func catalogHomeShelf(ctx context.Context, w *ConnWriter, req Request, deps Deps, lib, id string) {
	if !source.ValidHomeShelf(id) {
		w.RespondError(req.ID, "id must be new-from-artists, mixes, discover, new-releases or trending")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, homeShelfTimeout)
	defer cancel()
	var shelf source.Shelf
	var err error
	if cursor := Str(req.Params, "cursor"); cursor != "" {
		var c source.HomeShelfPager
		if c, err = Capability[source.HomeShelfPager](deps.Libraries, lib, "paged home shelves"); err != nil {
			respondErr(w, req.ID, err)
			return
		}
		shelf, err = c.HomeShelfPage(ctx, id, cursor)
	} else {
		if all, _ := Bool(req.Params, "all"); all {
			ctx = source.WithSeeAll(ctx)
		}
		var c source.HomeShelves
		if c, err = Capability[source.HomeShelves](deps.Libraries, lib, "home shelves"); err != nil {
			respondErr(w, req.ID, err)
			return
		}
		shelf, err = c.HomeShelf(ctx, id)
	}
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	w.Respond(req.ID, shelvesReply(deps, []source.Shelf{shelf})[0])
}

// TopicCatalogAI carries the verdicts a catalog.aiMarks asked for that came in
// after its answer: {library, tracks, artists}, the ids known as AI-generated.
const TopicCatalogAI = "catalog.ai"

const (
	maxAIMarks = 100
	// aiChecks bounds the background checks running at once; a request over
	// it is answered from what is known and starts none.
	aiChecks   = 4
	aiCheckFor = 30 * time.Second
)

var aiCheckSlots = make(chan struct{}, aiChecks)

func aiQuery(p map[string]any) (source.AIQuery, bool) {
	var q source.AIQuery
	tracks, ok := p["tracks"].([]any)
	if _, given := p["tracks"]; given && !ok {
		return q, false
	}
	for _, v := range tracks {
		m, ok := v.(map[string]any)
		if !ok || len(q.Tracks) >= maxAIMarks {
			continue
		}
		if t := (source.AITrack{ID: source.Clean(Str(m, "id")), ArtistID: source.Clean(Str(m, "artist")), AlbumID: source.Clean(Str(m, "album"))}); t.ID != "" {
			q.Tracks = append(q.Tracks, t)
		}
	}
	artists, ok := p["artists"].([]any)
	if _, given := p["artists"]; given && !ok {
		return q, false
	}
	for _, v := range artists {
		if id, ok := v.(string); ok && source.Clean(id) != "" && len(q.Artists) < maxAIMarks {
			q.Artists = append(q.Artists, source.Clean(id))
		}
	}
	return q, true
}

// catalogAIMarks answers from what is known and never waits for a check; the
// tracks still unknown are checked behind everything else, and what they
// show comes as a TopicCatalogAI event.
func catalogAIMarks(w *ConnWriter, req Request, deps Deps, lib string) {
	c, err := Capability[source.AIMarker](deps.Libraries, lib, "AI marks")
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	q, ok := aiQuery(req.Params)
	if !ok {
		w.RespondError(req.ID, "tracks and artists must be lists")
		return
	}
	known := c.MarkedAI(deps.Ctx, q)
	pending := false
	if len(known.Unknown) > 0 {
		select {
		case aiCheckSlots <- struct{}{}:
			pending = true
			go func() {
				defer func() { <-aiCheckSlots }()
				ctx, cancel := context.WithTimeout(deps.Ctx, aiCheckFor)
				defer cancel()
				found := c.CheckMarkedAI(ctx, q)
				deps.Bus.Publish(TopicCatalogAI, map[string]any{"library": lib, "tracks": orEmpty(found.Tracks), "artists": orEmpty(found.Artists)})
			}()
		default:
		}
	}
	w.Respond(req.ID, map[string]any{"tracks": orEmpty(known.Tracks), "artists": orEmpty(known.Artists), "pending": pending})
}

// searchEntry is one library's part of a catalog search. A failure carries
// Error and Code instead of the results.
type searchEntry struct {
	Library string `json:"library"`
	*source.CatalogResult
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

func catalogSearch(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	query := source.Clean(Str(p, "query"))
	if query == "" {
		w.RespondError(req.ID, "query is required")
		return
	}
	limit, err := Int(p, "limit", defaultCatalogSearch)
	if err == nil && (limit < 1 || limit > maxCatalogSearch) {
		err = fmt.Errorf("limit must be 1-%d", maxCatalogSearch)
	}
	if err != nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	srcs, err := deps.Libraries.Working(ctx)
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	var capable []source.Source
	for _, src := range srcs {
		if _, ok := src.(source.OnlineCatalog); ok {
			capable = append(capable, src)
		}
	}
	entries := make([]searchEntry, len(capable))
	var wg sync.WaitGroup
	for i, src := range capable {
		wg.Go(func() {
			sctx, cancel := context.WithTimeout(ctx, catalogTimeout)
			defer cancel()
			id := src.Library().ID
			res, err := src.(source.OnlineCatalog).CatalogSearch(sctx, query, limit)
			if err != nil {
				log.Infof("catalog search in %s: %s", id, logtext.Clean(err.Error()))
				reply := serverReply(err)
				msg, code := reply.Error, reply.Code
				entries[i] = searchEntry{Library: id, Error: msg, Code: code}
				return
			}
			res = resultReply(deps, res)
			entries[i] = searchEntry{Library: id, CatalogResult: &res}
		})
	}
	wg.Wait()
	w.Respond(req.ID, entries)
}

// The reply helpers annotate copies: a source may hand out values it caches.

func resultReply(deps Deps, r source.CatalogResult) source.CatalogResult {
	r.Artists = artistsReply(deps, r.Artists)
	r.Albums = albumsReply(deps, r.Albums)
	r.Tracks = trackList(deps, r.Tracks)
	r.Playlists = playlistsReply(deps, r.Playlists)
	return r
}

func artistReply(deps Deps, a source.ArtistPage) source.ArtistPage {
	a.TopTracks = trackList(deps, a.TopTracks)
	annotate(deps, &a.Artist)
	a.Related = artistsReply(deps, a.Related)
	a.Playlists = playlistsReply(deps, a.Playlists)
	a.Sections = slices.Clone(orEmpty(a.Sections))
	for i := range a.Sections {
		a.Sections[i].Albums = albumsReply(deps, a.Sections[i].Albums)
	}
	return a
}

func albumReply(deps Deps, a source.Album) source.Album {
	a.Tracks = slices.Clone(a.Tracks)
	annotate(deps, &a)
	return a
}

// readPlaylist reads a playlist whole. With first set, a source that can
// (source.PlaylistPager) answers with the first page at once and reports the
// rest on TopicPlaylistLoad as playlistComplete, or playlistFailed when the
// rest could not be read.
func readPlaylist(ctx context.Context, deps Deps, src any, lib, id string, catalog, first bool, full func() (source.Playlist, error)) (source.Playlist, error) {
	pager, ok := src.(source.PlaylistPager)
	switch {
	case !ok:
		return full()
	case !first:
		return pager.ReadPlaylist(ctx, id, catalog)
	}
	return pager.PlaylistFirst(ctx, id, catalog, func(_ source.Playlist, err error) {
		event := "playlistComplete"
		if err != nil {
			event = "playlistFailed"
		}
		deps.Bus.Publish(TopicPlaylistLoad, map[string]string{"type": event, "library": lib, "id": id})
	})
}

func playlistReply(deps Deps, pl source.Playlist) source.Playlist {
	pl.Tracks = slices.Clone(pl.Tracks)
	annotate(deps, &pl)
	return pl
}

func albumsReply(deps Deps, albums []source.Album) []source.Album {
	albums = slices.Clone(orEmpty(albums))
	for i := range albums {
		albums[i].Tracks = slices.Clone(albums[i].Tracks)
	}
	annotate(deps, &albums)
	return albums
}

func trackList(deps Deps, tracks []source.Track) []source.Track {
	tracks = slices.Clone(orEmpty(tracks))
	annotate(deps, &tracks)
	return tracks
}

func artistsReply(deps Deps, artists []source.Artist) []source.Artist {
	artists = slices.Clone(orEmpty(artists))
	annotate(deps, &artists)
	return artists
}

func playlistsReply(deps Deps, playlists []source.Playlist) []source.Playlist {
	playlists = slices.Clone(orEmpty(playlists))
	for i := range playlists {
		playlists[i] = playlistReply(deps, playlists[i])
	}
	return playlists
}

// FinishShelves is what a reply does to shelves another package made: copies
// of them with this device's play counts and favorites, and tracks that say
// whether they can play.
func FinishShelves(deps Deps, shelves []source.Shelf) []source.Shelf {
	shelves = shelvesReply(deps, shelves)
	var tracks []source.Track
	each := func(f func(t *source.Track)) {
		for _, s := range shelves {
			for _, it := range s.Items {
				if it.Track != nil {
					f(it.Track)
				}
			}
		}
	}
	each(func(t *source.Track) { tracks = append(tracks, *t) })
	deps.Libraries.Refresh(deps.Ctx, tracks)
	next := 0
	each(func(t *source.Track) {
		*t = tracks[next]
		annotateStats(deps, t)
		next++
	})
	return shelves
}

// shelvesReply copies the shelves, since the source hands out cached ones,
// and asks for the favorite overlay once for all of them.
func shelvesReply(deps Deps, shelves []source.Shelf) []source.Shelf {
	shelves = slices.Clone(orEmpty(shelves))
	for i := range shelves {
		items := slices.Clone(orEmpty(shelves[i].Items))
		for j := range items {
			it := &items[j]
			switch {
			case it.Track != nil:
				t := *it.Track
				it.Track = &t
				annotateStats(deps, it.Track)
			case it.Album != nil:
				a := *it.Album
				a.Tracks = slices.Clone(a.Tracks)
				it.Album = &a
				annotateStats(deps, it.Album)
			case it.Playlist != nil:
				pl := *it.Playlist
				pl.Tracks = slices.Clone(pl.Tracks)
				it.Playlist = &pl
				annotateStats(deps, it.Playlist)
			case it.Artist != nil:
				ar := *it.Artist
				it.Artist = &ar
				annotateStats(deps, it.Artist)
			}
		}
		shelves[i].Items = items
	}
	deps.Libraries.Overlay(deps.Ctx, &shelves)
	return shelves
}

func exploreReply(deps Deps, e source.ExplorePage) source.ExplorePage {
	e.Charts = shelvesReply(deps, e.Charts)
	e.NewReleases = albumsReply(deps, e.NewReleases)
	e.Moods = orEmpty(e.Moods)
	e.Genres = orEmpty(e.Genres)
	return e
}

// orEmpty keeps a list an array in the reply.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
