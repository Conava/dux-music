package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/innertube"
)

// idLikedMusic and idEpisodes are the account's own lists that the library
// shows elsewhere: Liked Music is the favorites.
const (
	idLikedMusic = "LM"
	idEpisodes   = "SE"
)

const (
	// Lists the service puts together start with mixPrefix. Its editorial
	// playlists do too, but those end; a mix can name a next page forever.
	mixPrefix       = "RD"
	editorialPrefix = "RDCLAK"
	maxMixTracks    = 100
	// catalogRestBudget bounds the pages after the first of a playlist that
	// a page waits for.
	catalogRestBudget = 10 * time.Second
)

// What a playlist page shows when nothing loads, worded by the UI.
var (
	errNoAnswer    = source.CodeError{Code: "serverUnreachable", Message: "YouTube Music didn't answer"}
	errRateLimited = source.CodeError{Code: "rateLimited", Message: innertube.ErrRateLimited.Error()}
	errNoTracks    = source.CodeError{Code: "noTracks", Message: "YouTube Music sent no tracks for this playlist"}
)

// Playlists lists the playlists of the account's library. Own playlists can be
// edited, saved ones of other people are read-only.
func (s *Source) Playlists(ctx context.Context) ([]source.Playlist, error) {
	me, err := s.accountName(ctx)
	if err != nil {
		return nil, err
	}
	var out []source.Playlist
	_, err = s.walkRows(ctx, browsePlaylists, innertube.AuthRequired, maxListItems, func(row innertube.Node) {
		it, ok := innertube.ItemFromTwoRow(row.Get("musicTwoRowItemRenderer"))
		if !ok || it.Kind != innertube.ItemPlaylist || it.Playlist.ID == idLikedMusic || it.Playlist.ID == idEpisodes || !checkBrowseID(it.Playlist.ID) {
			return
		}
		p := it.Playlist
		p.Library = s.lib.ID
		p.ReadOnly = p.Owner != me
		out = append(out, p)
	})
	return out, err
}

// Playlist reads a playlist with all its tracks, up to the per-list cap. A
// mix has no fixed end, so syncs and rules too take its first maxMixTracks.
func (s *Source) Playlist(ctx context.Context, id string) (source.Playlist, error) {
	return s.readPlaylist(ctx, id, 0)
}

// readPlaylist reads a playlist. With a restBudget the pages after the first
// get that long, and a failure among them gives the tracks read so far.
func (s *Source) readPlaylist(ctx context.Context, id string, restBudget time.Duration) (source.Playlist, error) {
	if !checkBrowseID(id) {
		return source.Playlist{}, fmt.Errorf("playlist %q: %w", id, source.ErrNotFound)
	}
	limit := maxListItems
	if strings.HasPrefix(id, mixPrefix) && !strings.HasPrefix(id, editorialPrefix) {
		limit = maxMixTracks
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var rest *time.Timer
	var tracks []source.Track
	first, err := s.walkRows(ctx, "VL"+id, innertube.AuthOptional, limit, func(row innertube.Node) {
		if restBudget > 0 && rest == nil {
			rest = time.AfterFunc(restBudget, cancel)
		}
		if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok {
			tracks = append(tracks, s.fillTrack(lt))
		}
	})
	if rest != nil {
		rest.Stop()
	}
	partial := err != nil && restBudget > 0 && len(tracks) > 0
	if err != nil && !partial {
		return source.Playlist{}, notFoundErr(err, "playlist "+id)
	}
	if partial {
		log.Infof("ytmusic: playlist %s stops after %d tracks: %v", id, len(tracks), err)
	}
	p := source.Playlist{Library: s.lib.ID, ID: id, Tracks: tracks, TrackCount: len(tracks), ReadOnly: true, Partial: partial}
	for _, t := range tracks {
		p.Duration += t.Duration
	}
	hdr := first.First("musicEditablePlaylistDetailHeaderRenderer")
	if hdr.Has() {
		p.ReadOnly = false
		p.Owner = s.cachedAccount()
		hdr = hdr.Get("header")
	} else {
		hdr = first
	}
	hdr = hdr.First("musicResponsiveHeaderRenderer")
	if !hdr.Has() {
		hdr = first.First("musicDetailHeaderRenderer")
	}
	p.Name = source.Clean(hdr.Get("title").Runs())
	if p.Name == "" && len(tracks) == 0 {
		return source.Playlist{}, fmt.Errorf("playlist %s: %w", id, source.ErrNotFound)
	}
	// a mix is never empty; as a list it would make an offline rule drop its copies
	if len(tracks) == 0 && strings.HasPrefix(id, mixPrefix) {
		return source.Playlist{}, errNoTracks
	}
	p.CoverID = innertube.Thumbnail(hdr.Get("thumbnail"))
	if p.Owner == "" {
		p.Owner = source.Clean(firstText(hdr.Get("straplineTextOne").Runs(), hdr.Get("facepile", "avatarStackViewModel", "text", "content").Str()))
	}
	s.remember(tracks)
	return p, nil
}

// CatalogPlaylist is any playlist of the catalog, saved or not, for a page
// that waits for it: what loaded in time counts.
func (s *Source) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	p, err := s.readPlaylist(ctx, id, catalogRestBudget)
	var op *net.OpError
	switch {
	case errors.Is(err, innertube.ErrRateLimited):
		return p, errRateLimited
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &op):
		return p, errNoAnswer
	}
	return p, err
}

func (s *Source) cachedAccount() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account
}

func firstText(vals ...string) string {
	if i := slices.IndexFunc(vals, func(v string) bool { return v != "" }); i >= 0 {
		return vals[i]
	}
	return ""
}
