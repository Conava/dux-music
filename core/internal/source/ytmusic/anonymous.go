package ytmusic

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// isAnonymous says whether a library is used without an account.
func isAnonymous(lib source.Library) bool {
	v, _ := lib.Config[source.ConfigAnonymous].(bool)
	return v
}

// accountFree is what a Source does without an account. Embedding it rather
// than the Source keeps every other method, and with it every other
// capability, out of an anonymous library.
type accountFree interface {
	source.Source
	source.PlayableStream
	source.CoverArt
	source.ArtistImager
	source.PublicCover
	source.Detailer
	source.ServerLyrics
	source.Loudness
	source.FormatStream
	source.DueStreams
	source.StreamGate
	source.PlaylistReader
	source.Links
	source.ShareLinks
	source.TrackBatch
	source.MusicVideos
	CatalogAlbum(ctx context.Context, id string) (source.Album, error)
	CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error)
	ReadPlaylist(ctx context.Context, id string, catalog bool) (source.Playlist, error)
	PlaylistFirst(ctx context.Context, id string, catalog bool, done func(source.Playlist, error)) (source.Playlist, error)
}

// anonymous is a YouTube Music library used without an account: search,
// artist, album and playlist pages, radio, Explore and playback. It has no
// saved library to sync, no playlists of its own and no way to follow an
// artist; hearts stay in the app. Its client carries no session.
type anonymous struct {
	accountFree
	*discovery
}

var (
	_ source.Pinger           = (*anonymous)(nil)
	_ source.CapabilityFilter = (*anonymous)(nil)
	_ source.OnlineCatalog    = (*anonymous)(nil)
	_ source.PlaylistPager    = (*anonymous)(nil)
	_ source.SearchSuggester  = (*anonymous)(nil)
	_ source.AIFilter         = (*anonymous)(nil)
	_ source.SongRadio        = (*anonymous)(nil)
	_ source.MusicVideos      = (*anonymous)(nil)
)

func newAnonymous(s *Source) *anonymous {
	return &anonymous{accountFree: s, discovery: s.discovery}
}

// Ping makes no request: there is no account to check, and a call that
// fails says so itself.
func (*anonymous) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{Type: serverType}, nil
}

// FilterCapabilities adds favorites: the manager keeps the hearts of a
// library without an account in the app.
func (*anonymous) FilterCapabilities(caps []string) []string {
	return append(caps, source.CapFavorites)
}
