package ytmusic

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	// homePages bounds the continuation pages read after the first home page.
	homePages          = 3
	homeBrowse         = "FEmusic_home"
	exploreBrowse      = "FEmusic_explore"
	exploreNewReleases = "FEmusic_new_releases_albums"
	exploreMoods       = "FEmusic_moods_and_genres"
	exploreCategory    = "FEmusic_moods_and_genres_category"
	mixedForYou        = "FEmusic_mixed_for_you"
	// pageUserChannel is the page type of a channel that isn't an artist's.
	pageUserChannel = "MUSIC_PAGE_TYPE_USER_CHANNEL"

	// mixDiscover is the mix kind of the Discover Mix in its cover URL.
	mixDiscover = 6
	// discoverTracks is what the first page of a mix holds.
	discoverTracks = 100

	// A New from followed artists build reads one page per artist, so it
	// is kept longer and bounded by its own timeout.
	newFromArtists = 300
	// newFromPerArtist is how many releases of one artist come before the
	// other artists' further releases.
	newFromPerArtist = 2
	newFromTTL       = 2 * time.Hour
	// homeShelfStale is how long past its TTL a built shelf is still shown
	// at once while a new build runs.
	homeShelfStale  = 24 * time.Hour
	homeShelfBudget = 5 * time.Minute
)

var _ source.HomeShelves = (*Source)(nil)

// Recommendations reads the home feed: every shelf with items, ids stable
// between calls (the shelf's own browse id, else its title).
func (d *discovery) Recommendations(ctx context.Context) ([]source.Shelf, error) {
	feed, err := d.recommendations(ctx)
	var shelves []source.Shelf
	if err == nil {
		shelves = d.withKinds(feed, true)
	}
	return d.hide.shelves(ctx, shelves), err
}

func (d *discovery) recommendations(ctx context.Context) (homeFeed, error) {
	return refreshable(ctx, d, "home", func() (homeFeed, error) {
		// alongside the feed, so the disk costs it nothing
		d.loadKinds()
		n, err := d.c.Browse(ctx, homeBrowse, "")
		if err != nil {
			return homeFeed{}, err
		}
		b := d.newShelfBuilder()
		b.add(n.First("sectionListRenderer").Get("contents"))
		d.awaitKinds(ctx)
		ref := referenceRead{d: d}
		defer ref.abort()
		ref.need(ctx, b.feed())
		ctx := innertube.AsVisitor(ctx, n)
		for range homePages {
			token := n.First("nextContinuationData").Get("continuation").Str()
			if token == "" {
				break
			}
			if n, err = d.c.Continue(ctx, token); err != nil {
				break
			}
			b.add(n.First("sectionListContinuation").Get("contents"))
			ref.need(ctx, b.feed())
		}
		d.keep(b.tracks)
		ref.finish(ctx, b.feed())
		return b.feed(), nil
	})
}

type shelfBuilder struct {
	d       *discovery
	shelves []source.Shelf
	metas   []shelfMeta
	used    map[string]bool
	tracks  []source.Track
}

func (d *discovery) newShelfBuilder() *shelfBuilder {
	return &shelfBuilder{d: d, shelves: []source.Shelf{}, used: map[string]bool{}}
}

type shelfSection struct {
	title, strapline, browseID, pageType string
	items                                []innertube.Node
}

