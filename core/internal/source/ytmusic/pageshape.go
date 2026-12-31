package ytmusic

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	// shapeItemCap is how many items of one section are described.
	shapeItemCap = 30
	// shapeSectionCap is how many sections of a page are described.
	shapeSectionCap = 60
	// shapeMaxBytes bounds the whole report.
	shapeMaxBytes = 48 << 10
	// shapeDepth bounds the walk; real pages nest under 30 levels.
	shapeDepth = 40
)

var (
	_ source.PageShaper = (*Source)(nil)

	schemaName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	enumName   = regexp.MustCompile(`^([A-Z][A-Z0-9_]{0,79}|[a-z]{2,3}([-_][A-Za-z0-9]{2,8})?|[01])$`)
	idChars    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

	// shapeSkip are the subtrees that hold no sections of a page.
	shapeSkip = map[string]bool{
		"responseContext": true, "frameworkUpdates": true, "menu": true, "overlay": true,
		"topbar": true, "microformat": true, "thumbnailOverlay": true, "trackingParams": true,
	}
	shapeRowFields = []string{"contents", "items", "continuationItems"}
)

// pageSpec is one page the diagnostic can read: the request the app makes
// for it and how the app's parser reads the reply.
type pageSpec struct {
	browseID string
	auth     innertube.Auth
	parse    func(s *Source, n innertube.Node) []string
}

var pageSpecs = map[string]pageSpec{
	"songs":         {browseSongs, innertube.AuthRequired, (*Source).parseTrackList},
	"liked":         {browseLiked, innertube.AuthRequired, (*Source).parseLiked},
	"albums":        {browseSavedAlbums, innertube.AuthRequired, (*Source).parseAlbumList},
	"artists":       {browseLibraryArtist, innertube.AuthRequired, (*Source).parseArtistList},
	"subscriptions": {browseSubscriptions, innertube.AuthRequired, (*Source).parseSubscriptions},
	"mixes":         {mixedForYou, innertube.AuthOptional, (*Source).parseMixesPage},
	"home":          {homeBrowse, innertube.AuthOptional, (*Source).parseHomePage},
	"explore":       {exploreBrowse, innertube.AuthOptional, (*Source).parseHomePage},
	"moods":         {exploreMoods, innertube.AuthOptional, (*Source).parseMoodsPage},
}

// PageShape reads one page with the request the app makes for it and
// describes its structure: renderer and endpoint names, counts, id prefixes
// and what the app's parser takes from it. No title, name, URL, full id or
// other text of the reply is in the report.
func (s *Source) PageShape(ctx context.Context, page string) (string, error) {
	spec, ok := pageSpecs[page]
	if !ok {
		names := make([]string, 0, len(pageSpecs))
		for k := range pageSpecs {
			names = append(names, k)
		}
		slices.Sort(names)
		return "", fmt.Errorf("unknown page %q: use %s", page, strings.Join(names, ", "))
	}
	n, err := s.client.Post(ctx, "browse", innertube.BrowseBody(spec.browseID, ""), spec.auth)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "page: %s (%s)\n", page, spec.browseID)
	fmt.Fprintf(&b, "signed: %s\n", yesNo(s.client.SignedIn()))
	fmt.Fprintf(&b, "logged_in: %s\n", enum(innertube.LoggedIn(n)))
	fmt.Fprintf(&b, "hl: %s  auth_user: %s  brand_page: %s\n", enum(s.client.Lang()), s.client.AuthUser(), yesNo(s.client.ActsAsPage()))
	b.WriteString(renderShape(n))
	for _, l := range spec.parse(s, n) {
		b.WriteString(l + "\n")
	}
	return b.String(), nil
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// schema is a key of the page when it looks like a schema name, else "?".
func schema(k string) string {
	if schemaName.MatchString(k) {
		return k
	}
	return "?"
}

// enum is a constant such as a page type or a language tag, else "?".
func enum(v string) string {
	if enumName.MatchString(v) || v == "absent" {
		return v
	}
	return "?"
}

func schemaKeys(n innertube.Node) string {
	keys := n.Keys()
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = schema(k)
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, ", ")
}

