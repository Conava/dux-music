package ytmusic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// Browse ids of the account's lists.
const (
	browseSongs         = "FEmusic_liked_videos"
	browseLiked         = "VLLM"
	browseSavedAlbums   = "FEmusic_liked_albums"
	browseLibraryArtist = "FEmusic_library_corpus_track_artists"
	browseSubscriptions = "FEmusic_library_corpus_artists"
	browsePlaylists     = "FEmusic_liked_playlists"
)

// maxListItems caps how much of one list a read takes.
var maxListItems = 10_000

const (
	// maxListPages stops a list whose continuations never end.
	maxListPages = 400

	// A snapshot is rebuilt when a walk starts (Artists), kept for the next
	// calls of that walk and for plain browsing, and never replaced while a
	// walk pages through it.
	startMaxAge  = 15 * time.Second
	walkMaxAge   = time.Minute
	browseMaxAge = 10 * time.Minute
	anyAge       = time.Duration(1 << 62)

	// savedAlbumTTL is how long a saved album's track list is trusted before
	// its page is read again.
	savedAlbumTTL = 12 * time.Hour

	maxLibrarySearch = 100
)

var shelfKeys = []string{
	"musicShelfRenderer", "musicPlaylistShelfRenderer", "gridRenderer",
	"musicShelfContinuation", "musicPlaylistShelfContinuation", "gridContinuation",
}

// libraryShelf is the list of items a browse page or a continuation holds: the
// first shelf of a playlist or album page's main column, or of a library tab.
func libraryShelf(n innertube.Node) innertube.Node {
	cc := n.Get("continuationContents")
	for _, k := range shelfKeys {
		if sh := cc.Get(k); sh.Has() {
			return sh
		}
	}
	if a := n.Get("onResponseReceivedActions", 0, "appendContinuationItemsAction"); a.Has() {
		return a
	}
	sections := n.Get("contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents")
	if !sections.Has() {
		sections = n.Get("contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents")
	}
	for _, section := range sections.Arr() {
		// The saved albums tab wraps its grid in an item section.
		for _, part := range append([]innertube.Node{section}, section.Get("itemSectionRenderer", "contents").Arr()...) {
			for _, k := range shelfKeys {
				if sh := part.Get(k); sh.Has() {
					return sh
				}
			}
		}
	}
	return innertube.Node{}
}

// shelfRows are the rows of a page and the token of the next one, if any.
func shelfRows(n innertube.Node) (rows []innertube.Node, next string) {
	shelf := libraryShelf(n)
	items := shelf.Get("contents")
	if !items.Has() {
		items = shelf.Get("items")
	}
	if !items.Has() {
		items = shelf.Get("continuationItems")
	}
	rows = items.Arr()
	next = shelf.Get("continuations", 0, "nextContinuationData", "continuation").Str()
	for i, r := range rows {
		if tok := r.Get("continuationItemRenderer", "continuationEndpoint", "continuationCommand", "token").Str(); tok != "" {
			next, rows = tok, rows[:i]
			break
		}
	}
	return rows, next
}

// walkRows reads a list and its continuations one page at a time and hands
// each row to visit, so a long list is never held as raw JSON. It returns the
// first page, for the header.
func (s *Source) walkRows(ctx context.Context, browseID string, auth innertube.Auth, limit int, visit func(row innertube.Node)) (innertube.Node, error) {
	return s.walkPages(ctx, browseID, auth, limit, visit, nil)
}

// walkPages is walkRows that also calls onFirst once the first page's rows
// are visited, with that page and whether another page follows. onFirst
// returns the context for the pages after it, or nil to end the walk there.
func (s *Source) walkPages(ctx context.Context, browseID string, auth innertube.Auth, limit int, visit func(row innertube.Node), onFirst func(first innertube.Node, more bool) context.Context) (innertube.Node, error) {
	first, _, err := walkPages(ctx, s.client, browseID, auth, limit, visit, onFirst)
	return first, s.fail(err)
}