// readSections reads the headers and items of a section list's shelves.
func readSections(contents innertube.Node) []shelfSection {
	var out []shelfSection
	for _, sec := range contents.Arr() {
		var sh shelfSection
		var title innertube.Node
		switch {
		case sec.Get("musicCarouselShelfRenderer").Has():
			s := sec.Get("musicCarouselShelfRenderer")
			h := s.Get("header", "musicCarouselShelfBasicHeaderRenderer")
			title, sh.strapline, sh.items = h.Get("title"), source.Clean(h.Get("strapline").Runs()), s.Get("contents").Arr()
		case sec.Get("musicShelfRenderer").Has():
			s := sec.Get("musicShelfRenderer")
			title, sh.items = s.Get("title"), s.Get("contents").Arr()
		case sec.Get("gridRenderer").Has():
			s := sec.Get("gridRenderer")
			sh.title, sh.items = source.Clean(s.Get("header", "gridHeaderRenderer", "title").Runs()), s.Get("items").Arr()
		default:
			continue
		}
		if title.Has() {
			browse := title.Get("runs", 0, "navigationEndpoint", "browseEndpoint")
			sh.title, sh.browseID = source.Clean(title.Runs()), browse.Get("browseId").Str()
			sh.pageType = browse.Get("browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str()
		}
		out = append(out, sh)
	}
	return out
}

func itemID(it innertube.Item) string {
	switch it.Kind {
	case innertube.ItemTrack:
		return it.Track.Track.ID
	case innertube.ItemAlbum, innertube.ItemSingle:
		return it.Album.ID
	case innertube.ItemPlaylist:
		return it.Playlist.ID
	case innertube.ItemArtist:
		return it.Artist.ID
	}
	return ""
}

// feed is what has been added so far.
func (b *shelfBuilder) feed() homeFeed { return homeFeed{shelves: b.shelves, metas: b.metas} }

// add reads the shelves of a section list's contents.
func (b *shelfBuilder) add(contents innertube.Node) {
	for _, sec := range readSections(contents) {
		shelf := source.Shelf{Title: sec.title, Strapline: sec.strapline, Items: []source.ShelfItem{}}
		meta := shelfMeta{browseID: sec.browseID, artist: strings.HasPrefix(sec.browseID, "UC") && sec.pageType != pageUserChannel}
		for _, item := range sec.items {
			it, ok := parseShelfItem(item)
			if !ok {
				continue
			}
			meta.items = append(meta.items, itemID(it))
			if si, ok := b.d.shelfItem(it); ok {
				shelf.Items = append(shelf.Items, si)
				if si.Track != nil {
					b.tracks = append(b.tracks, *si.Track)
				}
			}
		}
		if len(shelf.Items) == 0 {
			continue
		}
		shelf.ID = b.id(sec.browseID, shelf.Title)
		b.shelves = append(b.shelves, shelf)
		b.metas = append(b.metas, meta)
	}
}

// id prefers the title's browse id (the same in every language), then the
// title; a repeat gets a number.
func (b *shelfBuilder) id(browseID, title string) string {
	for _, c := range []string{browseID, shelfSlug(title)} {
		if c != "" && len(c) <= 128 && !b.used[c] {
			b.used[c] = true
			return c
		}
	}
	base := shelfSlug(title)
	for i := 2; ; i++ {
		if c := fmt.Sprintf("%s-%d", base, i); !b.used[c] {
			b.used[c] = true
			return c
		}
	}
}

func parseShelfItem(n innertube.Node) (innertube.Item, bool) {
	if r := n.Get("musicTwoRowItemRenderer"); r.Has() {
		if isPodcastRow(r) {
			return innertube.Item{}, false
		}
		return innertube.ItemFromTwoRow(r)
	}
	if r := n.Get("musicResponsiveListItemRenderer"); r.Has() {
		if isPodcastRow(r) {
			return innertube.Item{}, false
		}
		return innertube.ItemFromListRow(r)
	}
	return innertube.Item{}, false
}

// shelfItem converts a parsed item; an item without a valid id is dropped.
func (d *discovery) shelfItem(it innertube.Item) (source.ShelfItem, bool) {
	switch it.Kind {
	case innertube.ItemTrack:
		t := d.track(it.Track)
		if !d.validTrack(t, it.Track.Greyed) {
			return source.ShelfItem{}, false
		}
		return source.ShelfItem{Type: "track", Track: &t}, true
	case innertube.ItemAlbum, innertube.ItemSingle:
		a := d.album(it.Album)
		if !catalogID(a.ID) || a.Name == "" {
			return source.ShelfItem{}, false
		}
		return source.ShelfItem{Type: "album", Album: &a}, true
	case innertube.ItemPlaylist:
		p := d.playlist(it.Playlist)
		if !catalogID(p.ID) || p.Name == "" {
			return source.ShelfItem{}, false
		}
		return source.ShelfItem{Type: "playlist", Playlist: &p}, true
	case innertube.ItemArtist:
		a := d.artist(it.Artist)
		if !catalogID(a.ID) || a.Name == "" {
			return source.ShelfItem{}, false
		}
		return source.ShelfItem{Type: "artist", Artist: &a}, true
	}
	return source.ShelfItem{}, false
}

// exploreFlight is a read of the explore page that later callers join.
type exploreFlight struct {
	done chan struct{}
	anew bool
	page source.ExplorePage
	err  error
}

// Explore reads the account's explore page and the mood and genre grids
// together. A part that fails comes back empty; the call fails only when
// both do. Concurrent calls share one read, so the page and its trending
// shelf don't read the English reference twice.
func (d *discovery) Explore(ctx context.Context) (source.ExplorePage, error) {
	page, err := d.explorePage(ctx)
	if d.hide.on(ctx) {
		page.Charts = d.hide.shelves(ctx, page.Charts)
		page.NewReleases = d.hide.albums(page.NewReleases)
	}
	return page, err
}

func (d *discovery) explorePage(ctx context.Context) (source.ExplorePage, error) {
	wants := source.IsRefresh(ctx)
	for {
		d.mu.Lock()
		f := d.exploring
		anew := false
		if f == nil || !wants {
			anew = wants && d.claimLocked("explore")
			if e, ok := d.cache["explore"]; !anew && ok && d.now().Sub(e.at) < discoveryTTL {
				if v, isPage := e.val.(source.ExplorePage); isPage {
					d.mu.Unlock()
					return v, nil
				}
			}
		}
		if f != nil {
			d.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return source.ExplorePage{}, ctx.Err()
			}
			// The reader gave up because its own caller did, or read from
			// before the refresh.
			if wants && !f.anew || errors.Is(f.err, context.Canceled) && ctx.Err() == nil {
				continue
			}
			return f.page, f.err
		}
		f = &exploreFlight{done: make(chan struct{}), anew: anew}
		d.exploring = f
		d.mu.Unlock()
		return d.runExplore(ctx, f)
	}
}

