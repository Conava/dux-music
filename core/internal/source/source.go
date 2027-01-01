// Package source defines what a library backend must (Source) and may do
// (optional interfaces checked by type assertion), so the player and IPC
// never switch on the kind.
package source

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
)

const maxTextLen = 512

// NewID is a random id for a library or a local playlist.
func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// UnknownAlbum is the album of tracks without an album tag. It is a
// placeholder, not an album: such tracks don't belong together.
const UnknownAlbum = "Unknown Album"

// ErrNotFound is returned when a track, album or playlist id is unknown.
var ErrNotFound = errors.New("not found")

// ErrBusy says a service isn't answering right now: the same question may be asked again later.
var ErrBusy = errors.New("the service is busy")

// ErrUnsupported is returned when the server doesn't implement a call.
var ErrUnsupported = errors.New("the server doesn't support this")

// Library is a configured instance of a source kind.
type Library struct {
	ID      string         `json:"id"`
	Kind    string         `json:"kind"`
	Name    string         `json:"name"`
	Enabled bool           `json:"enabled"`
	Config  map[string]any `json:"config"`
}

// Ref addresses a track across libraries. Paths and URLs alone never identify
// a track, so the queue and local playlists can mix libraries.
type Ref struct {
	Library string `json:"library"`
	ID      string `json:"id"`
}

type Track struct {
	Library  string `json:"library"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artistId,omitempty"`
	// Artists are every track artist in order; Artist is the display string.
	Artists     []ArtistRef `json:"artists,omitempty"`
	Album       string      `json:"album"`
	AlbumID     string      `json:"albumId,omitempty"`
	AlbumArtist string      `json:"albumArtist,omitempty"`
	TrackNo     int         `json:"trackNo,omitempty"`
	DiscNo      int         `json:"discNo,omitempty"`
	DiscTitle   string      `json:"discTitle,omitempty"`
	Year        int         `json:"year,omitempty"`
	// OriginalYear is when the music first came out; Year is this edition's.
	OriginalYear int     `json:"originalYear,omitempty"`
	Genre        string  `json:"genre,omitempty"`
	Duration     float64 `json:"duration"`
	CoverID      string  `json:"coverId,omitempty"`
	Favorite     bool    `json:"favorite"`
	Rating       int     `json:"rating"`
	// ReplayGain the server reported, for streams whose own tags may be gone
	// (transcoding). Local files carry theirs in the file.
	ReplayGain *ReplayGain `json:"replayGain,omitempty"`
	// PlayCount and LastPlayed (unix seconds): a server's own numbers for
	// its tracks, this device's play history for the others.
	PlayCount  int    `json:"playCount,omitempty"`
	LastPlayed int64  `json:"lastPlayed,omitempty"`
	Composer   string `json:"composer,omitempty"`
	// Format is the upper-case container (FLAC, MP3), Bitrate in kbit/s, Added
	// when the track came into the library in unix seconds.
	Format  string `json:"format,omitempty"`
	Bitrate int    `json:"bitrate,omitempty"`
	Added   int64  `json:"added,omitempty"`
	// AddedSeen says Added is when the app first saw the track in its library,
	// as its source gives no date. It must never be kept as the source's.
	AddedSeen bool `json:"addedSeen,omitempty"`
	// PlaylistAddedAt, on a track in a playlist, is when it was added to that
	// playlist, else when the app first saw it there (unix seconds, 0 unknown).
	PlaylistAddedAt int64 `json:"playlistAddedAt,omitempty"`
	// FavoritedAt is when the track became a favorite, or for a service that
	// gives no date, when a sync first showed it. FavoritePosition is its place
	// in the service's list of them, 1 first. 0 is unknown.
	FavoritedAt      int64 `json:"favoritedAt,omitempty"`
	FavoritePosition int   `json:"favoritePosition,omitempty"`
	// Unavailable says why the track can't play right now, in plain
	// English; empty when it can. UnavailableCode is the same for the UI to
	// word (library.Code*).
	Unavailable     string `json:"unavailable,omitempty"`
	UnavailableCode string `json:"unavailableCode,omitempty"`
	// Plays is the service's own play count of the track, apart from
	// PlayCount; 0 when the service doesn't say.
	Plays int64 `json:"plays,omitempty"`
	// Video marks a music video, as opposed to the song, where the service
	// says which it is.
	Video bool `json:"video,omitempty"`
	// Disliked says the list this was read from showed it as disliked in the
	// account.
	Disliked bool `json:"-"`
}

// ReplayGain values in dB; nil when unknown.
type ReplayGain struct {
	Track *float64 `json:"track,omitempty"`
	Album *float64 `json:"album,omitempty"`
}

func (t Track) Ref() Ref { return Ref{Library: t.Library, ID: t.ID} }

type Artist struct {
	Library    string `json:"library"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount"`
	CoverID    string `json:"coverId,omitempty"`
	Favorite   bool   `json:"favorite"`
	Rating     int    `json:"rating"`
	// Subscribers is the service's subscriber count; 0 when it doesn't say.
	Subscribers int64 `json:"subscribers,omitempty"`
}

// Release types of Album.ReleaseType. A source that doesn't tell EPs apart
// calls them singles.
const (
	ReleaseAlbum       = "album"
	ReleaseSingle      = "single"
	ReleaseEP          = "ep"
	ReleaseLive        = "live"
	ReleaseCompilation = "compilation"
)

// ReleaseTypeOf is the release type of MusicBrainz-style values, which name a
// main type and any number of secondary ones, in one string or several. Live
// and compilation win over the main type; soundtracks and the rest are albums.
func ReleaseTypeOf(values []string) string {
	var has []string
	for _, v := range values {
		for _, p := range strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return r == ';' || r == ',' || r == '/' }) {
			if p = strings.TrimSpace(p); p != "" {
				has = append(has, p)
			}
		}
	}
	if len(has) == 0 {
		return ""
	}
	for _, t := range []string{ReleaseLive, ReleaseCompilation, ReleaseEP, ReleaseSingle} {
		if slices.Contains(has, t) {
			return t
		}
	}
	return ReleaseAlbum
}

type Album struct {
	Library  string `json:"library"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artistId,omitempty"`
	// Artists are the album artists in order.
	Artists    []ArtistRef `json:"artists,omitempty"`
	Year       int         `json:"year,omitempty"`
	TrackCount int         `json:"trackCount"`
	Duration   float64     `json:"duration"`
	CoverID    string      `json:"coverId,omitempty"`
	Favorite   bool        `json:"favorite"`
	Rating     int         `json:"rating"`
	Genre      string      `json:"genre,omitempty"`
	PlayCount  int         `json:"playCount,omitempty"`
	LastPlayed int64       `json:"lastPlayed,omitempty"`
	// Added is when the album came into the library, in unix seconds.
	Added int64 `json:"added,omitempty"`
	// AddedPosition orders albums without a date as the source lists them.
	AddedPosition int     `json:"addedPosition,omitempty"`
	Tracks        []Track `json:"tracks,omitempty"`
	// ReleaseType is one of the Release constants where the source knows it.
	ReleaseType string `json:"releaseType,omitempty"`
	// OriginalYear is when the music first came out; Year is this edition's.
	OriginalYear int `json:"originalYear,omitempty"`
	// DiscTitles are the disc titles by disc number a server lists with an
	// album; nil when it wasn't asked.
	DiscTitles map[int]string `json:"-"`
}

