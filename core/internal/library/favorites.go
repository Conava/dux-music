package library

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// FavoritesFor is where a library's hearts go and its favorites come from:
// the service with Sync favorites on, the index with it off, so the service
// never hears of a heart nor shows its likes.
func (m *Manager) FavoritesFor(id string) (source.Favorites, error) {
	if !m.SyncFavorites(id) {
		return localFavorites{m.store, id}, nil
	}
	src, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	f, ok := src.(source.Favorites)
	if !ok {
		return nil, errors.New("source " + id + " does not support favorites")
	}
	return f, nil
}

// favoritesOf is FavoritesFor for a source already in hand, which may be nil.
func (m *Manager) favoritesOf(id string, src source.Source) (source.Favorites, bool) {
	if !m.SyncFavorites(id) {
		return localFavorites{m.store, id}, true
	}
	f, ok := src.(source.Favorites)
	return f, ok
}

// localFavorites keeps a library's hearts in the index only.
type localFavorites struct {
	store *Store
	lib   string
}

func (l localFavorites) SetFavorite(ctx context.Context, kind, id string, favorite bool) error {
	return l.store.SetMark(ctx, l.lib, kind, id, &favorite, nil)
}

func (l localFavorites) Favorites(ctx context.Context) (source.SearchResult, error) {
	return l.store.Favorites(ctx, l.lib)
}

// Overlay fills live items with what the index holds: the app's hearts in
// place of the service's likes for libraries with Sync favorites off, and the
// library's date of a track that came without one. It changes the items in
// place, so a cached value must be copied first. Unknown types are left alone.
func (m *Manager) Overlay(ctx context.Context, v any) {
	m.mu.RLock()
	off := make(map[string]bool, len(m.syncOff))
	for id := range m.syncOff {
		off[id] = true
	}
	m.mu.RUnlock()
	o := favoriteOverlay{off: off, items: map[overlayKey]map[string][]*bool{}, undated: map[string]map[string][]*source.Track{}}
	o.add(v)
	o.apply(ctx, m.store)
}

type overlayKey struct{ lib, kind string }

// favoriteOverlay gathers the Favorite fields to set, by library, kind and id,
// so each library and kind costs one query.
type favoriteOverlay struct {
	off   map[string]bool
	items map[overlayKey]map[string][]*bool
	// undated are the tracks without a date, by library and id.
	undated map[string]map[string][]*source.Track
}

func (o *favoriteOverlay) add(v any) {
	switch v := v.(type) {
	case *source.Track:
		o.track(v, "")
	case []source.Track:
		o.tracks(v, "")
	case *[]source.Track:
		o.tracks(*v, "")
	case *source.Album:
		o.album(v)
	case []source.Album:
		o.albums(v)
	case *[]source.Album:
		o.albums(*v)
	case *source.Artist:
		o.artist(v)
	case []source.Artist:
		o.artists(v)
	case *[]source.Artist:
		o.artists(*v)
	case *source.Playlist:
		o.playlist(v)
	case *source.SearchResult:
		o.tracks(v.Tracks, "")
		o.albums(v.Albums)
		o.artists(v.Artists)
	case *source.CatalogResult:
		o.tracks(v.Tracks, "")
		o.albums(v.Albums)
		o.artists(v.Artists)
		o.playlists(v.Playlists)
	case *source.CatalogPage:
		o.tracks(v.Tracks, "")
		o.albums(v.Albums)
		o.artists(v.Artists)
		o.playlists(v.Playlists)
	case *source.ArtistPage:
		o.artist(&v.Artist)
		o.tracks(v.TopTracks, v.Artist.Library)
		for i := range v.Sections {
			o.albums(v.Sections[i].Albums)
		}
		o.artists(v.Related)
	case *source.TrackPage:
		o.tracks(v.Tracks, "")
	case *[]source.Shelf:
		for _, s := range *v {
			for _, it := range s.Items {
				o.shelfItem(it)
			}
		}
	}
}

// mark notes a Favorite field; lib is the item's library, or the one of what
// holds it when the item names none.
func (o *favoriteOverlay) mark(lib, kind, id string, favorite *bool) {
	if !o.off[lib] || id == "" {
		return
	}
	k := overlayKey{lib, kind}
	if o.items[k] == nil {
		o.items[k] = map[string][]*bool{}
	}
	o.items[k][id] = append(o.items[k][id], favorite)
}

func orLibrary(lib, holder string) string {
	if lib == "" {
		return holder
	}
	return lib
}

func (o *favoriteOverlay) track(t *source.Track, holder string) {
	lib := orLibrary(t.Library, holder)
	o.mark(lib, source.ItemTrack, t.ID, &t.Favorite)
	if t.Added == 0 && lib != "" && t.ID != "" {
		if o.undated[lib] == nil {
			o.undated[lib] = map[string][]*source.Track{}
		}
		o.undated[lib][t.ID] = append(o.undated[lib][t.ID], t)
	}
}

func (o *favoriteOverlay) tracks(ts []source.Track, holder string) {
	for i := range ts {
		o.track(&ts[i], holder)
	}
}

func (o *favoriteOverlay) album(a *source.Album) {
	o.mark(a.Library, source.ItemAlbum, a.ID, &a.Favorite)
	o.tracks(a.Tracks, a.Library)
}

func (o *favoriteOverlay) albums(as []source.Album) {
	for i := range as {
		o.album(&as[i])
	}
}

func (o *favoriteOverlay) artist(a *source.Artist) {
	o.mark(a.Library, source.ItemArtist, a.ID, &a.Favorite)
}

func (o *favoriteOverlay) artists(as []source.Artist) {
	for i := range as {
		o.artist(&as[i])
	}
}

func (o *favoriteOverlay) playlist(p *source.Playlist) {
	o.tracks(p.Tracks, p.Library)
}

func (o *favoriteOverlay) playlists(ps []source.Playlist) {
	for i := range ps {
		o.playlist(&ps[i])
	}
}

func (o *favoriteOverlay) shelfItem(it source.ShelfItem) {
	switch {
	case it.Track != nil:
		o.track(it.Track, "")
	case it.Album != nil:
		o.album(it.Album)
	case it.Artist != nil:
		o.artist(it.Artist)
	case it.Playlist != nil:
		o.playlist(it.Playlist)
	}
}

// apply sets every noted field from the index. Marks that can't be read show
// as no heart, never as the service's like.
func (o *favoriteOverlay) apply(ctx context.Context, store *Store) {
	for lib, byID := range o.undated {
		dates, err := store.addedDates(ctx, lib, slices.Collect(maps.Keys(byID)))
		if err != nil {
			log.Warnf("library %s: read dates: %v", lib, err)
		}
		for id, tracks := range byID {
			for _, t := range tracks {
				t.Added, t.AddedSeen = dates[id].at, dates[id].seen
			}
		}
	}
	for k, byID := range o.items {
		ids := make([]string, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		hearts, err := store.FavoriteMarks(ctx, k.lib, k.kind, ids)
		if err != nil {
			log.Warnf("library %s: read favorites: %v", k.lib, err)
		}
		for id, fields := range byID {
			for _, f := range fields {
				*f = hearts[id]
			}
		}
	}
}