// runExplore reads for a flight and always ends it, so a panic leaves no
// caller waiting.
func (d *discovery) runExplore(ctx context.Context, f *exploreFlight) (source.ExplorePage, error) {
	defer func() {
		d.mu.Lock()
		d.exploring = nil
		d.mu.Unlock()
		close(f.done)
	}()
	f.page, f.err = d.readExplore(ctx)
	return f.page, f.err
}

func (d *discovery) readExplore(ctx context.Context) (source.ExplorePage, error) {
	var explore, moods innertube.Node
	var ref *categoryReference
	var errs [2]error
	var wg sync.WaitGroup
	for i, job := range []struct {
		id  string
		dst *innertube.Node
	}{{exploreBrowse, &explore}, {exploreMoods, &moods}} {
		wg.Go(func() {
			*job.dst, errs[i] = d.c.Browse(ctx, job.id, "")
		})
	}
	wg.Go(func() { ref = d.categoryReference(ctx) })
	wg.Wait()
	// Half a page would take the place of the whole one a refresh started from.
	if errs[0] != nil && (errs[1] != nil || source.IsRefresh(ctx)) {
		return source.ExplorePage{}, errs[0]
	}
	page := source.ExplorePage{Charts: []source.Shelf{}, NewReleases: []source.Album{}, Moods: []source.Category{}, Genres: []source.Category{}}
	if errs[0] == nil {
		b := d.newShelfBuilder()
		b.add(explore.First("sectionListRenderer").Get("contents"))
		page.NewReleases, page.Charts = exploreShelves(d.withKinds(b.feed(), false))
		d.keep(b.tracks)
	}
	resolved := false
	if errs[1] == nil {
		page.Moods, page.Genres, resolved = exploreCategories(moods, ref)
	}
	if errs[0] == nil && errs[1] == nil && resolved {
		d.store("explore", page)
	}
	return page, nil
}

// exploreShelves splits the explore page's shelves into its new albums and
// the chart shelves. A shelf of only artists is left out: the charts' top
// artists come without counts.
func exploreShelves(shelves []source.Shelf) (releases []source.Album, charts []source.Shelf) {
	releases, charts = []source.Album{}, []source.Shelf{}
	seen := map[string]bool{}
	for _, sh := range shelves {
		if sh.ID != exploreNewReleases {
			if !slices.ContainsFunc(sh.Items, func(it source.ShelfItem) bool { return it.Type != "artist" }) {
				continue
			}
			charts = append(charts, sh)
			continue
		}
		for _, it := range sh.Items {
			if it.Album != nil && !seen[it.Album.ID] {
				seen[it.Album.ID] = true
				releases = append(releases, *it.Album)
			}
		}
	}
	return releases, charts
}

// categoryReference holds the ids of the moods and of the genres, read from
// the English moods page.
type categoryReference struct{ moods, genres map[string]bool }