type Playlist struct {
	Library    string  `json:"library"`
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	TrackCount int     `json:"trackCount"`
	Duration   float64 `json:"duration"`
	Owner      string  `json:"owner,omitempty"`
	ReadOnly   bool    `json:"readOnly"`
	CoverID    string  `json:"coverId,omitempty"`
	Tracks     []Track `json:"tracks,omitempty"`
	// Partial says the tracks are not all there: the service stopped answering
	// before the last page, or the rest is still loading (PlaylistPager).
	Partial bool `json:"partial,omitempty"`
}

type SearchResult struct {
	Artists []Artist `json:"artists"`
	Albums  []Album  `json:"albums"`
	Tracks  []Track  `json:"tracks"`
	// Cut says a list was longer than the app reads, so what it lacks may
	// still be there.
	Cut bool `json:"-"`
}

// Links is optional: a source that knows its service's links and pictures, so
// a list that names tracks by link is imported without asking the service.
type Links interface {
	// LinkedTrack is the track a link names, as far as the link alone tells:
	// its id and, where the service has an address for it, a cover. ok is
	// false for a link of another service.
	LinkedTrack(link string) (t Track, ok bool)
	// LinkedCover is the cover id of a picture address of the service.
	LinkedCover(url string) (coverID string, ok bool)
}

// TrackBatch describes many tracks in one request; ids the service doesn't
// know are left out.
type TrackBatch interface {
	TracksByID(ctx context.Context, ids []string) ([]Track, error)
}

// Source is what every library kind must do: describe a track and say what
// mpv should open to play it.
type Source interface {
	Library() Library
	Track(ctx context.Context, id string) (Track, error)
	// StreamURL may carry credentials; it goes to mpv and nowhere else.
	StreamURL(ctx context.Context, id string) (string, error)
	Close() error
}

// PlayableStream is optional: a stream URL limited to the given containers
// (file extensions), the server transcoding anything else. It carries
// credentials like StreamURL.
type PlayableStream interface {
	StreamURLFor(ctx context.Context, id string, containers []string) (string, error)
}

// Browser lists and searches the library.
type Browser interface {
	Artists(ctx context.Context) ([]Artist, error)
	Albums(ctx context.Context, artistID string) ([]Album, error)
	Album(ctx context.Context, id string) (Album, error)
	Search(ctx context.Context, query string, limit int) (SearchResult, error)
}

// TrackPager pages through all tracks of the library, for track lists
// that would otherwise fetch every album. A source that can't sort as
// asked returns its own order and says so in TrackPage.Sort.
type TrackPager interface {
	TrackPage(ctx context.Context, q TrackQuery) (TrackPage, error)
}

// Track sort keys. The default is album artist, album, disc, track.
const (
	SortDefault = ""
	SortTitle   = "title"
	SortAlbum   = "album"
	SortYear    = "year"
	// SortAdded is newest first.
	SortAdded = "added"
	// SortNone is the source's own order, when it can't sort.
	SortNone = "none"
)

func ValidTrackSort(s string) bool {
	switch s {
	case SortDefault, SortTitle, SortAlbum, SortYear, SortAdded:
		return true
	}
	return false
}

type TrackQuery struct {
	Offset, Limit int
	Sort          string
	// Details asks for the fields a server is slow to give (bitrate,
	// composer); a page may then hold fewer tracks than Limit.
	Details bool
}

type TrackPage struct {
	Total  int     `json:"total"`
	Tracks []Track `json:"tracks"`
	// Sort is the order the page is in: the one asked for, or SortNone.
	Sort string `json:"sort"`
	// Estimated says Total isn't what the source lists, so a sync prefers
	// the sum of its albums' track counts.
	Estimated bool `json:"-"`
	// Cut is SearchResult.Cut for the whole list the page is of.
	Cut bool `json:"-"`
}

// PictureID starts the cover id of a local track's own picture, where it
// differs from its album's.
const PictureID = "pic-"

// AlbumCoverID is the cover id to show t's album with, for an entry made from
// one of its tracks.
func (t Track) AlbumCoverID() string {
	if strings.HasPrefix(t.CoverID, PictureID) {
		return t.AlbumID
	}
	return t.CoverID
}

// CoverArt fetches cover art for a CoverID into a local file and returns its
// path, so the UI never sees a token-bearing URL.
type CoverArt interface {
	Cover(ctx context.Context, coverID string, size int) (string, error)
}

// PublicCover is a track's cover at an address that opens without signing in, for places outside the app such as
// Discord. The address must carry no credentials; "" when the service has none.
type PublicCover interface {
	PublicCoverURL(ctx context.Context, t Track) (string, error)
}

// SharedHostCover is a PublicCover on a host that is the same for everyone: the address names no server of the
// user's and finding it takes no request.
type SharedHostCover interface {
	PublicCover
	SharedCoverHost()
}

// Scanner rebuilds a library's index from its storage.
type Scanner interface {
	Scan(ctx context.Context, progress func(done, total int)) (ScanStats, error)
}

// CatalogSync is a server whose catalog is kept in the library index. Neither
// server kind has a change feed, so this only gates a full read.
type CatalogSync interface {
	// CatalogChanged says whether the catalog may differ from when stamp was
	// returned; "" asks for the first time. next is never empty.
	CatalogChanged(ctx context.Context, stamp string) (changed bool, next string, err error)
	// CatalogBusy says the server is reading its own files, so what it lists
	// right now may be incomplete.
	CatalogBusy(ctx context.Context) bool
}

type ScanStats struct {
	Seen    int `json:"seen"`
	Updated int `json:"updated"`
	Removed int `json:"removed"`
	Failed  int `json:"failed"`
	// Changed is false when the scan left the library's content as it was; nil
	// when the source doesn't say.
	Changed *bool `json:"changed,omitempty"`
	// Items is what the library's lists show differently, nil when that isn't
	// known or too much.
	Items *Items `json:"-"`
}

// Items names items of a library by id.
type Items struct {
	Tracks  []string `json:"tracks"`
	Albums  []string `json:"albums"`
	Artists []string `json:"artists"`
}

// Playlists lists the playlists the library itself stores (server playlists).
type Playlists interface {
	Playlists(ctx context.Context) ([]Playlist, error)
	Playlist(ctx context.Context, id string) (Playlist, error)
}