// walkPages is Source.walkPages on a client, its errors as the client has them.
// cut says the list goes on past maxListItems; a shorter limit is the
// caller's own choice and doesn't count.
func walkPages(ctx context.Context, c *innertube.Client, browseID string, auth innertube.Auth, limit int, visit func(row innertube.Node), onFirst func(first innertube.Node, more bool) context.Context) (first innertube.Node, cut bool, err error) {
	defer func() {
		if cut {
			log.Warnf("ytmusic: a list has more than %d entries and is read up to there", limit)
		}
	}()
	body := innertube.BrowseBody(browseID, "")
	seen := map[string]bool{}
	count := 0
	for page := 0; page < maxListPages; page++ {
		n, err := c.Post(ctx, "browse", body, auth)
		if err != nil {
			return first, false, err
		}
		if page == 0 {
			first = n
		}
		rows, next := shelfRows(n)
		for _, r := range rows {
			if count >= limit {
				cut = limit == maxListItems
				break
			}
			count++
			visit(r)
		}
		cut = cut || limit == maxListItems && count >= limit && next != ""
		more := next != "" && !seen[next] && count < limit && page+1 < maxListPages
		if page == 0 && onFirst != nil {
			next := onFirst(first, more)
			if next == nil {
				return first, cut, nil
			}
			ctx = next
		}
		if !more {
			return first, cut, nil
		}
		seen[next] = true
		body = map[string]any{"continuation": next}
	}
	return first, cut, nil
}

// fillTrack adds what only this library knows to a parsed track.
func (s *Source) fillTrack(lt innertube.ListTrack) source.Track {
	t := lt.Track
	t.Library = s.lib.ID
	t.Favorite = lt.LikeStatus == "LIKE"
	t.Disliked = lt.LikeStatus == "DISLIKE"
	return t
}

// readList reads one of the account's lists; cut says it goes on past what is
// read.
func (s *Source) readList(ctx context.Context, browseID string, auth innertube.Auth, visit func(row innertube.Node)) (cut bool, err error) {
	_, cut, err = walkPages(ctx, s.client, browseID, auth, maxListItems, visit, nil)
	return cut, s.fail(err)
}

// readTracks reads a list of songs.
func (s *Source) readTracks(ctx context.Context, browseID string, auth innertube.Auth) ([]source.Track, bool, error) {
	var tracks []source.Track
	cut, err := s.readList(ctx, browseID, auth, func(row innertube.Node) {
		if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok {
			tracks = append(tracks, s.fillTrack(lt))
		}
	})
	return tracks, cut, err
}

// readAlbums reads the saved albums grid.
func (s *Source) readAlbums(ctx context.Context) ([]source.Album, bool, error) {
	var albums []source.Album
	cut, err := s.readList(ctx, browseSavedAlbums, innertube.AuthRequired, func(row innertube.Node) {
		it, ok := innertube.ItemFromTwoRow(row.Get("musicTwoRowItemRenderer"))
		if !ok || (it.Kind != innertube.ItemAlbum && it.Kind != innertube.ItemSingle) || !checkBrowseID(it.Album.ID) {
			return
		}
		a := it.Album
		a.Library, a.Favorite = s.lib.ID, true
		albums = append(albums, a)
	})
	return albums, cut, err
}

// readArtists reads a list of artists; subscribed ones are favorites.
func (s *Source) readArtists(ctx context.Context, browseID string, subscribed bool) ([]source.Artist, bool, error) {
	var artists []source.Artist
	cut, err := s.readList(ctx, browseID, innertube.AuthRequired, func(row innertube.Node) {
		it, ok := innertube.ItemFromListRow(row.Get("musicResponsiveListItemRenderer"))
		if !ok || it.Kind != innertube.ItemArtist || !checkBrowseID(it.Artist.ID) {
			return
		}
		a := it.Artist
		a.Library, a.Favorite = s.lib.ID, subscribed
		artists = append(artists, a)
	})
	return artists, cut, err
}