// categoryReference reads the ids once per discovery: they don't change, and
// the grid titles of the signed page are translated while the ids are not.
// Nil when the page can't be read or lacks a grid; the failure is logged.
func (d *discovery) categoryReference(ctx context.Context) *categoryReference {
	d.mu.Lock()
	ref := d.catRef
	d.mu.Unlock()
	if ref != nil {
		return ref
	}
	n, err := d.c.BrowseAnonEnglish(ctx, exploreMoods, "")
	if err != nil {
		log.Warnf("youtube music: couldn't read the English moods page: %v", err)
		return nil
	}
	if ref = referenceFromTitles(n); ref == nil {
		log.Warnf("youtube music: the English moods page has no moods and genres grids")
		return nil
	}
	d.mu.Lock()
	d.catRef = ref
	d.mu.Unlock()
	return ref
}

// referenceFromTitles takes the ids of the grids titled "Moods..." and
// "Genres"; nil unless both exist.
func referenceFromTitles(n innertube.Node) *categoryReference {
	ref := &categoryReference{moods: map[string]bool{}, genres: map[string]bool{}}
	for _, g := range categoryGrids(n) {
		title := strings.ToLower(g.title)
		switch {
		case strings.Contains(title, "mood"):
			addIDs(ref.moods, g.items)
		case strings.Contains(title, "genre"):
			addIDs(ref.genres, g.items)
		}
	}
	if len(ref.moods) == 0 || len(ref.genres) == 0 {
		return nil
	}
	return ref
}

// exploreCategories tells the moods grid from the genres grid by which
// reference ids each holds, a grid counting for a kind by its ids of that kind
// minus the ones of the other. The signed page may carry more than two grids,
// one of them a mix, so it takes the two different grids that match best.
// resolved is false when it had to guess (no reference, or no id matched):
// the first grids that are left then are moods and genres, in that order.
// Without a reference the page's own titles are tried first.
func exploreCategories(n innertube.Node, ref *categoryReference) (moods, genres []source.Category, resolved bool) {
	grids := categoryGrids(n)
	if ref == nil {
		ref = referenceFromTitles(n)
	} else {
		resolved = true
	}
	moodAt, genreAt := -1, -1
	if ref != nil {
		score := func(g categoryGrid, ids map[string]bool) int {
			hits := 0
			for _, c := range g.items {
				if ids[c.ID] {
					hits++
				}
			}
			return hits
		}
		most := 0
		for i, m := range grids {
			for j, g := range grids {
				if i == j {
					continue
				}
				sm := score(m, ref.moods) - score(m, ref.genres)
				sg := score(g, ref.genres) - score(g, ref.moods)
				if sm > 0 && sg > 0 && sm+sg > most {
					most, moodAt, genreAt = sm+sg, i, j
				}
			}
		}
	}
	if moodAt < 0 || genreAt < 0 {
		resolved = false
		moodAt, genreAt = firstTwoOf(len(grids))
	}
	moods, genres = []source.Category{}, []source.Category{}
	if moodAt >= 0 {
		moods = grids[moodAt].items
	}
	if genreAt >= 0 {
		genres = grids[genreAt].items
	}
	return moods, genres, resolved
}

// firstTwoOf is the positions of the first two of n grids, -1 for a missing one.
func firstTwoOf(n int) (int, int) {
	switch n {
	case 0:
		return -1, -1
	case 1:
		return 0, -1
	}
	return 0, 1
}

type categoryGrid struct {
	title string
	items []source.Category
}

func addIDs(set map[string]bool, items []source.Category) {
	for _, c := range items {
		set[c.ID] = true
	}
}

// categoryGrids reads every grid of the moods-and-genres page.
func categoryGrids(n innertube.Node) []categoryGrid {
	var grids []categoryGrid
	for _, sec := range n.First("sectionListRenderer").Get("contents").Arr() {
		g := sec.Get("gridRenderer")
		if !g.Has() {
			continue
		}
		grid := categoryGrid{title: source.Clean(g.Get("header", "gridHeaderRenderer", "title").Runs())}
		for _, it := range g.Get("items").Arr() {
			b := it.Get("musicNavigationButtonRenderer")
			params := b.Get("clickCommand", "browseEndpoint", "params").Str()
			name := source.Clean(b.Get("buttonText").Runs())
			if name == "" || !browseParamsPattern.MatchString(params) {
				continue
			}
			grid.items = append(grid.items, source.Category{ID: params, Name: name, Color: stripeColor(b.Get("solid", "leftStripeColor"))})
		}
		grids = append(grids, grid)
	}
	return grids
}