// PlaylistPager is a source that can answer a playlist with its first page
// and read the rest afterwards. A Partial reply is followed by exactly one
// call of done, from another goroutine and after the request ended, with the
// whole playlist or with the error that stopped the read. catalog says the
// caller opens a catalog page and wants the page's wording of a failure.
type PlaylistPager interface {
	// ReadPlaylist reads the whole playlist for a reply to a client, from a
	// kept copy when there is one. Internal readers use Playlists and
	// OnlineCatalog, which always read fresh.
	ReadPlaylist(ctx context.Context, id string, catalog bool) (Playlist, error)
	PlaylistFirst(ctx context.Context, id string, catalog bool, done func(Playlist, error)) (Playlist, error)
}

// PlaylistEditor creates and edits server playlists.
type PlaylistEditor interface {
	CreatePlaylist(ctx context.Context, name string, trackIDs []string) (Playlist, error)
	UpdatePlaylist(ctx context.Context, id string, edit PlaylistEdit) error
}

type PlaylistEdit struct {
	Name *string
	Add  []string
	// RemoveIndexes are positions in the playlist before this edit.
	RemoveIndexes []int
	Expect        PlaylistRows
}

// PlaylistRows are rows an edit relies on, track ids by position in the
// playlist before the edit. An empty id says the playlist ends before that
// position. The editor reads the playlist and refuses the whole edit with
// ErrPlaylistChanged when a row differs; without rows it trusts positions.
type PlaylistRows map[int]string

// Check compares the rows with the playlist's track ids, at least the first
// Reach of them.
func (r PlaylistRows) Check(ids []string) error {
	for at, want := range r {
		got := ""
		if at < len(ids) {
			got = ids[at]
		}
		if got != want {
			return ErrPlaylistChanged
		}
	}
	return nil
}

// Reach is how many rows of the playlist Check needs.
func (r PlaylistRows) Reach() int {
	n := 0
	for at := range r {
		n = max(n, at+1)
	}
	return n
}

// ErrPlaylistChanged refuses an edit made for an older state of a playlist.
var ErrPlaylistChanged = CodeError{"playlistChanged", "the playlist has changed on the server, reload it and try again"}

// PlaylistDeleter deletes a server playlist.
type PlaylistDeleter interface {
	DeletePlaylist(ctx context.Context, id string) error
}

// PlaylistReorderer moves one track within a server playlist; from and to
// are positions.
type PlaylistReorderer interface {
	MovePlaylistTrack(ctx context.Context, id string, from, to int, expect PlaylistRows) error
}

// Who can see a playlist.
const (
	VisibilityPrivate  = "private"
	VisibilityUnlisted = "unlisted"
	VisibilityPublic   = "public"
)

// PlaylistVisibility reads and changes who can see one of the account's own
// playlists.
type PlaylistVisibility interface {
	PlaylistVisibility(ctx context.Context, id string) (string, error)
	SetPlaylistVisibility(ctx context.Context, id, visibility string) error
}

// PlaylistInviter shares an own playlist for others to add to. The link is a
// secret. A private playlist is only given one with unlist, which makes it
// unlisted; a public one stays public.
type PlaylistInviter interface {
	CreatePlaylistInvite(ctx context.Context, id string, unlist bool) (string, error)
	WithdrawPlaylistInvite(ctx context.Context, id string) error
}

// RandomTracks feeds a shuffle over the whole library. TrackCount weighs
// the library against others; RandomTracks returns up to n random tracks
// (possibly fewer, and later calls may repeat earlier tracks).
type RandomTracks interface {
	TrackCount(ctx context.Context) (int, error)
	RandomTracks(ctx context.Context, n int) ([]Track, error)
}

// MaxSimilarTracks caps what SimilarTracks returns.
const MaxSimilarTracks = 50

// SimilarTracks asks the server for tracks like seed, best matches first;
// n is clamped to MaxSimilarTracks.
type SimilarTracks interface {
	SimilarTracks(ctx context.Context, seed Track, n int) ([]Track, error)
}

// Loudness reports a measured gain in dB for a track whose file has no
// ReplayGain tags, and the track's measured silence.
type Loudness interface {
	LoudnessGain(ctx context.Context, id string) (float64, bool)
	Silence(ctx context.Context, id string) loudness.Silence
}

// Detailer tells what a source knows about one track or album beyond the
// Track or Album itself, for a details view. kind is track or album.
type Detailer interface {
	Details(ctx context.Context, kind, id string) (Details, error)
}

// Details are all optional. Path is the local file, or the file's path on
// the server; never a stream URL.
type Details struct {
	// Format is the container or file type, upper case: FLAC, MP3, M4A.
	Format string `json:"format,omitempty"`
	// Codec is what a container holds (aac, alac, opus) or the MIME type.
	Codec       string            `json:"codec,omitempty"`
	Bitrate     int               `json:"bitrate,omitempty"` // kbit/s
	SampleRate  int               `json:"sampleRate,omitempty"`
	BitDepth    int               `json:"bitDepth,omitempty"`
	Channels    int               `json:"channels,omitempty"`
	Size        int64             `json:"size,omitempty"` // bytes; an album's is its tracks' sum
	Path        string            `json:"path,omitempty"`
	Server      string            `json:"server,omitempty"` // address without credentials
	Comment     string            `json:"comment,omitempty"`
	Genres      []string          `json:"genres,omitempty"`
	DiscCount   int               `json:"discCount,omitempty"`
	ReplayGain  *GainDetails      `json:"replayGain,omitempty"`
	MusicBrainz map[string]string `json:"musicBrainz,omitempty"`
	// Tags are the file's own tags (local files), by TagLib's key names.
	Tags map[string][]string `json:"tags,omitempty"`
}

// GainDetails are ReplayGain values in dB (peaks linear) as tagged, plus the
// gain measured on this device for a file without them.
type GainDetails struct {
	TrackGain *float64 `json:"trackGain,omitempty"`
	TrackPeak *float64 `json:"trackPeak,omitempty"`
	AlbumGain *float64 `json:"albumGain,omitempty"`
	AlbumPeak *float64 `json:"albumPeak,omitempty"`
	Measured  *float64 `json:"measured,omitempty"`
}

// Notices are soft problems a library wants the user to see, such as an
// optional tool that is missing.
type Notices interface {
	Notices() []Notice
}

