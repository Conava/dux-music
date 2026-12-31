package library

import (
	"context"
	"fmt"
	mathrand "math/rand/v2"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/shuffle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Shuffle is what `dmusic shuffle` plays: either a fixed list (favorites,
// a playlist), shuffled whole, or a feed that draws over whole libraries as
// the queue runs.
type Shuffle struct {
	Tracks []source.Track
	Feed   player.Feed
	Origin player.Origin
}

// catalogTracks lets a library whose catalog is synced into the store, and
// that has no random batches of its own, take part in a shuffle.
type catalogTracks struct {
	store *Store
	id    string
}

func (c catalogTracks) TrackCount(ctx context.Context) (int, error) {
	return c.store.TrackCount(ctx, c.id)
}

func (c catalogTracks) RandomTracks(ctx context.Context, n int) ([]source.Track, error) {
	return c.store.RandomTracks(ctx, c.id, n)
}

// available says whether a library is on and can deliver right now: not
// down, signed out or failing to build.
func (m *Manager) available(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reasonLocked(id).Code == ""
}

// randomOf is where a shuffle over src's whole library draws from: the source
// itself, or the stored rows of a synced catalog. False when neither exists,
// as for a library without an account, one not synced yet, or one that is
// down or signed out (its tracks wouldn't play).
func (m *Manager) randomOf(ctx context.Context, src source.Source) (source.RandomTracks, bool) {
	if r, ok := src.(source.RandomTracks); ok {
		return r, true
	}
	id := src.Library().ID
	if !m.store.Synced(ctx, id) || !m.available(id) {
		return nil, false
	}
	if n, err := m.store.TrackCount(ctx, id); err != nil || n == 0 {
		return nil, false
	}
	return catalogTracks{m.store, id}, true
}

// pools turns libraries into weighted pools for the shuffler. Counting a
// server can take a request, so this runs outside the player loop.
func (m *Manager) pools(ctx context.Context, srcs []source.Source) []shuffle.Pool {
	var out []shuffle.Pool
	for _, src := range srcs {
		r, ok := m.randomOf(ctx, src)
		if !ok {
			continue
		}
		n, err := r.TrackCount(ctx)
		if err != nil {
			log.Warnf("track count of %s: %v", src.Library().Name, err)
			continue
		}
		out = append(out, shuffle.Pool{Library: src.Library().ID, Name: src.Library().Name, Total: n, Fetch: r.RandomTracks})
	}
	return out
}

// SetBlocked leaves what blocked says out of shuffles over whole libraries. Set
// it before the first one; blocked must not block.
func (m *Manager) SetBlocked(blocked func(source.Track) bool) { m.blocked = blocked }

// SetOwnPlaylists lets a shuffle by name find the playlists that belong to no
// library.
func (m *Manager) SetOwnPlaylists(p source.Playlists) { m.own.Store(&p) }

// unblockedFeed drops what is blocked from what its feed draws.
type unblockedFeed struct {
	feed    player.Feed
	blocked func(source.Track) bool
}

// emptyDraws is how many draws with nothing but blocked tracks end a feed.
const emptyDraws = 5

func (f *unblockedFeed) Next(ctx context.Context, n int) ([]source.Track, error) {
	for range emptyDraws {
		tracks, err := f.feed.Next(ctx, n)
		if err != nil || len(tracks) == 0 {
			return tracks, err
		}
		if tracks = slices.DeleteFunc(slices.Clone(tracks), f.blocked); len(tracks) > 0 {
			return tracks, nil
		}
	}
	return nil, nil
}

func (f *unblockedFeed) DropLibrary(lib string) {
	if d, ok := f.feed.(interface{ DropLibrary(string) }); ok {
		d.DropLibrary(lib)
	}
}

// unblock wraps a fed shuffle once blocks are known.
func (m *Manager) unblock(sh Shuffle) Shuffle {
	if sh.Feed != nil && m.blocked != nil {
		sh.Feed = &unblockedFeed{sh.Feed, m.blocked}
	}
	return sh
}

func newShuffler(p []shuffle.Pool) *shuffle.Shuffler {
	return shuffle.New(p, mathrand.New(mathrand.NewPCG(mathrand.Uint64(), mathrand.Uint64())))
}

// ShuffleSource resolves `dmusic shuffle`: every library's tracks, all
// favorites, one library, or one playlist by name.
func (m *Manager) ShuffleSource(ctx context.Context, from, name string) (Shuffle, error) {
	sh, err := m.shuffleSource(ctx, from, name)
	return m.unblock(sh), err
}

func (m *Manager) shuffleSource(ctx context.Context, from, name string) (Shuffle, error) {
	switch from {
	case "tracks":
		srcs, err := m.Working(ctx)
		if err != nil {
			return Shuffle{}, err
		}
		return Shuffle{Feed: newShuffler(m.pools(ctx, srcs)), Origin: player.Origin{Kind: "tracks", Name: "All tracks"}}, nil
	case "favorites":
		// Favorites are listed in full, so shuffling their union is already
		// uniform over all of them.
		f, err := m.Favorites(ctx)
		return Shuffle{Tracks: f.Tracks, Origin: player.Origin{Kind: "favorites", Name: "Favorites"}}, err
	case "library":
		src, err := m.Find(ctx, name)
		if err != nil {
			return Shuffle{}, err
		}
		if _, ok := m.randomOf(ctx, src); !ok {
			return Shuffle{}, fmt.Errorf("source %s can't be shuffled as a whole", src.Library().Name)
		}
		lib := src.Library()
		return Shuffle{Feed: newShuffler(m.pools(ctx, []source.Source{src})),
			Origin: player.Origin{Kind: "library", Library: lib.ID, ID: lib.ID, Name: lib.Name}}, nil
	case "playlist":
		srcs, err := m.Working(ctx)
		if err != nil {
			return Shuffle{}, err
		}
		var holders []source.Playlists
		for _, src := range srcs {
			if pls, ok := src.(source.Playlists); ok {
				holders = append(holders, pls)
			}
		}
		if own := m.own.Load(); own != nil {
			holders = append(holders, *own)
		}
		for _, pls := range holders {
			list, err := pls.Playlists(ctx)
			if err != nil {
				continue
			}
			for _, pl := range list {
				if strings.EqualFold(pl.Name, name) || pl.ID == name {
					full, err := pls.Playlist(ctx, pl.ID)
					return Shuffle{Tracks: full.Tracks, Origin: player.Origin{Kind: "playlist", Library: pl.Library, ID: pl.ID, Name: pl.Name}}, err
				}
			}
		}
		return Shuffle{}, fmt.Errorf("no playlist named %q", name)
	}
	return Shuffle{}, fmt.Errorf("shuffle what? tracks, favorites, library NAME or playlist NAME")
}

// PickSource is ShuffleSource over albums when albums is set: a shuffle over
// whole libraries then plays each album whole, in track order, and the origin
// says so for the queue.
func (m *Manager) PickSource(ctx context.Context, from, name string, albums bool) (Shuffle, error) {
	sh, err := m.shuffleSource(ctx, from, name)
	if err != nil || !albums {
		return m.unblock(sh), err
	}
	sh.Origin.Albums = true
	if sh.Feed == nil {
		return sh, nil
	}
	sh.Feed = shuffle.ByAlbum(sh.Feed, func(ctx context.Context, t source.Track) ([]source.Track, error) {
		b, err := m.Browser(ctx, t.Library)
		if err != nil {
			return nil, err
		}
		album, err := b.Album(ctx, t.AlbumID)
		return album.Tracks, err
	})
	return m.unblock(sh), nil
}