// stripeColor turns an ARGB number into #rrggbb; empty when absent.
func stripeColor(n innertube.Node) string {
	if !n.Has() {
		return ""
	}
	v := n.Int()
	if v <= 0 {
		return ""
	}
	return fmt.Sprintf("#%06x", v&0xffffff)
}

// ExploreCategory reads one mood or genre page; id is a Category id.
func (d *discovery) ExploreCategory(ctx context.Context, id string) ([]source.Shelf, error) {
	shelves, err := d.categoryShelves(ctx, id)
	return d.hide.shelves(ctx, shelves), err
}

func (d *discovery) categoryShelves(ctx context.Context, id string) ([]source.Shelf, error) {
	if !browseParamsPattern.MatchString(id) {
		return nil, errors.New("invalid category id")
	}
	return cachedLoad(d, "category|"+id, func() ([]source.Shelf, error) {
		n, err := d.c.Browse(ctx, exploreCategory, id)
		if err != nil {
			return nil, err
		}
		b := d.newShelfBuilder()
		b.add(n.First("sectionListRenderer").Get("contents"))
		d.keep(b.tracks)
		return d.withKinds(b.feed(), false), nil
	})
}

// HomeShelf builds one of the account's Home shelves. Concurrent calls for
// a shelf share one build, which a cancelled caller doesn't stop.
func (s *Source) HomeShelf(ctx context.Context, id string) (source.Shelf, error) {
	ttl := discoveryTTL
	var build func(context.Context) (source.Shelf, error)
	switch id {
	case source.ShelfMixes:
		build = s.mixesShelf
	case source.ShelfDiscover:
		build = s.discoverShelf
	case source.ShelfNewReleases:
		build, ttl = s.newReleasesShelf, newFromTTL
	case source.ShelfNewFromArtists:
		build, ttl = s.newFromArtistsShelf, newFromTTL
	case source.ShelfTrending:
		build = s.trendingShelf
	default:
		return source.Shelf{}, errors.New("unknown home shelf")
	}
	built := build
	build = func(ctx context.Context) (source.Shelf, error) {
		shelf, err := built(ctx)
		if err == nil {
			s.hide.prefetch(shelf)
		}
		return shelf, err
	}
	// The built shelves and the pages they are built from are counted apart.
	shelf, err := s.home.get(ctx, id, ttl, s.now, func() bool { return s.claim("shelf|" + id) }, build)
	if source.IsSeeAll(ctx) {
		return s.hide.page(ctx, shelf), s.fail(err)
	}
	return s.hide.shelf(ctx, shelf), s.fail(err)
}

// Explore reads the account's explore page; a dead session asks for sign-in.
func (s *Source) Explore(ctx context.Context) (source.ExplorePage, error) {
	page, err := s.discovery.Explore(ctx)
	return page, s.fail(err)
}

// homeShelves holds the Home shelves built last and the builds running.
type homeShelves struct {
	work    *lifecycle.Group
	mu      sync.Mutex
	built   map[string]builtShelf
	flights map[string]*shelfFlight
}

type builtShelf struct {
	shelf source.Shelf
	at    time.Time
}

type shelfFlight struct {
	done  chan struct{}
	anew  bool
	shelf source.Shelf
	err   error
}

// get returns the shelf built within ttl, else joins or starts its build. A
// shelf past its ttl but within homeShelfStale is returned at once while the
// build refreshes it, so Home never waits for a shelf it has shown before.
// The build keeps the first caller's context values but not its
// cancellation, bounded by homeShelfBudget. For a refresh the kept shelf
// doesn't count when claim says so, and a build from before it is waited out.
func (h *homeShelves) get(ctx context.Context, id string, ttl time.Duration, now func() time.Time, claim func() bool, build func(context.Context) (source.Shelf, error)) (source.Shelf, error) {
	if err := ctx.Err(); err != nil {
		return source.Shelf{}, err
	}
	wants := source.IsRefresh(ctx)
	h.mu.Lock()
	f := h.flights[id]
	for wants && f != nil && !f.anew {
		h.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return source.Shelf{}, ctx.Err()
		}
		h.mu.Lock()
		f = h.flights[id]
	}
	b, built := h.built[id]
	age := now().Sub(b.at)
	anew := wants && (f != nil || claim())
	if built && age < ttl && !anew {
		h.mu.Unlock()
		return b.shelf, nil
	}
	if f == nil {
		f = &shelfFlight{done: make(chan struct{}), anew: anew}
		if h.flights == nil {
			h.flights, h.built = map[string]*shelfFlight{}, map[string]builtShelf{}
		}
		h.flights[id] = f
		if !h.work.Go(func() { h.run(ctx, id, f, now, build) }) {
			delete(h.flights, id)
			f.err = errClosed
			close(f.done)
		}
	}
	if built && age < homeShelfStale && !anew {
		h.mu.Unlock()
		return b.shelf, nil
	}
	h.mu.Unlock()
	select {
	case <-f.done:
		return f.shelf, f.err
	case <-ctx.Done():
		return source.Shelf{}, ctx.Err()
	}
}