// Favorites lists liked tracks, saved albums and subscribed artists, read as
// the sync reads them and never from a copy: the manager applies the answer,
// and an older list would take back a heart a sync has just brought in.
func (s *Source) Favorites(ctx context.Context) (source.SearchResult, error) {
	liked, cutLiked, err := s.readTracks(ctx, browseLiked, innertube.AuthRequired)
	if err != nil {
		return source.SearchResult{}, err
	}
	albums, cutAlbums, err := s.readAlbums(ctx)
	if err != nil {
		return source.SearchResult{}, err
	}
	artists, cutArtists, err := s.readArtists(ctx, browseSubscriptions, true)
	if err != nil {
		return source.SearchResult{}, err
	}
	for i := range liked {
		liked[i].Favorite = true
	}
	s.remember(liked)
	return source.SearchResult{
		Artists: append([]source.Artist{}, artists...),
		Albums:  append([]source.Album{}, albums...),
		Tracks:  append([]source.Track{}, liked...),
		Cut:     cutLiked || cutAlbums || cutArtists,
	}, nil
}

// snapshot is the whole saved library at one moment: the walk reads it in
// pages, and browsing before the first sync reads it whole.
type snapshot struct {
	built time.Time
	// cut says one of its lists went on past what is read.
	cut bool
	// gen is the Source's snapGen when the build started.
	gen     int
	artists []source.Artist
	albums  []source.Album
	tracks  []source.Track

	sortMu sync.Mutex
	sorted map[string][]source.Track
}

type snapshotFlight struct {
	done chan struct{}
	snap *snapshot
	err  error
}

type albumEntry struct {
	album   source.Album
	fetched time.Time
}

// current returns the snapshot when it is not older than maxAge, else builds
// one. Callers that arrive while one is being built wait for it.
func (s *Source) current(ctx context.Context, maxAge time.Duration) (*snapshot, error) {
	for {
		s.mu.Lock()
		// A like makes the snapshot old, except to the later pages of a walk.
		if sn := s.snap; sn != nil && time.Since(sn.built) <= maxAge && (sn.gen == s.snapGen || maxAge == anyAge) {
			s.mu.Unlock()
			return sn, nil
		}
		if f := s.flight; f != nil {
			s.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			// The builder gave up because its own caller did; try again.
			if f.err != nil && errors.Is(f.err, context.Canceled) && ctx.Err() == nil {
				continue
			}
			// A build that started before a like lacks it.
			if f.err == nil && f.snap != nil && maxAge != anyAge {
				s.mu.Lock()
				old := f.snap.gen != s.snapGen
				s.mu.Unlock()
				if old {
					continue
				}
			}
			return f.snap, f.err
		}
		f := &snapshotFlight{done: make(chan struct{})}
		s.flight = f
		s.mu.Unlock()
		return s.runFlight(ctx, f)
	}
}

func (s *Source) runFlight(ctx context.Context, f *snapshotFlight) (*snapshot, error) {
	s.mu.Lock()
	gen := s.snapGen
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if f.err == nil && f.snap != nil {
			f.snap.gen = gen
			s.snap = f.snap
		}
		s.flight = nil
		s.mu.Unlock()
		close(f.done)
	}()
	f.snap, f.err = s.buildSnapshot(ctx)
	return f.snap, f.err
}

// dropSnapshot makes the next walk build a new snapshot, so a sync right
// after a like sees it.
func (s *Source) dropSnapshot() {
	s.mu.Lock()
	s.snapGen++
	s.mu.Unlock()
}

