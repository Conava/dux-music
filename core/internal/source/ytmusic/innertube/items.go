package innertube

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// ItemKind says what an Item holds.
type ItemKind int

const (
	ItemNone ItemKind = iota
	ItemTrack
	ItemAlbum
	// ItemSingle is a single or an EP; it is held in Album like an album.
	ItemSingle
	ItemPlaylist
	ItemArtist
)

// Item is one card or row of a page; Kind picks the field that is set.
// Library is empty on all of them. CoverID is the thumbnail URL without its
// size suffix (see Thumbnail).
type Item struct {
	Kind     ItemKind
	Track    ListTrack
	Album    source.Album
	Playlist source.Playlist
	Artist   source.Artist
	// Type is the word YouTube Music shows for it: "Album", "EP", "Single", "Playlist", ...
	Type string
}

// ListTrack is a parsed track plus what only the list it came from knows.
type ListTrack struct {
	Track source.Track
	// SetVideoID is the item's id inside its playlist, needed to remove it.
	SetVideoID string
	// LikeStatus is LIKE, DISLIKE or INDIFFERENT; empty when the list doesn't say.
	LikeStatus string
	Explicit   bool
	// Greyed is a row YouTube Music shows disabled (removed or not available here).
	Greyed bool
}

const (
	pageAlbum    = "MUSIC_PAGE_TYPE_ALBUM"
	pageAudiobk  = "MUSIC_PAGE_TYPE_AUDIOBOOK"
	pageArtist   = "MUSIC_PAGE_TYPE_ARTIST"
	pageUser     = "MUSIC_PAGE_TYPE_USER_CHANNEL"
	pageLibArt   = "MUSIC_PAGE_TYPE_LIBRARY_ARTIST"
	pagePlaylist = "MUSIC_PAGE_TYPE_PLAYLIST"

	explicitIcon = "MUSIC_EXPLICIT_BADGE"
	greyOut      = "MUSIC_ITEM_RENDERER_DISPLAY_POLICY_GREY_OUT"
	maxArtists   = 32
)

// TrackFromListItem parses a musicResponsiveListItemRenderer that holds a
// song or video (search, library, playlists, album pages). Rows without a
// video id report false.
func TrackFromListItem(r Node) (ListTrack, bool) {
	flex := func(i int) Node {
		return r.Get("flexColumns", i, "musicResponsiveListItemFlexColumnRenderer", "text")
	}
	firstNav := flex(0).Get("runs", 0, "navigationEndpoint")
	videoID := firstNonEmpty(
		r.Get("playlistItemData", "videoId").Str(),
		firstNav.Get("watchEndpoint", "videoId").Str(),
		r.Get("overlay").First("playNavigationEndpoint").Get("watchEndpoint", "videoId").Str(),
	)
	if videoID == "" {
		return ListTrack{}, false
	}
	// Column 1 is the byline; later columns hold the album or play count.
	var runs []Node
	for i := 1; i < len(r.Get("flexColumns").Arr()); i++ {
		col := flex(i).Get("runs").Arr()
		if len(col) == 0 {
			continue
		}
		if len(runs) > 0 {
			runs = append(runs, textRun(" • "))
		}
		runs = append(runs, col...)
	}
	b := parseByline(runs)
	b.nameUnlinkedArtists()
	if b.duration == 0 {
		b.duration = Duration(r.Get("fixedColumns", 0, "musicResponsiveListItemFixedColumnRenderer", "text").Runs())
	}
	lt := b.track(videoID, flex(0).Runs(), Thumbnail(r.Get("thumbnail")))
	lt.Explicit = hasExplicit(r.Get("badges"))
	lt.Greyed = r.Get("musicItemRendererDisplayPolicy").Str() == greyOut
	lt.SetVideoID = firstNonEmpty(
		r.Get("playlistItemData", "playlistSetVideoId").Str(),
		r.Get("menu").First("playlistSetVideoId").Str(),
		r.Get("menu").First("setVideoId").Str(),
	)
	lt.LikeStatus = likeStatus(r.Get("menu").First("likeStatus").Str())
	lt.Track.Video = isVideo(firstNonEmpty(
		firstNav.First("musicVideoType").Str(),
		r.Get("overlay").First("musicVideoType").Str(),
	))
	return lt, true
}

// The kinds the service gives a music video; a song is MUSIC_VIDEO_TYPE_ATV.
const videoSong = "MUSIC_VIDEO_TYPE_ATV"

func isVideo(kind string) bool {
	return kind == "MUSIC_VIDEO_TYPE_OMV" || kind == "MUSIC_VIDEO_TYPE_UGC"
}