func (h *homeShelves) run(ctx context.Context, id string, f *shelfFlight, now func() time.Time, build func(context.Context) (source.Shelf, error)) {
	ctx, done := h.work.Detach(ctx)
	defer done()
	ctx, cancel := context.WithTimeout(ctx, homeShelfBudget)
	defer cancel()
	shelf, err := build(ctx)
	h.mu.Lock()
	if err == nil {
		h.built[id] = builtShelf{shelf: shelf, at: now()}
	}
	delete(h.flights, id)
	f.shelf, f.err = shelf, err
	h.mu.Unlock()
	close(f.done)
}

// expire makes the next request rebuild a shelf behind the one kept.
func (h *homeShelves) expire(id string, ttl time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[id]; ok {
		b.at = b.at.Add(-ttl)
		h.built[id] = b
	}
}

// mixCard is a playlist card of the Mixed for you page and its mix kind.
type mixCard struct {
	item source.ShelfItem
	kind int
}

// mixes reads the Mixed for you page: its title and every mix but Liked
// Music, in page order.
func (s *Source) mixes(ctx context.Context) (string, []mixCard, error) {
	page, err := refreshable(ctx, s.discovery, "mixes-page", func() (mixesPage, error) { return s.readMixes(ctx) })
	return page.title, page.cards, err
}

// mixesPage is the Mixed for you page as read.
type mixesPage struct {
	title string
	cards []mixCard
}

func (s *Source) readMixes(ctx context.Context) (mixesPage, error) {
	n, err := s.client.Browse(ctx, mixedForYou, "")
	if err != nil {
		return mixesPage{}, err
	}
	return s.parseMixes(n), nil
}

func (s *Source) parseMixes(n innertube.Node) mixesPage {
	var cards []mixCard
	for _, r := range n.First("gridRenderer").Get("items").Arr() {
		r = r.Get("musicTwoRowItemRenderer")
		it, ok := innertube.ItemFromTwoRow(r)
		if !ok || it.Kind != innertube.ItemPlaylist || it.Playlist.ID == idLikedMusic {
			continue
		}
		si, ok := s.shelfItem(it)
		if !ok {
			continue
		}
		card := mixCard{item: si}
		for _, th := range r.Get("thumbnailRenderer").First("thumbnails").Arr() {
			if card.kind = mixKind(th.Get("url").Str()); card.kind != 0 {
				break
			}
		}
		cards = append(cards, card)
	}
	return mixesPage{title: source.Clean(n.Get("header", "musicHeaderRenderer", "title").Runs()), cards: cards}
}

func (s *Source) mixesShelf(ctx context.Context) (source.Shelf, error) {
	title, cards, err := s.mixes(ctx)
	if err != nil {
		return source.Shelf{}, err
	}
	shelf := source.Shelf{ID: source.ShelfMixes, Title: title, Items: []source.ShelfItem{}}
	for _, c := range cards {
		shelf.Items = append(shelf.Items, c.item)
	}
	return shelf, nil
}

// discoverShelf is the first page of the Discover Mix, found by its cover's
// mix kind: its id and title say nothing that holds in every language.
func (s *Source) discoverShelf(ctx context.Context) (source.Shelf, error) {
	_, cards, err := s.mixes(ctx)
	if err != nil {
		return source.Shelf{}, err
	}
	shelf := source.Shelf{ID: source.ShelfDiscover, Items: []source.ShelfItem{}}
	i := slices.IndexFunc(cards, func(c mixCard) bool { return c.kind == mixDiscover })
	if i < 0 {
		return shelf, nil
	}
	mix := cards[i].item.Playlist
	shelf.Title = mix.Name
	n, err := s.client.Browse(ctx, "VL"+mix.ID, "")
	if err != nil {
		return source.Shelf{}, err
	}
	rows, next := shelfRows(n)
	tracks, full := s.mixTracks(rows, discoverTracks)
	shelf.Items = trackItems(tracks)
	// a cut page would make its token skip the rows after the cut
	if !full && validCursor(next) {
		shelf.Cursor = next
	}
	s.keep(tracks)
	return shelf, nil
}