// idPrefix is the first six characters of an id, or "-" without one.
func idPrefix(id string) string {
	switch {
	case id == "":
		return "-"
	case !idChars.MatchString(id):
		return "?"
	}
	return id[:min(6, len(id))]
}

type shaper struct {
	b        strings.Builder
	sections int
	cut      bool
}

func (s *shaper) line(format string, args ...any) {
	if s.cut {
		return
	}
	l := fmt.Sprintf(format, args...) + "\n"
	if s.b.Len()+len(l) > shapeMaxBytes {
		s.cut = true
		s.b.WriteString("... report cut at the size limit\n")
		return
	}
	s.b.WriteString(l)
}

// renderShape describes the sections of a reply and their items.
func renderShape(n innertube.Node) string {
	var s shaper
	s.line("top-level keys: %s", schemaKeys(n))
	s.line("page continuation: %s", yesNo(n.First("nextContinuationData").Has() || n.First("continuationCommand").Has()))
	s.walk(n, "", 0)
	return s.b.String()
}

func (s *shaper) walk(n innertube.Node, path string, depth int) {
	if depth > shapeDepth {
		return
	}
	for i, e := range n.Arr() {
		s.walk(e, fmt.Sprintf("%s[%d]", path, i), depth+1)
	}
	for _, k := range n.Keys() {
		if shapeSkip[k] {
			continue
		}
		child, p := n.Get(k), path+"/"+schema(k)
		if rows, ok := sectionRows(child); ok {
			s.section(child, strings.TrimPrefix(p, "/"), rows)
			if !isList(rows) {
				continue
			}
		}
		s.walk(child, p, depth+1)
	}
}

// sectionRows are the elements of a map that lists renderers, or an empty list.
func sectionRows(n innertube.Node) ([]innertube.Node, bool) {
	for _, f := range shapeRowFields {
		rows := n.Get(f).Arr()
		if rows == nil {
			continue
		}
		if len(rows) == 0 || slices.ContainsFunc(rows, func(r innertube.Node) bool { return wrapperKey(r) != "" }) {
			return rows, true
		}
	}
	return nil, false
}

// wrapperKey is the renderer an element wraps, "" for an element without one.
func wrapperKey(el innertube.Node) string {
	keys := el.Keys()
	if i := slices.IndexFunc(keys, func(k string) bool { return strings.HasSuffix(k, "Renderer") }); i >= 0 {
		return keys[i]
	}
	return ""
}

// isContainer says a renderer holds sections, not items.
func isContainer(k string) bool {
	return strings.HasSuffix(k, "ShelfRenderer") || k == "gridRenderer" || k == "itemSectionRenderer" || k == "sectionListRenderer"
}

// isList says the rows are sections, not items.
func isList(rows []innertube.Node) bool {
	found := false
	for _, r := range rows {
		k := wrapperKey(r)
		switch {
		case k == "continuationItemRenderer":
		case isContainer(k):
			found = true
		default:
			return false
		}
	}
	return found
}

func (s *shaper) section(c innertube.Node, path string, rows []innertube.Node) {
	s.sections++
	if s.sections > shapeSectionCap {
		if s.sections == shapeSectionCap+1 {
			s.line("... more sections not described")
		}
		return
	}
	var items []innertube.Node
	var tokens []string
	for _, r := range rows {
		if wrapperKey(r) == "continuationItemRenderer" {
			tokens = append(tokens, "continuationItemRenderer")
			continue
		}
		items = append(items, r)
	}
	for _, k := range c.Get("continuations", 0).Keys() {
		tokens = append(tokens, schema(k))
	}
	cont := "no"
	if len(tokens) > 0 {
		cont = "yes(" + strings.Join(tokens, ",") + ")"
	}
	header := "-"
	if h := c.Get("header"); len(h.Keys()) > 0 {
		header = schemaKeys(h)
	}
	if isList(rows) {
		counts := map[string]int{}
		for _, r := range items {
			counts[schema(wrapperKey(r))]++
		}
		parts := make([]string, 0, len(counts))
		for _, k := range slices.Sorted(maps.Keys(counts)) {
			parts = append(parts, k+" x"+strconv.Itoa(counts[k]))
		}
		s.line("LIST %s sections=%d [%s] continuation=%s", path, len(items), strings.Join(parts, ", "), cont)
		return
	}
	s.line("SECTION %s header=%s items=%d continuation=%s", path, header, len(items), cont)
	for i, it := range items {
		if i == shapeItemCap {
			s.line("  ... %d more items", len(items)-shapeItemCap)
			break
		}
		s.item(i, it)
	}
}

