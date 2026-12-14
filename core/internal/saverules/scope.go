package saverules

import (
	"context"
	"errors"

	"github.com/Conava/dux-player/core/internal/source"
)

// scope lists the tracks a rule covers. A failure anywhere fails the whole
// list.
func (r *Runner) scope(ctx context.Context, rule Rule) ([]source.Track, error) {
	if err := r.saver(ctx, rule.Library); err != nil {
		return nil, err
	}
	var tracks []source.Track
	var err error
	switch rule.Kind {
	case KindPlaylist:
		tracks, err = r.playlistTracks(ctx, rule)
	case KindFavorites:
		tracks, err = r.favoriteTracks(ctx, rule.Library)
	case KindAlbum:
		var b source.Browser
		if b, err = r.cfg.Libraries.Browser(ctx, rule.Library); err == nil {
			var a source.Album
			a, err = b.Album(ctx, rule.ItemID)
			tracks = a.Tracks
		}
	case KindArtist, KindEverything:
		tracks, err = r.albumTracks(ctx, rule.Library, rule.ItemID, rule.Kind == KindEverything)
	}
	for i := range tracks {
		if tracks[i].Library == "" {
			tracks[i].Library = rule.Library
		}
	}
	return tracks, err
}

func (r *Runner) playlistTracks(ctx context.Context, rule Rule) ([]source.Track, error) {
	src, err := r.cfg.Libraries.Get(rule.Library)
	if err != nil {
		return nil, err
	}
	pls, ok := src.(source.Playlists)
	if !ok {
		return nil, errors.New("the library has no playlists")
	}
	p, err := pls.Playlist(ctx, rule.ItemID)
	return p.Tracks, err
}

// favoriteTracks are the favorite tracks and those of favorite albums.
func (r *Runner) favoriteTracks(ctx context.Context, lib string) ([]source.Track, error) {
	f, err := r.cfg.Libraries.FavoritesFor(lib)
	if err != nil {
		return nil, err
	}
	res, err := f.Favorites(ctx)
	if err != nil {
		return nil, err
	}
	out := res.Tracks
	if len(res.Albums) == 0 {
		return out, nil
	}
	b, err := r.cfg.Libraries.Browser(ctx, lib)
	if err != nil {
		return nil, err
	}
	for _, a := range res.Albums {
		full, err := b.Album(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, full.Tracks...)
	}
	return out, nil
}

// albumTracks lists an artist's tracks, or the whole library's, through the
// synced index when there is one.
func (r *Runner) albumTracks(ctx context.Context, lib, artistID string, all bool) ([]source.Track, error) {
	b, err := r.cfg.Libraries.Browser(ctx, lib)
	if err != nil {
		return nil, err
	}
	if pager, ok := b.(source.TrackPager); ok && all {
		return pageTracks(ctx, pager)
	}
	albums, err := b.Albums(ctx, artistID)
	if err != nil {
		return nil, err
	}
	var out []source.Track
	for _, a := range albums {
		full, err := b.Album(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, full.Tracks...)
	}
	return out, nil
}

func pageTracks(ctx context.Context, p source.TrackPager) ([]source.Track, error) {
	var out []source.Track
	for {
		page, err := p.TrackPage(ctx, source.TrackQuery{Offset: len(out), Limit: pageSize})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Tracks...)
		if len(page.Tracks) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}