// mixTracks reads up to limit valid songs of a mix's rows; full is true
// when limit cut the rows short.
func (s *Source) mixTracks(rows []innertube.Node, limit int) (tracks []source.Track, full bool) {
	for _, row := range rows {
		lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer"))
		if !ok || isPodcastRow(row) {
			continue
		}
		t := s.track(lt)
		if !s.validTrack(t, lt.Greyed) {
			continue
		}
		if len(tracks) == limit {
			return tracks, true
		}
		tracks = append(tracks, t)
	}
	return tracks, false
}

func trackItems(tracks []source.Track) []source.ShelfItem {
	items := make([]source.ShelfItem, len(tracks))
	for i := range tracks {
		items[i] = source.ShelfItem{Type: "track", Track: &tracks[i]}
	}
	return items
}

var _ source.HomeShelfPager = (*Source)(nil)

// HomeShelfPage reads the next page of the Discover Mix; the other shelves
// come whole. The page is read live, never kept.
func (s *Source) HomeShelfPage(ctx context.Context, id, cursor string) (source.Shelf, error) {
	if id != source.ShelfDiscover {
		return source.Shelf{}, errors.New("home shelf has no more pages")
	}
	if !validCursor(cursor) {
		return source.Shelf{}, errors.New("invalid cursor")
	}
	n, err := s.client.Continue(ctx, cursor)
	if err != nil {
		return source.Shelf{}, s.fail(err)
	}
	rows, next := shelfRows(n)
	tracks, _ := s.mixTracks(rows, len(rows))
	s.keep(tracks)
	shelf := source.Shelf{ID: id, Items: trackItems(tracks)}
	if next != cursor && validCursor(next) {
		shelf.Cursor = next
	}
	return s.hide.page(ctx, shelf), nil
}

// newReleasesShelf lists the albums and singles of YouTube Music's new
// releases page, newest first, with their artists.
func (s *Source) newReleasesShelf(ctx context.Context) (source.Shelf, error) {
	n, err := s.client.Browse(ctx, exploreNewReleases, "")
	if err != nil {
		return source.Shelf{}, s.fail(err)
	}
	b := s.newShelfBuilder()
	b.add(n.First("sectionListRenderer").Get("contents"))
	shelf := source.Shelf{ID: source.ShelfNewReleases, Items: []source.ShelfItem{}}
	seen := map[string]bool{}
	for _, sh := range b.shelves {
		for _, it := range sh.Items {
			if it.Type != "album" || it.Album == nil || seen[it.Album.ID] {
				continue
			}
			seen[it.Album.ID] = true
			shelf.Items = append(shelf.Items, it)
		}
	}
	return shelf, nil
}

// trendingShelf is the first explore chart that holds only songs, which
// is Trending; a page without one gives an empty shelf.
func (s *Source) trendingShelf(ctx context.Context) (source.Shelf, error) {
	page, err := s.explorePage(ctx)
	if err != nil {
		return source.Shelf{}, s.fail(err)
	}
	shelf := source.Shelf{ID: source.ShelfTrending, Items: []source.ShelfItem{}}
	for _, chart := range page.Charts {
		if slices.ContainsFunc(chart.Items, func(it source.ShelfItem) bool { return it.Type != "track" }) {
			continue
		}
		shelf.Title, shelf.Items = chart.Title, chart.Items
		break
	}
	return shelf, nil
}