// Notice is a stable Code the UI words, Message in plain English for logs,
// the CLI and older UIs, and Detail (a folder) for the codes that name one.
type Notice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// Codes of Notice; folderMissing shares the library reason's code.
const (
	NoticeNoFFmpeg       = "noFFmpeg"
	NoticeWatchFailed    = "watchFailed"
	NoticeTooManyFolders = "tooManyFolders"
	NoticeFolderMissing  = "folderMissing"
	NoticeFolderPolled   = "folderPolled"
	NoticePlainHTTP      = "plainHttp"
	NoticePasswordSignIn = "passwordSignIn"
	// A new address still being compared, or one that turned out to be
	// another server.
	NoticeAddressUnchecked = "addressUnchecked"
	NoticeServerReplaced   = "serverReplaced"
	// NoticeLibraryEmpty shares the code of ErrNoMusic.
	NoticeLibraryEmpty = "libraryEmpty"
)

// Kinds of items that take favorites and ratings.
const (
	ItemTrack  = "track"
	ItemAlbum  = "album"
	ItemArtist = "artist"
)

func ValidItemKind(kind string) bool {
	return kind == ItemTrack || kind == ItemAlbum || kind == ItemArtist
}

// Favorites sets favorites (heart) on tracks, albums and artists and lists
// them.
type Favorites interface {
	SetFavorite(ctx context.Context, kind, id string, favorite bool) error
	Favorites(ctx context.Context) (SearchResult, error)
}

// Dislikes tells an account that a track isn't liked, and takes that back.
type Dislikes interface {
	SetDislike(ctx context.Context, id string, disliked bool) error
}

// KnownDislikes says, without asking the service, whether the account was seen
// to dislike a track.
type KnownDislikes interface {
	KnownDisliked(id string) bool
}

// CutLists says whether the saved lists read last were longer than the app
// reads.
type CutLists interface {
	ListsCut() bool
}

// Ratings sets 1–5 star ratings on tracks, albums and artists; 0 clears.
type Ratings interface {
	SetRating(ctx context.Context, kind, id string, rating int) error
}

// PlayStats returns every track the server counts plays for, with its
// PlayCount and LastPlayed, most played first (the server sorts).
type PlayStats interface {
	PlayStats(ctx context.Context) ([]Track, error)
}

// RecentPlays returns the tracks of the server's most recently played
// albums with their play counts: the cheap refresh between full reads of a
// server that can't sort tracks by play count (it pages them with
// TrackPager instead).
type RecentPlays interface {
	RecentPlays(ctx context.Context) ([]Track, error)
}

// Scrobbler reports plays to the library's server, which counts them and
// may forward them (Navidrome to Last.fm/ListenBrainz).
type Scrobbler interface {
	NowPlaying(ctx context.Context, id string) error
	Scrobble(ctx context.Context, id string, playedAt time.Time) error
}

// CapabilityFilter adjusts the capabilities the interfaces suggest to what
// the source knows about its server: it drops what the server turned out
// not to support and adds flags no interface expresses (playlistCovers).
type CapabilityFilter interface {
	FilterCapabilities(caps []string) []string
}

// Pinger checks that a remote library is reachable and the credentials work.
type Pinger interface {
	Ping(ctx context.Context) (ServerInfo, error)
}

// IndexConfig is a source whose index depends on config keys, such as a local
// library's folders. A change the stored index no longer matches makes the
// manager scan again.
type IndexConfig interface {
	IndexChanged(before, after map[string]any) bool
}

// ProbeTimeout bounds an address check, which runs while the user waits.
const ProbeTimeout = 5 * time.Second

// ErrNotRecognized is an address that answered, but not like this kind of server.
var ErrNotRecognized = errors.New("the address doesn't answer like this kind of server")

// ProbeResult is what an address check learned without signing in.
type ProbeResult struct {
	Type    string `json:"type,omitempty"`
	Version string `json:"version,omitempty"`
	// QuickConnect is nil when the server doesn't say.
	QuickConnect *bool `json:"quickConnect,omitempty"`
}

// Prober checks that the server address answers like this kind of server,
// before any credentials exist. It fails with ErrNotRecognized when something
// else answers.
type Prober interface {
	Probe(ctx context.Context) (ProbeResult, error)
}

// SignInReporter is a source that learns from its own calls that the server
// refused the sign-in, so the manager can look again.
type SignInReporter interface {
	SignInRefused() bool
}

type ServerInfo struct {
	Type          string   `json:"type,omitempty"`
	Version       string   `json:"version,omitempty"`
	APIVersion    string   `json:"apiVersion,omitempty"`
	OpenSubsonic  bool     `json:"openSubsonic"`
	Extensions    []string `json:"extensions,omitempty"`
	ServerVersion string   `json:"serverVersion,omitempty"`
	// Auth is how the client signs in (token, password, apiKey, …).
	Auth string `json:"auth,omitempty"`
	// Account names the signed-in account of a session-based kind, for display.
	Account string `json:"account,omitempty"`
	// AccountID is the account's stable identity (a channel handle or id).
	// Empty when the service gives none; the name then stands in for it.
	AccountID string `json:"accountId,omitempty"`
}

// QuickConnect signs in by approving a code on another device, so no
// password is stored. The secret stays with the caller and never reaches
// the UI.
type QuickConnect interface {
	// QuickConnectEnabled says whether the server offers it. It needs no sign-in.
	QuickConnectEnabled(ctx context.Context) (bool, error)
	QuickConnectStart(ctx context.Context) (code, secret string, err error)
	// QuickConnectPoll is true once the code is approved; it fails with
	// ErrQuickConnectExpired when the code is gone and ErrQuickConnectOff
	// when the server turned the feature off.
	QuickConnectPoll(ctx context.Context, secret string) (bool, error)
	// QuickConnectFinish trades an approved secret for a session, stores it
	// through the source's Secrets and returns the user name.
	QuickConnectFinish(ctx context.Context, secret string) (user string, err error)
}

// ServerLyrics is a source whose server serves lyrics for its tracks
// (OpenSubsonic songLyrics, Jellyfin). Empty lyrics mean none.
type ServerLyrics interface {
	Lyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error)
}

// FileLyrics is a source whose track files can carry lyrics of their own.
// Nil lyrics mean the file has none.
type FileLyrics interface {
	FileLyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error)
}

// CodeError is an error the UI words itself, by code.
type CodeError struct{ Code, Message string }

func (e CodeError) Error() string     { return e.Message }
func (e CodeError) ErrorCode() string { return e.Code }

// Stream failures with a code. ErrNeedsYtDlp is for a refusal that the
// external yt-dlp tool may get around.
var (
	ErrStreamRefused = CodeError{"streamRefused", "the service refused the stream"}
	ErrNeedsYtDlp    = CodeError{"needsYtDlp", "the service refused the stream; installing yt-dlp may help"}
	ErrAgeRestricted = CodeError{"ageRestricted", "the track is age-restricted and can't be fetched without an age check"}

	// The next two refuse a stream for the connection and not for the track.
	ErrBotCheck        = CodeError{"botCheck", "the service refused this connection as a bot"}
	ErrTooManyRequests = CodeError{"tooManyRequests", "the service refused this connection for too many requests"}
	// ErrRateLimited is any other request the service limits, or one held back
	// because it did (see HeldFor).
	ErrRateLimited = CodeError{"rateLimited", "the service is limiting requests, try again later"}

	ErrTrackUnavailable = CodeError{"trackUnavailable", "the track is unavailable"}
	ErrNoConnection     = CodeError{"noConnection", "couldn't reach the service"}
	ErrTimedOut         = CodeError{"timedOut", "the service took too long to answer"}

	// ErrFileMissing is a track the server lists without having its file.
	ErrFileMissing = CodeError{"fileMissing", "the server has the song but not its file"}
	// ErrNoMusic is a server whose library is gone for now, as when its drive
	// isn't mounted.
	ErrNoMusic = CodeError{"libraryEmpty", "the server has no music right now"}
)