// buildSnapshot reads every list and the tracks of every saved album. A list
// that fails fails the whole read: a partial library would make the sync
// remove what it didn't see.
func (s *Source) buildSnapshot(ctx context.Context) (*snapshot, error) {
	songs, cutSongs, err := s.readTracks(ctx, browseSongs, innertube.AuthRequired)
	if err != nil {
		return nil, err
	}
	liked, cutLiked, err := s.readTracks(ctx, browseLiked, innertube.AuthRequired)
	if err != nil {
		return nil, err
	}
	saved, cutSaved, err := s.readAlbums(ctx)
	if err != nil {
		return nil, err
	}
	libArtists, cutLibArtists, err := s.readArtists(ctx, browseLibraryArtist, false)
	if err != nil {
		return nil, err
	}
	subscribed, cutSubscribed, err := s.readArtists(ctx, browseSubscriptions, true)
	if err != nil {
		return nil, err
	}

	var albumTracks []source.Track
	var kept []source.Album
	for _, a := range saved {
		page, err := s.savedAlbum(ctx, a.ID)
		if errors.Is(err, source.ErrNotFound) {
			log.Warnf("library %s: saved album %s is gone", s.lib.Name, a.ID)
			continue
		}
		if err != nil {
			return nil, err
		}
		a.TrackCount, a.Duration = page.TrackCount, page.Duration
		for _, t := range page.Tracks {
			t.Favorite = false // the lists above say what is liked
			albumTracks = append(albumTracks, t)
		}
		kept = append(kept, a)
	}
	s.keepAlbums(kept)

	for i := range liked {
		liked[i].Favorite = true
	}
	tracks := unionTracks(songs, liked, albumTracks)
	albums := collectAlbums(kept, tracks)
	artists := collectArtists(s.lib.ID, libArtists, subscribed, tracks, albums)
	s.remember(tracks)
	return &snapshot{built: time.Now(), artists: artists, albums: albums, tracks: tracks, sorted: map[string][]source.Track{},
		cut: cutSongs || cutLiked || cutSaved || cutLibArtists || cutSubscribed}, nil
}

// savedAlbum is an album page, read again only when the copy is old.
func (s *Source) savedAlbum(ctx context.Context, id string) (source.Album, error) {
	s.mu.Lock()
	e, ok := s.albums[id]
	s.mu.Unlock()
	if ok && time.Since(e.fetched) < savedAlbumTTL {
		return e.album, nil
	}
	a, err := s.albumPage(ctx, id)
	if err != nil {
		return a, err
	}
	s.mu.Lock()
	s.albums[id] = albumEntry{album: a, fetched: time.Now()}
	s.mu.Unlock()
	return a, nil
}

// keepAlbums forgets the pages of albums that are no longer saved.
func (s *Source) keepAlbums(saved []source.Album) {
	keep := make(map[string]bool, len(saved))
	for _, a := range saved {
		keep[a.ID] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.albums {
		if !keep[id] {
			delete(s.albums, id)
		}
	}
}

// unionTracks merges lists of tracks by video id in the order given; a track
// seen again fills what the first sighting lacked.
func unionTracks(lists ...[]source.Track) []source.Track {
	var out []source.Track
	index := map[string]int{}
	for _, list := range lists {
		for _, t := range list {
			i, ok := index[t.ID]
			if !ok {
				index[t.ID] = len(out)
				out = append(out, t)
				continue
			}
			mergeTrack(&out[i], t)
		}
	}
	return out
}

func mergeTrack(dst *source.Track, src source.Track) {
	dst.Favorite = dst.Favorite || src.Favorite
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if len(dst.Artists) == 0 {
		dst.Artist, dst.ArtistID, dst.Artists = src.Artist, src.ArtistID, src.Artists
	}
	if dst.AlbumID == "" {
		dst.Album, dst.AlbumID = src.Album, src.AlbumID
	}
	if dst.AlbumArtist == "" {
		dst.AlbumArtist = src.AlbumArtist
	}
	if dst.TrackNo == 0 {
		dst.TrackNo = src.TrackNo
	}
	if dst.Year == 0 {
		dst.Year = src.Year
	}
	if dst.Duration == 0 {
		dst.Duration = src.Duration
	}
	if dst.CoverID == "" {
		dst.CoverID = src.CoverID
	}
}

// artistLine is the display string and first id of a list of artists.
func artistLine(refs []source.ArtistRef) (display, firstID string) {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}
	if len(refs) > 0 {
		firstID = refs[0].ID
	}
	return strings.Join(names, ", "), firstID
}