// endpoints lists the kinds of a navigation endpoint, each with the id
// prefix it carries.
func endpoints(nav innertube.Node) string {
	var out []string
	for _, k := range nav.Keys() {
		if k == "clickTrackingParams" {
			continue
		}
		v := nav.Get(k)
		id := firstString(v.Get("playlistId").Str(), v.Get("browseId").Str(), v.Get("videoId").Str())
		if id == "" {
			out = append(out, schema(k))
			continue
		}
		out = append(out, schema(k)+"{id="+idPrefix(id)+"}")
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, "+")
}

func firstString(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *shaper) item(i int, el innertube.Node) {
	wrap := wrapperKey(el)
	if wrap == "" {
		s.line("  [%d] keys=%s", i, schemaKeys(el))
		return
	}
	r := el.Get(wrap)
	nav := r.Get("navigationEndpoint")
	titleNav := firstNode(
		r.Get("title", "runs", 0, "navigationEndpoint"),
		r.Get("flexColumns", 0, "musicResponsiveListItemFlexColumnRenderer", "text", "runs", 0, "navigationEndpoint"),
	)
	play := r.First("playNavigationEndpoint")

	var page, video, playlist, id string
	for _, ep := range []innertube.Node{nav, titleNav, play} {
		for _, k := range ep.Keys() {
			v := ep.Get(k)
			if page == "" {
				page = v.Get("browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str()
			}
			video = firstString(video, v.Get("videoId").Str())
			playlist = firstString(playlist, v.Get("playlistId").Str())
			id = firstString(id, v.Get("playlistId").Str(), v.Get("browseId").Str(), v.Get("videoId").Str())
		}
	}
	video = firstString(video, r.Get("playlistItemData", "videoId").Str())
	id = firstString(id, video)

	mix := 0
	for _, root := range []innertube.Node{r.Get("thumbnailRenderer"), r.Get("thumbnail")} {
		for _, u := range root.Find("url") {
			if mix = mixKind(u.Str()); mix != 0 {
				break
			}
		}
	}
	line := fmt.Sprintf("  [%d] %s nav=%s title-nav=%s play=%s page=%s id=%s video=%s playlist=%s",
		i, schema(wrap), endpoints(nav), endpoints(titleNav), endpoints(play), pageName(page), idPrefix(id),
		yesNo(video != ""), yesNo(playlist != ""))
	if mix != 0 {
		line += " mix=" + strconv.Itoa(mix)
	}
	s.line("%s parse=%s keys=%s", line, parseVerdict(wrap, r), schemaKeys(r))
}

func pageName(p string) string {
	if p == "" {
		return "-"
	}
	return enum(p)
}

func firstNode(nodes ...innertube.Node) innertube.Node {
	for _, n := range nodes {
		if n.Has() {
			return n
		}
	}
	return innertube.Node{}
}

// parseVerdict says what the app's parser makes of one item.
func parseVerdict(wrapper string, r innertube.Node) string {
	var it innertube.Item
	var ok bool
	switch wrapper {
	case "musicTwoRowItemRenderer":
		it, ok = innertube.ItemFromTwoRow(r)
	case "musicResponsiveListItemRenderer":
		it, ok = innertube.ItemFromListRow(r)
	default:
		return "-"
	}
	if !ok {
		return "none"
	}
	switch it.Kind {
	case innertube.ItemTrack:
		return "track"
	case innertube.ItemAlbum:
		return "album"
	case innertube.ItemSingle:
		return "single"
	case innertube.ItemPlaylist:
		return "playlist"
	case innertube.ItemArtist:
		return "artist"
	}
	return "none"
}

func (s *Source) parseTrackList(n innertube.Node) []string {
	rows, next := shelfRows(n)
	tracks := 0
	for _, r := range rows {
		if _, ok := innertube.TrackFromListItem(r.Get("musicResponsiveListItemRenderer")); ok {
			tracks++
		}
	}
	return []string{fmt.Sprintf("parser: %d rows, %d tracks, next page %s", len(rows), tracks, yesNo(next != ""))}
}

func (s *Source) parseLiked(n innertube.Node) []string {
	found := 0
	for _, r := range n.Find("musicResponsiveListItemRenderer") {
		if _, ok := innertube.TrackFromListItem(r); ok {
			found++
		}
	}
	return append(s.parseTrackList(n), fmt.Sprintf("parser (favorites read): %d tracks", found))
}

func (s *Source) parseAlbumList(n innertube.Node) []string {
	rows, next := shelfRows(n)
	albums := 0
	for _, r := range rows {
		it, ok := innertube.ItemFromTwoRow(r.Get("musicTwoRowItemRenderer"))
		if ok && (it.Kind == innertube.ItemAlbum || it.Kind == innertube.ItemSingle) && checkBrowseID(it.Album.ID) {
			albums++
		}
	}
	found := 0
	for _, c := range n.Find("musicTwoRowItemRenderer") {
		if it, ok := innertube.ItemFromTwoRow(c); ok && (it.Kind == innertube.ItemAlbum || it.Kind == innertube.ItemSingle) {
			found++
		}
	}
	return []string{
		fmt.Sprintf("parser: %d rows, %d albums, next page %s", len(rows), albums, yesNo(next != "")),
		fmt.Sprintf("parser (favorites read): %d albums", found),
	}
}

func countArtists(n innertube.Node) (rows, artists int, next string) {
	var list []innertube.Node
	list, next = shelfRows(n)
	for _, r := range list {
		it, ok := innertube.ItemFromListRow(r.Get("musicResponsiveListItemRenderer"))
		if ok && it.Kind == innertube.ItemArtist && checkBrowseID(it.Artist.ID) {
			artists++
		}
	}
	return len(list), artists, next
}

func (s *Source) parseArtistList(n innertube.Node) []string {
	rows, artists, next := countArtists(n)
	return []string{fmt.Sprintf("parser: %d rows, %d artists, next page %s", rows, artists, yesNo(next != ""))}
}

func (s *Source) parseSubscriptions(n innertube.Node) []string {
	found := 0
	for _, r := range n.Find("musicResponsiveListItemRenderer") {
		if it, ok := innertube.ItemFromListRow(r); ok && it.Kind == innertube.ItemArtist {
			found++
		}
	}
	return append(s.parseArtistList(n), fmt.Sprintf("parser (favorites read): %d artists", found))
}

func (s *Source) parseMixesPage(n innertube.Node) []string {
	cards := s.parseMixes(n).cards
	kinds := make([]string, len(cards))
	discover := false
	for i, c := range cards {
		kinds[i] = strconv.Itoa(c.kind)
		discover = discover || c.kind == mixDiscover
	}
	return []string{fmt.Sprintf("parser: %d mixes (kinds %s), discover mix %s", len(cards), strings.Join(kinds, " "), yesNo(discover))}
}

func (s *Source) parseHomePage(n innertube.Node) []string {
	b := s.newShelfBuilder()
	b.add(n.First("sectionListRenderer").Get("contents"))
	counts := make([]string, len(b.shelves))
	items := 0
	for i, sh := range b.shelves {
		counts[i] = strconv.Itoa(len(sh.Items))
		items += len(sh.Items)
	}
	return []string{fmt.Sprintf("parser: %d shelves, %d items (items per shelf %s), more pages %s",
		len(b.shelves), items, strings.Join(counts, " "), yesNo(n.First("nextContinuationData").Has()))}
}

func (s *Source) parseMoodsPage(n innertube.Node) []string {
	moods, genres, resolved := exploreCategories(n, nil)
	return []string{fmt.Sprintf("parser: %d moods, %d genres, told apart by title %s", len(moods), len(genres), yesNo(resolved))}
}