// ConnectionRefused says whether err is the service refusing streams to this
// connection, so the next track would be refused as well.
func ConnectionRefused(err error) bool {
	return errors.Is(err, ErrBotCheck) || errors.Is(err, ErrTooManyRequests)
}

// HeldFor says that err is a lookup that has to be made again later, because
// the service asked to wait, and how long that is.
func HeldFor(err error) (time.Duration, bool) {
	var held interface{ HeldFor() time.Duration }
	if !errors.As(err, &held) {
		return 0, false
	}
	return held.HeldFor(), true
}

// MusicVideos is a source whose service tells music videos from songs.
type MusicVideos interface {
	// MusicVideo answers from what the source has seen and asks the service
	// nothing.
	MusicVideo(id string) bool
}

// StreamGate is a source whose service can refuse streams for a while.
type StreamGate interface {
	// StreamsWait is how long downloads have to wait before one may ask again,
	// 0 when it may now. It asks nothing of the service.
	StreamsWait() time.Duration
}

// DueStreams is a source that does more for the streams about to play than
// for others.
type DueStreams interface {
	// StreamsDue names the tracks of the library that play now or start within
	// a minute, replacing those named before. It must not block.
	StreamsDue(ids []string)
}

// StreamReplies is a source that knows what its server means by an answer sent
// in place of a stream.
type StreamReplies interface {
	// StreamReply is why the server answered status and body instead of the
	// track, nil when that says nothing. It may ask the server once, and logs
	// the server's own words, which must not reach the error.
	StreamReply(ctx context.Context, id string, status int, body []byte) error
}

// FailedStreams is a source that knows why a stream it handed out broke.
type FailedStreams interface {
	// StreamFailure is why the track's last stream broke, nil if it didn't. It
	// must not block.
	StreamFailure(id string) error
}

// CatalogResult is a search over an online catalog, not the saved library.
type CatalogResult struct {
	Artists   []Artist   `json:"artists"`
	Albums    []Album    `json:"albums"`
	Tracks    []Track    `json:"tracks"`
	Playlists []Playlist `json:"playlists"`
}

// ArtistPage is an online artist with its top tracks, album sections, own
// playlists and related artists.
type ArtistPage struct {
	Artist    Artist          `json:"artist"`
	TopTracks []Track         `json:"topTracks"`
	Sections  []ArtistSection `json:"sections"`
	Playlists []Playlist      `json:"playlists"`
	Related   []Artist        `json:"related"`
	// SongsID is a playlist of all the artist's songs, opened with
	// CatalogPlaylist.
	SongsID string `json:"songsId,omitempty"`
}

// ArtistSection is a titled group of an artist's albums (albums, singles);
// More says the whole section is longer than Albums.
type ArtistSection struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Albums []Album `json:"albums"`
	More   bool    `json:"more"`
}

// OnlineCatalog is a source whose whole catalog can be searched and opened
// without saving anything first. Nothing it returns is stored locally.
type OnlineCatalog interface {
	CatalogSearch(ctx context.Context, query string, limit int) (CatalogResult, error)
	CatalogAlbum(ctx context.Context, id string) (Album, error)
	CatalogArtist(ctx context.Context, id string) (ArtistPage, error)
	CatalogArtistAlbums(ctx context.Context, artistID, section string) ([]Album, error)
	CatalogPlaylist(ctx context.Context, id string) (Playlist, error)
}

// Kinds of catalog search pages.
const (
	CatalogTracks    = "tracks"
	CatalogAlbums    = "albums"
	CatalogArtists   = "artists"
	CatalogPlaylists = "playlists"
)

func ValidCatalogKind(kind string) bool {
	switch kind {
	case CatalogTracks, CatalogAlbums, CatalogArtists, CatalogPlaylists:
		return true
	}
	return false
}

// CatalogPage is one page of a catalog search: only the list named by the
// kind is filled. Cursor is empty at the end.
type CatalogPage struct {
	Tracks    []Track    `json:"tracks,omitempty"`
	Albums    []Album    `json:"albums,omitempty"`
	Artists   []Artist   `json:"artists,omitempty"`
	Playlists []Playlist `json:"playlists,omitempty"`
	Cursor    string     `json:"cursor"`
}

// CatalogPager pages through the results of one kind; an empty cursor asks
// for the first page.
type CatalogPager interface {
	CatalogSearchPage(ctx context.Context, query, kind, cursor string) (CatalogPage, error)
}

// Orders of an artist's songs (SortNewest, SortPlays) and releases
// (SortNewest, SortPopular).
const (
	SortNewest  = "newest"
	SortPlays   = "plays"
	SortPopular = "popular"
)

// ArtistReleases lists every album, single and EP of an artist: newest
// first, or popular, by the plays of the artist's songs on each release.
type ArtistReleases interface {
	CatalogArtistReleases(ctx context.Context, artistID, sort string) ([]Album, error)
}

// ArtistSongs pages through all songs of an artist, newest first or by
// plays. next is the offset of the following page, -1 after the last one;
// an offset past the end is an error.
type ArtistSongs interface {
	CatalogArtistSongs(ctx context.Context, artistID, sort string, offset, limit int) (songs []Track, next int, err error)
}

// Ids of the Home shelves of HomeShelves.
const (
	ShelfNewFromArtists = "new-from-artists"
	ShelfMixes          = "mixes"
	ShelfDiscover       = "discover"
	// ShelfNewReleases is the service's own list of new releases, which Home
	// weighs against the artists the libraries hold.
	ShelfNewReleases = "new-releases"
	// ShelfTrending is the first chart of songs on the service's explore page.
	ShelfTrending = "trending"
)

func ValidHomeShelf(id string) bool {
	switch id {
	case ShelfNewFromArtists, ShelfMixes, ShelfDiscover, ShelfNewReleases, ShelfTrending:
		return true
	}
	return false
}

// HomeShelves builds one Home shelf by id; a shelf the account doesn't
// have comes back with no items and no error.
type HomeShelves interface {
	HomeShelf(ctx context.Context, id string) (Shelf, error)
}

