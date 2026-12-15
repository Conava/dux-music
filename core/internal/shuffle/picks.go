package shuffle

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/source"
)

// Picks is how a shuffle over whole libraries chooses.
type Picks struct {
	// Albums plays whole albums, in random order, instead of single tracks.
	Albums bool
}

// Feed hands out tracks until an empty result; Shuffler is one.
type Feed interface {
	Next(ctx context.Context, n int) ([]source.Track, error)
}

// Apply wraps a feed in these picks. album lists a track's album in order.
func (p Picks) Apply(feed Feed, album func(context.Context, source.Track) ([]source.Track, error)) Feed {
	if p.Albums {
		feed = &albumFeed{feed: feed, album: album, seen: map[string]bool{}}
	}
	return feed
}

// albumFeed turns each new track into its whole album, so a long album is
// as much more likely as it has more tracks.
type albumFeed struct {
	feed  Feed
	album func(context.Context, source.Track) ([]source.Track, error)
	seen  map[string]bool
}

// DropLibrary passes the drop on to the feed it wraps.
func (f *albumFeed) DropLibrary(lib string) {
	if d, ok := f.feed.(interface{ DropLibrary(string) }); ok {
		d.DropLibrary(lib)
	}
}

func (f *albumFeed) Next(ctx context.Context, n int) ([]source.Track, error) {
	var out []source.Track
	for len(out) < n {
		got, err := f.feed.Next(ctx, 1)
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		if len(got) == 0 {
			break
		}
		t := got[0]
		if t.AlbumID == "" || t.Album == source.UnknownAlbum {
			out = append(out, t)
			continue
		}
		key := t.Library + "\x00" + t.AlbumID
		if f.seen[key] {
			continue
		}
		f.seen[key] = true
		tracks, err := f.album(ctx, t)
		if err != nil || len(tracks) == 0 {
			log.Warnf("shuffle: album of %s: %v", t.Title, err)
			tracks = got
		}
		out = append(out, tracks...)
	}
	return out, nil
}