// SongCounterpart is the song the service links to a queue row that is a
// music video.
func SongCounterpart(n Node) (ListTrack, bool) {
	w := n.Get("playlistPanelVideoWrapperRenderer")
	primary := w.Get("primaryRenderer", "playlistPanelVideoRenderer", "navigationEndpoint")
	if !isVideo(primary.First("musicVideoType").Str()) {
		return ListTrack{}, false
	}
	for _, c := range w.Get("counterpart").Arr() {
		other := c.Get("counterpartRenderer")
		if other.Get("playlistPanelVideoRenderer", "navigationEndpoint").First("musicVideoType").Str() == videoSong {
			return TrackFromPlaylistPanel(other)
		}
	}
	return ListTrack{}, false
}

// PanelIDs are the video ids of a queue row: its own, and those of the other
// forms of its song.
func PanelIDs(n Node) []string {
	w := n.Get("playlistPanelVideoWrapperRenderer")
	rows := []Node{n, w.Get("primaryRenderer")}
	for _, c := range w.Get("counterpart").Arr() {
		rows = append(rows, c.Get("counterpartRenderer"))
	}
	var ids []string
	for _, r := range rows {
		if id := r.Get("playlistPanelVideoRenderer", "videoId").Str(); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// TrackFromPlaylistPanel parses a playlistPanelVideoRenderer (up next and
// radio queues); a wrapper gives its primary row.
func TrackFromPlaylistPanel(n Node) (ListTrack, bool) {
	r := n.Get("playlistPanelVideoRenderer")
	if w := n.Get("playlistPanelVideoWrapperRenderer", "primaryRenderer", "playlistPanelVideoRenderer"); w.Has() {
		r = w
	}
	id := r.Get("videoId").Str()
	if id == "" {
		return ListTrack{}, false
	}
	b := parseByline(r.Get("longBylineText").Get("runs").Arr())
	if len(b.artists) == 0 {
		b = parseByline(r.Get("shortBylineText").Get("runs").Arr())
		b.nameUnlinkedArtists()
	}
	b.duration = Duration(r.Get("lengthText").Runs())
	lt := b.track(id, r.Get("title").Runs(), Thumbnail(r.Get("thumbnail")))
	lt.Explicit = hasExplicit(r.Get("badges"))
	lt.LikeStatus = likeStatus(r.Get("menu").First("likeStatus").Str())
	lt.SetVideoID = r.Get("playlistSetVideoId").Str()
	lt.Track.Video = isVideo(r.Get("navigationEndpoint").First("musicVideoType").Str())
	return lt, true
}

// ItemFromTwoRow parses a musicTwoRowItemRenderer card: album, single or EP,
// playlist, artist, or a song or video.
func ItemFromTwoRow(r Node) (Item, bool) {
	title := r.Get("title").Runs()
	nav := r.Get("navigationEndpoint")
	thumb := Thumbnail(r.Get("thumbnailRenderer"))
	if vid := nav.Get("watchEndpoint", "videoId").Str(); vid != "" {
		b := parseByline(r.Get("subtitle", "runs").Arr())
		b.nameUnlinkedArtists()
		lt := b.track(vid, title, thumb)
		lt.Explicit = hasExplicit(r.Get("subtitleBadges"))
		lt.Track.Video = isVideo(nav.First("musicVideoType").Str())
		return Item{Kind: ItemTrack, Track: lt}, true
	}
	return browseItem(nav, title, r.Get("subtitle", "runs").Arr(), thumb)
}

// TrackFromCard parses the top result card of a search when it is a song or
// video: the title links the watch endpoint and the subtitle is the byline.
func TrackFromCard(card Node) (ListTrack, bool) {
	title := card.Get("title")
	videoID := title.Get("runs", 0, "navigationEndpoint", "watchEndpoint", "videoId").Str()
	if videoID == "" {
		return ListTrack{}, false
	}
	b := parseByline(card.Get("subtitle", "runs").Arr())
	b.nameUnlinkedArtists()
	lt := b.track(videoID, title.Runs(), Thumbnail(card.Get("thumbnail")))
	lt.Track.Video = isVideo(title.Get("runs", 0, "navigationEndpoint").First("musicVideoType").Str())
	return lt, true
}

// ItemFromListRow parses a musicResponsiveListItemRenderer that is either a
// track or a browse item (album, artist, playlist rows of a search).
func ItemFromListRow(r Node) (Item, bool) {
	if lt, ok := TrackFromListItem(r); ok {
		return Item{Kind: ItemTrack, Track: lt}, true
	}
	title := r.Get("flexColumns", 0, "musicResponsiveListItemFlexColumnRenderer", "text").Runs()
	sub := r.Get("flexColumns", 1, "musicResponsiveListItemFlexColumnRenderer", "text", "runs").Arr()
	return browseItem(r.Get("navigationEndpoint"), title, sub, Thumbnail(r.Get("thumbnail")))
}

func browseItem(nav Node, title string, sub []Node, thumb string) (Item, bool) {
	id := nav.Get("browseEndpoint", "browseId").Str()
	page := nav.Get("browseEndpoint", "browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str()
	title = source.Clean(title)
	if id == "" || title == "" {
		return Item{}, false
	}
	b := parseByline(sub)
	switch page {
	case pageAlbum, pageAudiobk:
		b.nameUnlinkedArtists()
		kind, typ := ItemAlbum, firstNonEmpty(b.kind, "Album")
		if typ == "Single" || typ == "EP" {
			kind = ItemSingle
		}
		a := source.Album{ID: id, Name: title, Year: b.year, CoverID: thumb, Artists: b.artists, TrackCount: b.count, ReleaseType: source.ReleaseAlbum}
		if kind == ItemSingle {
			a.ReleaseType = source.ReleaseSingle
		}
		a.Artist, a.ArtistID = artistDisplay(b.artists)
		return Item{Kind: kind, Album: a, Type: typ}, true
	case pageArtist, pageUser, pageLibArt:
		id = strings.TrimPrefix(id, "MPLA")
		return Item{Kind: ItemArtist, Artist: source.Artist{ID: id, Name: title, CoverID: thumb}, Type: firstNonEmpty(b.kind, "Artist")}, true
	case pagePlaylist:
		owner := make([]string, 0, len(b.artists))
		for _, a := range b.artists {
			owner = append(owner, a.Name)
		}
		for _, s := range b.rest {
			if !looksLikeCount(s) {
				owner = append(owner, s)
			}
		}
		p := source.Playlist{ID: PlaylistID(id), Name: title, TrackCount: b.count, Owner: source.Clean(strings.Join(owner, ", ")), CoverID: thumb, ReadOnly: true}
		return Item{Kind: ItemPlaylist, Playlist: p, Type: firstNonEmpty(b.kind, "Playlist")}, true
	}
	return Item{}, false
}

// PlaylistID drops the VL prefix of a playlist's browse id.
func PlaylistID(browseID string) string {
	if s, ok := strings.CutPrefix(browseID, "VL"); ok {
		return s
	}
	return browseID
}

var (
	sizeSuffix    = regexp.MustCompile(`^(?:[wsh]\d+)(?:-[A-Za-z0-9_]+)*$`)
	googlePicture = regexp.MustCompile(`^https://[^/?#]+\.(?:googleusercontent|ggpht)\.com/[^?#]*=[A-Za-z0-9_-]*$`)
)

// Thumbnail is the widest thumbnail under a node (a thumbnails array or a
// renderer holding one) with its "=w544-h544-..." size suffix removed, so a
// caller can append the size it wants as "=w<n>-h<n>". Only https URLs count.
func Thumbnail(n Node) string {
	arr := n.Get("thumbnails")
	if !arr.Has() {
		arr = n.First("thumbnails")
	}
	best, bestW := "", -1
	for _, t := range arr.Arr() {
		u := t.Get("url").Str()
		if !strings.HasPrefix(u, "https://") || strings.ContainsAny(u, " \r\n\t") {
			continue
		}
		if w := t.Get("width").Int(); w > bestW {
			best, bestW = u, w
		}
	}
	return Unsized(best)
}

// Unsized is a picture address without its size suffix. On Google's picture
// hosts everything after the last "=" is options, whatever it holds.
func Unsized(u string) string {
	i := strings.LastIndex(u, "=")
	if i <= 0 {
		return u
	}
	if sizeSuffix.MatchString(u[i+1:]) || googlePicture.MatchString(u) {
		return u[:i]
	}
	return u
}

// Duration reads "3:45" or "1:02:03" in seconds; 0 when the text is no duration.
func Duration(s string) float64 {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, ":") {
		return 0
	}
	total := 0
	for _, p := range strings.Split(s, ":") {
		if p == "" || len(p) > 2 {
			return 0
		}
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return 0
		}
		total = total*60 + v
	}
	return float64(total)
}

// ArtistRuns reads the artists out of a byline ({runs}) of a song, album or
// card: linked artists as they are, else the first plain segment split at
// ", " and " & ". The type word ("Song", "Album"), year, duration and
// counts are dropped.
func ArtistRuns(subtitle Node) []source.ArtistRef {
	b := parseByline(subtitle.Get("runs").Arr())
	b.nameUnlinkedArtists()
	return b.artists
}

type byline struct {
	artists  []source.ArtistRef
	album    source.ArtistRef // id and name of the linked album
	year     int
	duration float64
	count    int
	kind     string
	rest     []string
}

var typeWords = map[string]bool{
	"Song": true, "Chart": true, "Video": true, "Album": true, "Single": true, "EP": true,
	"Playlist": true, "Episode": true, "Podcast": true, "Artist": true, "Profile": true, "Audiobook": true,
}

func textRun(s string) Node { return Node{map[string]any{"text": s}} }

// parseByline splits runs at " • " and sorts each part: linked artists and
// album, the leading type word, a year, a duration, a track count, the rest.
func parseByline(runs []Node) byline {
	var b byline
	segs := [][]Node{nil}
	for _, r := range runs {
		if strings.TrimSpace(r.Get("text").Str()) == "•" {
			segs = append(segs, nil)
			continue
		}
		segs[len(segs)-1] = append(segs[len(segs)-1], r)
	}
	for i, seg := range segs {
		var sb strings.Builder
		linked := false
		for _, r := range seg {
			sb.WriteString(r.Get("text").Str())
			be := r.Get("navigationEndpoint", "browseEndpoint")
			id := be.Get("browseId").Str()
			page := be.Get("browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType").Str()
			name := source.Clean(r.Get("text").Str())
			switch {
			case id != "" && (page == pageArtist || page == pageUser) && name != "" && len(b.artists) < maxArtists:
				b.artists = append(b.artists, source.ArtistRef{ID: id, Name: name})
				linked = true
			case id != "" && page == pageAlbum && b.album.ID == "":
				b.album = source.ArtistRef{ID: id, Name: name}
			}
		}
		text := strings.TrimSpace(sb.String())
		switch {
		case text == "", linked, b.album.ID != "" && text == b.album.Name:
		case i == 0 && typeWords[text]:
			b.kind = text
		case len(text) == 4 && isDigits(text):
			b.year, _ = strconv.Atoi(text)
		case Duration(text) > 0:
			b.duration = Duration(text)
		case looksLikeCount(text):
			if c := leadingCount(text); c > 0 {
				b.count = c
			}
			b.rest = append(b.rest, text)
		default:
			b.rest = append(b.rest, text)
		}
	}
	return b
}

// nameUnlinkedArtists takes the first plain segment as the artist names when
// the byline links none.
func (b *byline) nameUnlinkedArtists() {
	if len(b.artists) > 0 {
		return
	}
	for i, s := range b.rest {
		if looksLikeCount(s) {
			continue
		}
		b.rest = append(b.rest[:i:i], b.rest[i+1:]...)
		for _, part := range strings.FieldsFunc(strings.ReplaceAll(s, " & ", ", "), func(r rune) bool { return r == ',' }) {
			if name := source.Clean(part); name != "" && len(b.artists) < maxArtists {
				b.artists = append(b.artists, source.ArtistRef{Name: name})
			}
		}
		return
	}
}

func (b byline) track(id, title, cover string) ListTrack {
	t := source.Track{
		ID:       id,
		Title:    source.Clean(title),
		Artists:  b.artists,
		Album:    source.Clean(b.album.Name),
		AlbumID:  b.album.ID,
		Year:     b.year,
		Duration: b.duration,
		CoverID:  cover,
	}
	t.Artist, t.ArtistID = artistDisplay(b.artists)
	return ListTrack{Track: t}
}

func artistDisplay(refs []source.ArtistRef) (display, firstID string) {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}
	if len(refs) > 0 {
		firstID = refs[0].ID
	}
	return strings.Join(names, ", "), firstID
}

var countWords = []string{"plays", "views", "songs", "tracks", "subscribers", "monthly", "episodes", "listeners", "audience", "song", "track"}

func looksLikeCount(s string) bool {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for _, w := range countWords {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// leadingCount is the number in "50 songs" or "1,234 tracks"; 0 for plays and other counts.
func leadingCount(s string) int {
	if !strings.Contains(s, "song") && !strings.Contains(s, "track") && !strings.Contains(s, "episode") && !strings.Contains(s, "video") {
		return 0
	}
	var digits strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == ',' || r == '.':
		default:
			v, _ := strconv.Atoi(digits.String())
			return v
		}
	}
	return 0
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func hasExplicit(badges Node) bool {
	for _, b := range badges.Arr() {
		if b.Get("musicInlineBadgeRenderer", "icon", "iconType").Str() == explicitIcon {
			return true
		}
	}
	return false
}

func likeStatus(s string) string {
	switch s {
	case "LIKE", "DISLIKE", "INDIFFERENT":
		return s
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