// Follows lists the artists a source's account follows. With the capability
// CapSubscribe they stay in the app when Sync favorites is off.
type Follows interface {
	// FollowedArtists are the artists the account follows.
	FollowedArtists(ctx context.Context) ([]Artist, error)
}

// ReleaseWatcher is a source whose followed artists can be checked for new
// releases.
type ReleaseWatcher interface {
	Follows
	// ListedReleases are the albums and singles an artist's page lists. An
	// artist without any has an empty list; a page that wasn't understood is
	// an error.
	ListedReleases(ctx context.Context, artistID string) ([]Album, error)
}

// ReleaseCheck is what the last check of a followed artist found.
type ReleaseCheck struct {
	At     int64 // unix s
	Albums []Album
	// New is when each release that came out since the first check showed
	// up, by album id.
	New map[string]int64
}

// PictureStore keeps the picture addresses of an online catalog's artists.
type PictureStore interface {
	// ArtistPicture is the address noted for an artist, "" for one noted
	// lately as having none; ok is false when nothing is known.
	ArtistPicture(ctx context.Context, library, id string) (url string, ok bool)
	// NotePictures notes addresses by artist id; "" is an artist without a
	// picture.
	NotePictures(ctx context.Context, library string, pictures map[string]string) error
	// ForgetPicture drops the artist's address if it is still url.
	ForgetPicture(ctx context.Context, library, id, url string) error
}

// ReleaseStore keeps the releases of followed artists.
type ReleaseStore interface {
	// Followed is the stored followed list of a library, nil while none is.
	Followed(ctx context.Context, library string) ([]string, error)
	SetFollowed(ctx context.Context, library string, ids []string) error
	// ReleaseChecks are the checked artists of a library, by artist id.
	ReleaseChecks(ctx context.Context, library string) (map[string]ReleaseCheck, error)
	// SeenReleases notes what an artist's page listed just now.
	SeenReleases(ctx context.Context, library, artistID string, albums []Album) error
	// StaleAfter is the age from which a check is read again when its
	// releases are shown; zero is never.
	StaleAfter() time.Duration
}

// HomeShelfPager reads the rest of a Home shelf that doesn't come whole: the
// cursor of a shelf names the next page, and an empty cursor on the page
// returned ends the list.
type HomeShelfPager interface {
	HomeShelfPage(ctx context.Context, id, cursor string) (Shelf, error)
}

// ShelfKindsFile keeps what a library learned about its shelves' headers; it
// goes with the library and its account.
func ShelfKindsFile(stateDir, library string) string {
	return filepath.Join(stateDir, "servers", library+".kinds.json")
}

// ConfigSyncFavorites is the library config key (bool, true when absent)
// that lets a sync write the server's favorites into the library.
const ConfigSyncFavorites = "syncFavorites"

// ConfigHideAI is the library config key (bool, true when absent) that hides
// AI-generated music from what the service suggests or finds.
const ConfigHideAI = "hideAI"

// ConfigPreferSongs is the library config key (bool, true when absent) that
// plays the song in place of a music video in radios.
const ConfigPreferSongs = "preferSongs"

// SongRadio is a source whose service links a music video to its song.
type SongRadio interface {
	// SetPreferSongs takes effect with the next radio and never blocks.
	SetPreferSongs(on bool)
}

// AIFilter is a source whose service labels AI-generated music, or that
// knows where it comes from. While hiding is on, what the service suggests or
// finds leaves out the artists and tracks it knows, each checked before it is
// returned; saved items, likes, playlists and pages opened directly stay whole.
type AIFilter interface {
	// SetHideAI turns hiding on or off. It takes effect with the next answer
	// and never blocks.
	SetHideAI(on bool)
	// LeaveOutAI checks tracks that are about to be shown or queued and
	// returns those it doesn't hide, waiting a moment at most.
	LeaveOutAI(ctx context.Context, tracks []Track) []Track
}

// AIMarker is an AIFilter that also says what it knows about the items a
// client shows while hiding is off, so the client can mark them. Neither call
// is part of an answer: nothing a user waits for runs through them.
type AIMarker interface {
	// MarkedAI answers from what is known, at once and without a request.
	// Unknown lists the track ids nobody has checked yet.
	MarkedAI(ctx context.Context, q AIQuery) AIVerdicts
	// CheckMarkedAI asks about the unknown tracks behind everything else,
	// waits for the answers (ctx bounds it) and returns what MarkedAI then says.
	CheckMarkedAI(ctx context.Context, q AIQuery) AIVerdicts
}

// AIQuery names tracks (with the artist and album they belong to) and artists
// a client shows.
type AIQuery struct {
	Tracks  []AITrack
	Artists []string
}

// AITrack is a track of an AIQuery.
type AITrack struct{ ID, ArtistID, AlbumID string }

// AIVerdicts are the ids of an AIQuery known as AI-generated, and the tracks
// still unchecked. All are empty while hiding is on: the items are left out
// of the answers then.
type AIVerdicts struct {
	Tracks, Artists, Unknown []string
}

type wholeKey struct{}

// WithWhole marks reads that must see everything the service lists: rules,
// downloads, saves and indexing, which act on an artist's songs whatever the
// option hides from the screen.
func WithWhole(ctx context.Context) context.Context {
	return context.WithValue(ctx, wholeKey{}, true)
}

// IsWhole says whether ctx comes from WithWhole.
func IsWhole(ctx context.Context) bool { return ctx.Value(wholeKey{}) != nil }

type seeAllKey struct{}

// WithSeeAll marks a Home shelf read that opens the shelf as a list of its
// own, "See all": a source that filters checks every track before answering.
func WithSeeAll(ctx context.Context) context.Context {
	return context.WithValue(ctx, seeAllKey{}, true)
}

// IsSeeAll says whether ctx comes from WithSeeAll.
func IsSeeAll(ctx context.Context) bool { return ctx.Value(seeAllKey{}) != nil }

type refreshKey struct{}

// WithRefresh marks a read of suggestions the user asked for again: a source
// asks its service rather than answer from what it kept.
func WithRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshKey{}, true)
}

// IsRefresh says whether ctx comes from WithRefresh.
func IsRefresh(ctx context.Context) bool { return ctx.Value(refreshKey{}) != nil }

// ConfigAnonymous is the library config key (bool, false when absent) of a
// session-based library used without an account: it makes no request with a
// session, has no sync, and keeps its favorites in the app.
const ConfigAnonymous = "anonymous"

// ConfigBrowserProfile is the config key (string) of the browser profile a session-based library signed in from; a pasted session has none.
const ConfigBrowserProfile = "browserProfile"

// ConfigSubfolders is a local library's config key (bool, true when absent):
// off, only the files directly in each folder are tracks.
const ConfigSubfolders = "subfolders"