// collectAlbums returns the saved albums, sorted by name. Tracks gain the
// album artist and cover of their album, saved or not: an album that is only
// known from its tracks fills them without being listed.
func collectAlbums(saved []source.Album, tracks []source.Track) []source.Album {
	byID := make(map[string]source.Album, len(saved))
	for _, a := range saved {
		byID[a.ID] = a
	}
	for _, t := range tracks {
		if _, ok := byID[t.AlbumID]; !ok && checkBrowseID(t.AlbumID) {
			byID[t.AlbumID] = source.Album{Artist: t.Artist, CoverID: t.CoverID}
		}
	}
	for i := range tracks {
		if a, ok := byID[tracks[i].AlbumID]; ok {
			if tracks[i].AlbumArtist == "" {
				tracks[i].AlbumArtist = a.Artist
			}
			if tracks[i].CoverID == "" {
				tracks[i].CoverID = a.CoverID
			}
		}
	}
	out := slices.Clone(saved)
	slices.SortStableFunc(out, func(a, b source.Album) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// collectArtists merges the library's artist lists with the artists of its
// tracks and saved albums, and counts each one's saved albums.
func collectArtists(lib string, libraryArtists, subscribed []source.Artist, tracks []source.Track, albums []source.Album) []source.Artist {
	byID := map[string]*source.Artist{}
	add := func(a source.Artist) {
		if !checkBrowseID(a.ID) || a.Name == "" {
			return
		}
		if have, ok := byID[a.ID]; ok {
			have.Favorite = have.Favorite || a.Favorite
			if have.CoverID == "" {
				have.CoverID = a.CoverID
			}
			return
		}
		a.Library = lib
		byID[a.ID] = &a
	}
	for _, a := range slices.Concat(libraryArtists, subscribed) {
		add(a)
	}
	for _, t := range tracks {
		for _, r := range t.Artists {
			add(source.Artist{ID: r.ID, Name: r.Name})
		}
	}
	for _, al := range albums {
		for _, r := range al.Artists {
			add(source.Artist{ID: r.ID, Name: r.Name})
		}
	}
	for _, al := range albums {
		ids := map[string]bool{al.ArtistID: true}
		for _, r := range al.Artists {
			ids[r.ID] = true
		}
		for id := range ids {
			if a, ok := byID[id]; ok {
				a.AlbumCount++
			}
		}
	}
	out := make([]source.Artist, 0, len(byID))
	for _, a := range byID {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b source.Artist) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Artists reads the library afresh when a walk starts.
func (s *Source) Artists(ctx context.Context) ([]source.Artist, error) {
	sn, err := s.current(ctx, startMaxAge)
	if err != nil {
		return nil, err
	}
	return slices.Clone(sn.artists), nil
}

// Albums lists the saved albums, or the artist's among them.
func (s *Source) Albums(ctx context.Context, artistID string) ([]source.Album, error) {
	sn, err := s.current(ctx, browseMaxAge)
	if err != nil {
		return nil, err
	}
	if artistID == "" {
		return slices.Clone(sn.albums), nil
	}
	var out []source.Album
	for _, a := range sn.albums {
		if a.ArtistID == artistID || slices.ContainsFunc(a.Artists, func(r source.ArtistRef) bool { return r.ID == artistID }) {
			out = append(out, a)
		}
	}
	return out, nil
}

// ListsCut implements source.CutLists.
func (s *Source) ListsCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap != nil && s.snap.cut
}

// Search looks in the saved library only.
func (s *Source) Search(ctx context.Context, query string, limit int) (source.SearchResult, error) {
	var res source.SearchResult
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return res, nil
	}
	limit = min(max(limit, 1), maxLibrarySearch)
	sn, err := s.current(ctx, browseMaxAge)
	if err != nil {
		return res, err
	}
	match := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(strings.ToLower(p), q) })
	}
	for _, a := range sn.artists {
		if len(res.Artists) < limit && match(a.Name) {
			res.Artists = append(res.Artists, a)
		}
	}
	for _, a := range sn.albums {
		if len(res.Albums) < limit && match(a.Name, a.Artist) {
			res.Albums = append(res.Albums, a)
		}
	}
	for _, t := range sn.tracks {
		if len(res.Tracks) < limit && match(t.Title, t.Artist, t.Album) {
			res.Tracks = append(res.Tracks, t)
		}
	}
	return res, nil
}

