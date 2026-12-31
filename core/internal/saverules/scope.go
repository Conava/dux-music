package saverules

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// scope lists what a rule covers. A failure anywhere fails the whole list.
func (r *Runner) scope(ctx context.Context, rule Rule) (source.Listing, error) {
	if err := r.saver(ctx, rule.Library); err != nil {
		return source.Listing{}, err
	}
	var tracks []source.Track
	var err error
	switch rule.Kind {
	case KindFavorites:
		tracks, err = r.favoriteTracks(ctx, rule.Library)
	case KindEverything:
		tracks, err = r.allTracks(ctx, rule.Library)
	default:
		return r.list(ctx, transfer.Ref{Library: rule.Library, Kind: rule.Kind, ID: rule.ItemID})
	}
	return source.Listing{Tracks: stamped(tracks, rule.Library)}, err
}

func stamped(tracks []source.Track, lib string) []source.Track {
	for i := range tracks {
		if tracks[i].Library == "" {
			tracks[i].Library = lib
		}
	}
	return tracks
}

// list lists the tracks of an item, through the synced index when there is one.
func (r *Runner) list(ctx context.Context, ref transfer.Ref) (source.Listing, error) {
	l, err := r.lister(ctx, ref.Library)
	if err != nil {
		return source.Listing{}, err
	}
	list, err := l.Item(ctx, ref.Kind, ref.ID)
	list.Tracks = stamped(list.Tracks, ref.Library)
	return list, err
}

func (r *Runner) lister(ctx context.Context, lib string) (source.Lister, error) {
	src, err := r.cfg.Libraries.Get(lib)
	if err != nil {
		return source.Lister{}, err
	}
	// Without an index the source lists itself, in its turn.
	b, _ := r.cfg.Libraries.Browser(ctx, lib)
	if !library.FromIndex(b) {
		b = nil
	}
	return source.Lister{Src: src, Browser: b, Turn: func(ctx context.Context, read func() error) error { return r.listTurn(ctx, lib, read) }}, nil
}

// favoriteTracks are the favorite tracks and those of favorite albums.
func (r *Runner) favoriteTracks(ctx context.Context, lib string) ([]source.Track, error) {
	f, err := r.cfg.Libraries.FavoritesFor(lib)
	if err != nil {
		return nil, err
	}
	var res source.SearchResult
	// The app's own hearts take no turn.
	err = r.readTurn(ctx, lib, r.cfg.Libraries.SyncFavorites(lib), func() (err error) { res, err = f.Favorites(ctx); return err })
	if err != nil || len(res.Albums) == 0 {
		return res.Tracks, err
	}
	b, err := r.cfg.Libraries.Browser(ctx, lib)
	if err != nil {
		return nil, err
	}
	more, err := r.albumTracks(ctx, lib, b, res.Albums)
	return append(res.Tracks, more...), err
}

// readTurn runs a read of a listing, in its turn when it asks the service.
func (r *Runner) readTurn(ctx context.Context, lib string, asks bool, read func() error) error {
	if !asks {
		return read()
	}
	return r.listTurn(ctx, lib, read)
}

// albumTracks lists the tracks of albums. One that fails starts the whole list
// over the next time, which only matters before a library's first sync.
func (r *Runner) albumTracks(ctx context.Context, lib string, b source.Browser, albums []source.Album) ([]source.Track, error) {
	var out []source.Track
	for _, a := range albums {
		var full source.Album
		err := r.readTurn(ctx, lib, !library.FromIndex(b), func() (err error) { full, err = b.Album(ctx, a.ID); return err })
		if err != nil {
			return nil, err
		}
		out = append(out, full.Tracks...)
	}
	return out, nil
}

// allTracks lists the whole library, through the synced index when there is
// one.
func (r *Runner) allTracks(ctx context.Context, lib string) ([]source.Track, error) {
	b, err := r.cfg.Libraries.Browser(ctx, lib)
	if err != nil {
		return nil, err
	}
	asks := !library.FromIndex(b)
	if pager, ok := b.(source.TrackPager); ok {
		return r.pageTracks(ctx, lib, pager, asks)
	}
	var albums []source.Album
	err = r.readTurn(ctx, lib, asks, func() (err error) { albums, err = b.Albums(ctx, ""); return err })
	if err != nil {
		return nil, err
	}
	return r.albumTracks(ctx, lib, b, albums)
}

func (r *Runner) pageTracks(ctx context.Context, lib string, p source.TrackPager, asks bool) ([]source.Track, error) {
	var out []source.Track
	for {
		var page source.TrackPage
		err := r.readTurn(ctx, lib, asks, func() (err error) {
			page, err = p.TrackPage(ctx, source.TrackQuery{Offset: len(out), Limit: pageSize})
			return err
		})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Tracks...)
		if len(page.Tracks) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}