// AccountChoice is one account a session can act as, such as an entry of
// YouTube Music's account switcher.
type AccountChoice struct {
	// ID names the choice to Libraries.SetAccount; it means nothing to the caller.
	ID     string `json:"id"`
	Name   string `json:"name"`
	Handle string `json:"handle,omitempty"`
	// Email is empty when the service doesn't give one.
	Email string `json:"email,omitempty"`
	// Photo is an https image address without its size suffix, which Cover takes as an id.
	Photo string `json:"photo,omitempty"`
	// Brand is an account that isn't the person's own Google account.
	Brand bool `json:"brand"`
	// Selected marks the account the library acts as now.
	Selected bool `json:"selected"`
	// Config is what the library stores when this choice is picked; a nil value removes the key.
	Config map[string]any `json:"-"`
	// Key is the account's own id, the same whatever its position in the session's list.
	Key string `json:"-"`
}

// AccountPicker is a session-based source whose session holds several
// accounts. Which one a library acts as is kept in its config.
type AccountPicker interface {
	Accounts(ctx context.Context) ([]AccountChoice, error)
	// SameAccount says whether two library configs act as the same account,
	// so two accounts that share a name still differ.
	SameAccount(a, b map[string]any) bool
}

// AccountShaper describes what the service answers when it lists the
// session's accounts, with every name, email, id and address left out. It is
// a diagnostic for dev builds.
type AccountShaper interface {
	AccountShape(ctx context.Context) string
}

// Shelf is a titled row of mixed items. Cursor, when set, asks for the next
// page of a shelf that has more (see HomeShelfPager).
type Shelf struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Items  []ShelfItem `json:"items"`
	Cursor string      `json:"cursor,omitempty"`
	// Kind names the shelf in every language and whatever its subject, so a
	// client can keep it. Empty when unknown; kinds may repeat.
	Kind string `json:"kind,omitempty"`
	// KindPending says Kind is empty while a read that may fill it is under way.
	KindPending bool `json:"kindPending,omitempty"`
	// KindUnknown says Kind is empty and nothing has looked the title up yet,
	// nor is about to.
	KindUnknown bool `json:"kindUnknown,omitempty"`
	// Strapline is the small line shown above the title.
	Strapline string `json:"strapline,omitempty"`
	// Unchecked says tracks were left in unchecked for AI labels; a client
	// doesn't keep such an answer to show again.
	Unchecked bool `json:"unchecked,omitempty"`
}

// ShelfItem holds one of its pointers, named by Type
// (track, album, playlist, artist).
type ShelfItem struct {
	Type     string    `json:"type"`
	Track    *Track    `json:"track,omitempty"`
	Album    *Album    `json:"album,omitempty"`
	Playlist *Playlist `json:"playlist,omitempty"`
	Artist   *Artist   `json:"artist,omitempty"`
}

// Recommendations is a source that suggests shelves for the account.
type Recommendations interface {
	Recommendations(ctx context.Context) ([]Shelf, error)
}

// Category is a mood or genre entry of an explore page; Color is #rrggbb or
// empty.
type Category struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// ExplorePage is a source's browse-without-a-query page.
type ExplorePage struct {
	Charts      []Shelf    `json:"charts"`
	NewReleases []Album    `json:"newReleases"`
	Moods       []Category `json:"moods"`
	Genres      []Category `json:"genres"`
}

// Explorer is a source with an explore page and category pages behind it.
type Explorer interface {
	Explore(ctx context.Context) (ExplorePage, error)
	ExploreCategory(ctx context.Context, id string) ([]Shelf, error)
}

// MaxRadioTracks caps the n of Radio.
const MaxRadioTracks = 100

// Radio is a source that builds an endless-style mix from a seed track.
type Radio interface {
	// Radio returns up to n tracks, the seed first.
	Radio(ctx context.Context, seedID string, n int) ([]Track, error)
}

// File formats of FormatStream.
const (
	FormatOpus = "opus"
	FormatAAC  = "aac"
)

// FormatStream is a source that can hand out a stream in a chosen audio
// format, for saving files. container names what the URL serves (webm, ogg,
// m4a, mp4). The URL carries credentials like StreamURL.
type FormatStream interface {
	FormatStreamURL(ctx context.Context, id, format string) (url, container string, err error)
}

// SecretCookies is the secret key of a session-based library: the cookie
// header of the signed-in browser session.
const SecretCookies = "cookies"

// SessionSpec says how to sign in to a session-based kind through a browser.
type SessionSpec struct {
	// SignInURL is opened in the user's browser.
	SignInURL string
	// LoginURL opens the login itself and ends on the service, for a browser
	// with no session yet; "" when SignInURL does.
	LoginURL string
	// Domains are the cookie domains to read from a browser profile.
	Domains []string
	// Required are the cookie names a signed-in profile holds.
	Required []string
	// Login are the cookie names that tell one sign-in from another. The
	// others rotate while the browser is used; when empty, Required.
	Login []string
	// DefaultName is the library name when none is given.
	DefaultName string
	// ShortName labels a library that keeps DefaultName where space is
	// short, like the navigation rail; empty uses DefaultName.
	ShortName string
	// SingleLibrary refuses a second library of the kind: the session is the
	// whole account, so another library would show the same music.
	SingleLibrary bool
	// Anonymous says a library of the kind can be used without a session
	// (ConfigAnonymous), with only what needs no account.
	Anonymous bool
	// AccountKeys are the config keys that pick one of a session's
	// accounts (see AccountPicker); a sign-in that names none clears them.
	AccountKeys []string
}

// SessionSignIn is a source that signs in with a browser session instead of
// a password. Session is callable on a source built without secrets.
type SessionSignIn interface {
	Session() SessionSpec
}

