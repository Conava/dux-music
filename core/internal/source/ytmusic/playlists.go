package ytmusic

import (
	"context"
	"fmt"
	"slices"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/innertube"
)

// idLikedMusic and idEpisodes are the account's own lists that the library
// shows elsewhere: Liked Music is the favorites.
const (
	idLikedMusic = "LM"
	idEpisodes   = "SE"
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

// Playlist reads a playlist with all its tracks, up to the per-list cap.
func (s *Source) Playlist(ctx context.Context, id string) (source.Playlist, error) {
	if !checkBrowseID(id) {
		return source.Playlist{}, fmt.Errorf("playlist %q: %w", id, source.ErrNotFound)
	}
	tracks, first, err := s.readTracks(ctx, "VL"+id, innertube.AuthOptional)
	if err != nil {
		return source.Playlist{}, notFoundErr(err, "playlist "+id)
	}
	p := source.Playlist{Library: s.lib.ID, ID: id, Tracks: tracks, TrackCount: len(tracks), ReadOnly: true}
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
	p.CoverID = innertube.Thumbnail(hdr.Get("thumbnail"))
	if p.Owner == "" {
		p.Owner = source.Clean(firstText(hdr.Get("straplineTextOne").Runs(), hdr.Get("facepile", "avatarStackViewModel", "text", "content").Str()))
	}
	s.remember(tracks)
	return p, nil
}

// CatalogPlaylist is any playlist of the catalog, saved or not.
func (s *Source) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	return s.Playlist(ctx, id)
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