// TrackPage pages the snapshot a walk builds at offset 0, so the pages of one
// walk agree on the order and Total is exact.
func (s *Source) TrackPage(ctx context.Context, q source.TrackQuery) (source.TrackPage, error) {
	age := anyAge
	if q.Offset <= 0 {
		age = walkMaxAge
	}
	sn, err := s.current(ctx, age)
	if err != nil {
		return source.TrackPage{}, err
	}
	list, order := sn.tracks, source.SortNone
	switch q.Sort {
	case source.SortTitle, source.SortAlbum, source.SortYear:
		list, order = sn.sortedBy(q.Sort), q.Sort
	}
	return source.TrackPage{Total: len(list), Tracks: slices.Clone(source.Window(list, q.Offset, q.Limit)), Sort: order, Cut: sn.cut}, nil
}

func (sn *snapshot) sortedBy(key string) []source.Track {
	sn.sortMu.Lock()
	defer sn.sortMu.Unlock()
	if l, ok := sn.sorted[key]; ok {
		return l
	}
	l := slices.Clone(sn.tracks)
	lower := func(s string) string { return strings.ToLower(s) }
	slices.SortStableFunc(l, func(a, b source.Track) int {
		switch key {
		case source.SortTitle:
			return strings.Compare(lower(a.Title), lower(b.Title))
		case source.SortAlbum:
			if c := strings.Compare(lower(a.Album), lower(b.Album)); c != 0 {
				return c
			}
			return a.TrackNo - b.TrackNo
		}
		return a.Year - b.Year
	})
	sn.sorted[key] = l
	return l
}

// CatalogChanged hashes the first page of every list. It sees an added or
// removed item near the top, and a change in the liked music's size, but not
// a removal deep in a long list; a manual rescan reads everything.
func (s *Source) CatalogChanged(ctx context.Context, stamp string) (bool, string, error) {
	h := sha256.New()
	for _, id := range []string{browseSongs, browseLiked, browseSavedAlbums, browseLibraryArtist, browseSubscriptions} {
		n, err := s.client.Post(ctx, "browse", innertube.BrowseBody(id, ""), innertube.AuthRequired)
		if err != nil {
			return false, "", s.fail(err)
		}
		fmt.Fprintf(h, "list %s\n", id)
		rows, _ := shelfRows(n)
		for _, r := range rows {
			fmt.Fprintln(h, rowIdentity(r))
		}
		if id == browseLiked {
			// The header's counts change when a song far down is unliked.
			fmt.Fprintln(h, n.First("musicResponsiveHeaderRenderer").Get("secondSubtitle").Runs())
		}
	}
	next := hex.EncodeToString(h.Sum(nil)[:16])
	return stamp != next, next, nil
}