// newFromArtistsShelf lists the releases of this year, and of last year
// through April, on the pages of every followed artist. YouTube Music gives
// a release year only, so later in the year last year's would be up to two
// years old. A page is read only for an artist never checked; with the
// background checks off, old ones are read again behind the shelf. An artist releasing an album often has its
// songs out as singles too, so each artist leads with at most
// newFromPerArtist releases, artists taking turns within a year, what showed
// up last first; the rest fills the shelf after them.
func (s *Source) newFromArtistsShelf(ctx context.Context) (source.Shelf, error) {
	stored := s.storedFollowed(ctx)
	artists := stored
	if stored == nil {
		var err error
		if artists, err = s.readFollowed(ctx); err != nil {
			return source.Shelf{}, err
		}
	}
	checks := s.releaseChecks(ctx)
	var staleAfter time.Duration
	if s.releases != nil {
		staleAfter = s.releases.StaleAfter()
	}
	now := s.now()
	year := now.Year()
	lastYearCounts := now.Month() <= time.April
	var releases []newRelease
	var stale []string
	seen := map[string]bool{}
	failed := 0
	var lastErr error
	for i, id := range artists {
		check, checked := checks[id]
		switch {
		case !checked:
			albums, err := s.ListedReleases(ctx, id)
			if err != nil {
				failed, lastErr = failed+1, err
				continue
			}
			s.noteReleases(ctx, id, albums)
			check.Albums = albums
		case staleAfter > 0 && now.Sub(time.Unix(check.At, 0)) >= staleAfter:
			stale = append(stale, id)
		}
		var own []newRelease
		for _, al := range check.Albums {
			r := newRelease{album: al, artist: i, year: al.Year, seen: check.New[al.ID]}
			if r.year == 0 && r.seen > 0 {
				r.year = time.Unix(r.seen, 0).Year()
			}
			if (r.year == year || r.year == year-1 && lastYearCounts) && !seen[al.ID] {
				seen[al.ID] = true
				own = append(own, r)
			}
		}
		// The page lists albums before singles, so a new album leads its year.
		slices.SortStableFunc(own, func(x, y newRelease) int {
			return cmp.Or(cmp.Compare(y.year, x.year), cmp.Compare(y.seen, x.seen))
		})
		for rank := range own {
			own[rank].rank = rank
		}
		releases = append(releases, own...)
	}
	// A build cut short by its budget must not be kept as the whole list.
	if err := ctx.Err(); err != nil {
		return source.Shelf{}, err
	}
	if len(artists) > 0 && failed == len(artists) {
		return source.Shelf{}, fmt.Errorf("couldn't read the followed artists' pages: %w", lastErr)
	}
	s.refreshReleases(stale, stored)
	slices.SortStableFunc(releases, func(a, b newRelease) int {
		return cmp.Or(
			cmp.Compare(a.rank/newFromPerArtist, b.rank/newFromPerArtist),
			cmp.Compare(b.year, a.year),
			cmp.Compare(b.seen, a.seen),
			cmp.Compare(a.rank, b.rank),
			cmp.Compare(a.artist, b.artist),
		)
	})
	shelf := source.Shelf{ID: source.ShelfNewFromArtists, Items: []source.ShelfItem{}}
	for i := range releases[:min(len(releases), newFromArtists)] {
		shelf.Items = append(shelf.Items, source.ShelfItem{Type: "album", Album: &releases[i].album})
	}
	return shelf, nil
}

// newRelease is a recent release, its artist's place among the followed
// artists, its place among that artist's recent releases, newest first, and
// when it showed up if that was after the artist's first check.
type newRelease struct {
	album        source.Album
	artist, rank int
	year         int
	seen         int64
}

// mixKind reads the mix kind from a mixart cover URL: field 6, sub-field 1
// of the protobuf in its r parameter. 0 when the URL carries none.
func mixKind(cover string) int {
	u, err := url.Parse(cover)
	if err != nil || !strings.HasSuffix(u.Path, "/mixart") {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(u.Query().Get("r"), "="))
	if err != nil {
		return 0
	}
	_, inner, ok := protoField(raw, 6)
	if !ok {
		return 0
	}
	kind, _, ok := protoField(inner, 1)
	if !ok || kind > math.MaxInt32 {
		return 0
	}
	return int(kind)
}

// protoField finds the first field num of a protobuf message: its value
// when it is a varint, its bytes when it is length-delimited. Malformed
// input reports false.
func protoField(b []byte, num uint64) (uint64, []byte, bool) {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return 0, nil, false
		}
		b = b[n:]
		var skip uint64
		switch key & 7 {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return 0, nil, false
			}
			if key>>3 == num {
				return v, nil, true
			}
			b = b[n:]
			continue
		case 1:
			skip = 8
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) {
				return 0, nil, false
			}
			if key>>3 == num {
				return 0, b[n : n+int(l)], true
			}
			b = b[n:]
			skip = l
		case 5:
			skip = 4
		default:
			return 0, nil, false
		}
		if skip > uint64(len(b)) {
			return 0, nil, false
		}
		b = b[skip:]
	}
	return 0, nil, false
}