// Capability flags reported per library. The UI enables a feature only
// when its flag is listed. Names are part of the IPC protocol: never rename
// one, only add.
const (
	CapBrowse          = "browse"             // Browser: artists, albums, search
	CapCover           = "cover"              // CoverArt
	CapScan            = "scan"               // Scanner or CatalogSync
	CapPing            = "ping"               // Pinger
	CapPlaylists       = "playlists"          // Playlists: read server playlists
	CapPlaylistEdit    = "playlistEdit"       // PlaylistEditor: create, rename, add, remove
	CapPlaylistReorder = "playlistReorder"    // PlaylistReorderer
	CapPlaylistDelete  = "playlistDelete"     // PlaylistDeleter
	CapPlaylistCovers  = "playlistCovers"     // server playlists carry their own coverId
	CapPlaylistVisible = "playlistVisibility" // PlaylistVisibility
	CapPlaylistInvite  = "playlistInvite"     // PlaylistInviter
	CapRandomTracks    = "randomTracks"       // RandomTracks: track count + random batches for shuffle
	CapFavorites       = "favorites"          // Favorites: set and list hearts
	CapRatings         = "ratings"            // Ratings: 1–5 stars
	CapScrobble        = "scrobble"           // Scrobbler: plays reported to the server
	CapDetails         = "details"            // Detailer: file, format and tag facts for browse.details
	CapQuickConnect    = "quickConnect"       // QuickConnect: sign in with a code approved on another device
	CapWriteMarks      = "writeMarks"         // ratings and favorites can be written to the files (tagwrite.Files)
	CapLyrics          = "lyrics"             // ServerLyrics: the server serves lyrics for its tracks
	CapOnlineCatalog   = "onlineCatalog"      // OnlineCatalog: search and open items that aren't saved
	CapRecommendations = "recommendations"    // Recommendations: suggested shelves
	CapExplore         = "explore"            // Explorer: charts, new releases, moods, genres
	CapRadio           = "radio"              // Radio: a mix from a seed track
	CapSaveFiles       = "saveFiles"          // FormatStream or OriginalFile: tracks can be saved as files
	CapSaveFormat      = "saveFormat"         // FormatStream: the format of saved files can be chosen
	CapCatalogPages    = "catalogPages"       // CatalogPager: paged catalog search per kind
	CapArtistReleases  = "artistReleases"     // ArtistReleases: all albums, singles and EPs of an artist
	CapHomeShelves     = "homeShelves"        // HomeShelves: Home shelves built one by one
	CapArtistSongs     = "artistSongs"        // ArtistSongs: all songs of an artist, paged
	CapSubscribe       = "subscribe"          // an artist's heart follows it on the service's account
	CapShareLinks      = "shareLinks"         // ShareLinks: items have public web addresses
	CapReportPlays     = "reportPlays"        // PlayReporter: the service can be told what was heard
	CapFolders         = "folders"            // FolderBrowser: browse by the folders of files
)

// Capabilities names what src can do: the optional interfaces it
// implements, adjusted by its CapabilityFilter.
func Capabilities(src Source) []string {
	checks := []struct {
		name string
		ok   bool
	}{
		{CapBrowse, is[Browser](src)},
		{CapCover, is[CoverArt](src)},
		{CapScan, is[Scanner](src) || is[CatalogSync](src)},
		{CapPing, is[Pinger](src)},
		{CapPlaylists, is[Playlists](src)},
		{CapPlaylistEdit, is[PlaylistEditor](src)},
		{CapPlaylistReorder, is[PlaylistReorderer](src)},
		{CapPlaylistDelete, is[PlaylistDeleter](src)},
		{CapPlaylistVisible, is[PlaylistVisibility](src)},
		{CapPlaylistInvite, is[PlaylistInviter](src)},
		{CapRandomTracks, is[RandomTracks](src)},
		{CapFavorites, is[Favorites](src)},
		{CapRatings, is[Ratings](src)},
		{CapScrobble, is[Scrobbler](src)},
		{CapDetails, is[Detailer](src)},
		{CapQuickConnect, is[QuickConnect](src)},
		{CapLyrics, is[ServerLyrics](src)},
		{CapOnlineCatalog, is[OnlineCatalog](src)},
		{CapRecommendations, is[Recommendations](src)},
		{CapExplore, is[Explorer](src)},
		{CapRadio, is[Radio](src)},
		{CapSaveFiles, CanSave(src)},
		{CapSaveFormat, is[FormatStream](src)},
		{CapCatalogPages, is[CatalogPager](src)},
		{CapArtistReleases, is[ArtistReleases](src)},
		{CapHomeShelves, is[HomeShelves](src)},
		{CapArtistSongs, is[ArtistSongs](src)},
		{CapShareLinks, is[ShareLinks](src)},
		{CapReportPlays, is[PlayReporter](src)},
		{CapFolders, is[FolderBrowser](src)},
		{CapPlayQueue, is[QueueStore](src)},
	}
	caps := []string{}
	for _, c := range checks {
		if c.ok {
			caps = append(caps, c.name)
		}
	}
	if f, ok := src.(CapabilityFilter); ok {
		caps = f.FilterCapabilities(caps)
	}
	return caps
}

func is[T any](src Source) bool {
	_, ok := src.(T)
	return ok
}

// ErrNoSecret is a Secrets.Get for a key that isn't stored, as opposed to a
// keyring that can't be read.
var ErrNoSecret = errors.New("not stored")

// Secrets stores credentials per library.
type Secrets interface {
	Get(libraryID, key string) (string, error)
	Set(libraryID, key, value string) error
	Delete(libraryID string) error
}

// KeyDeleter is a Secrets that can remove one key of a library.
type KeyDeleter interface {
	DeleteKey(libraryID, key string) error
}

// Env is what a factory may use to build a source.
type Env struct {
	Secrets  Secrets
	CacheDir string
	// StateDir keeps what must outlast a restart, "" for nothing.
	StateDir string
	// Meter measures loudness of local files; it may be unavailable.
	Meter *loudness.Meter
	// Version is the app version, for servers that want to know the client.
	Version string
	// Metered says whether the connection is metered; background downloads
	// wait then. Nil means never.
	Metered func() bool
	// Releases keeps what was found on followed artists' pages; nil keeps
	// nothing.
	Releases ReleaseStore
	// Pictures keeps the artists' picture addresses; nil keeps nothing.
	Pictures PictureStore
	// Saved says whether a track is in favorites or a playlist of the app,
	// which no filter may hide. Nil knows none.
	Saved func(library, trackID string) bool
	// Stored says whether the app holds songs of a library. Nil means it does.
	Stored func(library string) bool
	// AIChecks says whether the list of AI artists and the labels of tracks
	// may be asked for. Nil means yes.
	AIChecks func() bool
}

// Emptiable is optional: a server that can be without its music for a while.
type Emptiable interface {
	// Empty says that the server was last seen without it. It must not block.
	Empty() bool
}

type Factory func(lib Library, env Env) (Source, error)

// Registry maps a kind to its factory. A new kind is one entry.
type Registry map[string]Factory

func (r Registry) Build(lib Library, env Env) (Source, error) {
	f, ok := r[lib.Kind]
	if !ok {
		return nil, fmt.Errorf("unknown source kind %q", lib.Kind)
	}
	return f(lib, env)
}

func (r Registry) Kinds() []string {
	kinds := make([]string, 0, len(r))
	for k := range r {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}

// Date is a time from a tag or a server, in unix seconds: 0, no date, before
// 1970 and more than a day ahead, so it can't hold the top of a list.
func Date(unix int64) int64 {
	if unix < 0 || unix > time.Now().Unix()+24*3600 {
		return 0
	}
	return unix
}

// Clean makes text from tags or a server safe to store and show: no control
// characters, bounded length.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > maxTextLen {
		s = strings.ToValidUTF8(s[:maxTextLen], "")
	}
	return s
}

// Undated is a source that dates neither what was added to it nor to its
// playlists; the library notes when each first showed up.
type Undated interface {
	Undated()
}