// rowIdentity names a row by its id, else by its title.
func rowIdentity(row innertube.Node) string {
	r := row.Get("musicResponsiveListItemRenderer")
	if !r.Has() {
		r = row.Get("musicTwoRowItemRenderer")
	}
	for _, v := range []string{
		r.Get("playlistItemData", "videoId").Str(),
		r.Get("navigationEndpoint", "browseEndpoint", "browseId").Str(),
		r.Get("title").Runs(),
		r.Get("flexColumns", 0, "musicResponsiveListItemFlexColumnRenderer", "text").Runs(),
	} {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *Source) CatalogBusy(context.Context) bool { return false }

// Album reads an album's page: the header and its tracks with their numbers.
func (s *Source) Album(ctx context.Context, id string) (source.Album, error) {
	a, err := s.albumPage(ctx, id)
	if err != nil {
		return a, err
	}
	s.mu.Lock()
	if s.snap != nil {
		for _, saved := range s.snap.albums {
			if saved.ID == id && saved.Favorite {
				a.Favorite = true
			}
		}
	}
	s.mu.Unlock()
	return a, nil
}

// CatalogAlbum is any album of the catalog, saved or not. The page is kept for
// a few minutes; callers must not change what they get.
func (s *Source) CatalogAlbum(ctx context.Context, id string) (source.Album, error) {
	a, err := keptPage(s.discovery, albumKeyPrefix+id, func() (source.Album, error) { return s.albumPage(ctx, id) })
	a.Tracks = slices.Clone(a.Tracks)
	return a, err
}

func (s *Source) albumPage(ctx context.Context, id string) (source.Album, error) {
	if !checkBrowseID(id) {
		return source.Album{}, fmt.Errorf("album %q: %w", id, source.ErrNotFound)
	}
	n, err := s.client.Browse(ctx, id, "")
	if err != nil {
		return source.Album{}, s.fail(notFoundErr(err, "album "+id))
	}
	hdr := n.First("musicResponsiveHeaderRenderer")
	if !hdr.Has() {
		hdr = n.First("musicDetailHeaderRenderer")
	}
	name := source.Clean(hdr.Get("title").Runs())
	if name == "" {
		return source.Album{}, fmt.Errorf("album %s: %w", id, source.ErrNotFound)
	}
	artists := innertube.ArtistRuns(hdr.Get("straplineTextOne"))
	if len(artists) == 0 {
		artists = innertube.ArtistRuns(hdr.Get("subtitle"))
	}
	display, firstID := artistLine(artists)
	year := bylineYear(hdr.Get("subtitle"))
	cover := innertube.Thumbnail(hdr.Get("thumbnail"))

	album := source.Album{Library: s.lib.ID, ID: id, Name: name, Artist: display, ArtistID: firstID, Artists: artists, Year: year, CoverID: cover}
	for _, b := range hdr.Get("buttons").Arr() {
		if tb := b.Get("toggleButtonRenderer"); tb.Has() {
			album.Favorite = tb.Get("isToggled").Bool()
			break
		}
	}
	rows, _ := shelfRows(n)
	for i, row := range rows {
		r := row.Get("musicResponsiveListItemRenderer")
		lt, ok := innertube.TrackFromListItem(r)
		if !ok {
			continue
		}
		t := s.fillTrack(lt)
		t.Album, t.AlbumID, t.AlbumArtist, t.Year = name, id, display, year
		if len(t.Artists) == 0 {
			t.Artists, t.Artist, t.ArtistID = artists, display, firstID
		}
		if t.CoverID == "" {
			t.CoverID = cover
		}
		if no, err := strconv.Atoi(strings.TrimSpace(r.Get("index").Runs())); err == nil && no > 0 {
			t.TrackNo = no
		}
		if t.TrackNo == 0 {
			t.TrackNo = i + 1
		}
		album.Tracks = append(album.Tracks, t)
		album.Duration += t.Duration
	}
	album.TrackCount = len(album.Tracks)
	s.remember(album.Tracks)
	return album, nil
}

// bylineYear finds the four digit year in an album's byline.
func bylineYear(subtitle innertube.Node) int {
	for _, r := range subtitle.Get("runs").Arr() {
		text := strings.TrimSpace(r.Get("text").Str())
		if len(text) != 4 {
			continue
		}
		if y, err := strconv.Atoi(text); err == nil && y >= 1900 && y <= 2200 {
			return y
		}
	}
	return 0
}

// Undated implements source.Undated: YouTube Music dates neither likes nor
// what was added to a playlist.
func (s *Source) Undated() {}
