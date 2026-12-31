package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	// noteGather is how long pictures seen in passing are collected before
	// they are written together, maxNoted how many wait at most.
	noteGather = 200 * time.Millisecond
	maxNoted   = 500
	// maxPictureURL bounds an address from the network before it is stored.
	maxPictureURL = 2048
)

var (
	_ source.ArtistImager = (*Source)(nil)
	_ source.ArtistImager = (*anonymous)(nil)
)

// pictureRead is a search for an artist's picture that concurrent callers share.
type pictureRead struct {
	done chan struct{}
	path string
	err  error
}

// pictureKind is how a picture passed by.
type pictureKind int

const (
	// avatarPicture is what lists and search answers show of an artist.
	avatarPicture pictureKind = iota
	// bannerPicture heads an artist's page; it only fills a gap.
	bannerPicture
	// sameAgain is a noted address in use, noted again so the cap keeps it.
	sameAgain
)

type seenPicture struct {
	url  string
	kind pictureKind
}

// noteArtist remembers a picture that passes by. It is written later, off the
// request's path.
func (d *discovery) noteArtist(id, url string, kind pictureKind) {
	if d.pictures == nil || url == "" || len(url) > maxPictureURL || !catalogID(id) || !d.picturable(url) {
		return
	}
	d.noteMu.Lock()
	defer d.noteMu.Unlock()
	if _, waiting := d.noted[id]; waiting && kind != avatarPicture || len(d.noted) >= maxNoted {
		return
	}
	if d.noted == nil {
		d.noted = map[string]seenPicture{}
		if !d.work.Go(d.writeNoted) {
			d.noted = nil
			return
		}
	}
	d.noted[id] = seenPicture{url, kind}
}

// writeNoted writes what noteArtist collected and ends when nothing is left;
// d.noted is nil exactly while no writer runs.
func (d *discovery) writeNoted() {
	for {
		select {
		case <-time.After(noteGather):
		case <-d.work.Context().Done():
		}
		d.noteMu.Lock()
		batch := maps.Clone(d.noted)
		if len(batch) == 0 {
			d.noted = nil
			d.noteMu.Unlock()
			return
		}
		clear(d.noted)
		d.noteMu.Unlock()
		// Close waits for this, and what was seen is still written then.
		ctx, cancel := context.WithTimeout(context.Background(), closeWait)
		pictures := map[string]string{}
		for id, seen := range batch {
			noted, _ := d.pictures.ArtistPicture(ctx, d.library, id)
			if seen.kind == bannerPicture && noted != "" || seen.kind == sameAgain && noted != seen.url {
				continue
			}
			pictures[id] = seen.url
		}
		d.writePictures(ctx, pictures)
		cancel()
	}
}

func (d *discovery) writePictures(ctx context.Context, pictures map[string]string) {
	if d.pictures == nil {
		return
	}
	if err := d.pictures.NotePictures(ctx, d.library, pictures); err != nil {
		log.Debugf("artist pictures: %v", err)
	}
}

// ArtistImage implements source.ArtistImager with the picture noted for the
// artist, else the one on the artist's page.
func (s *Source) ArtistImage(ctx context.Context, id string) (string, error) {
	if !catalogID(id) {
		return "", fmt.Errorf("artist id: %w", source.ErrNotFound)
	}
	// The open page doesn't share a tile's read, which gives way and may be refused.
	key := id
	if source.PriorityOf(ctx) == source.PriorityForeground {
		key = "open " + id
	}
	s.picMu.Lock()
	r := s.picReads[key]
	if r == nil {
		r = &pictureRead{done: make(chan struct{})}
		if s.picReads == nil {
			s.picReads = map[string]*pictureRead{}
		}
		s.picReads[key] = r
		if !s.work.Go(func() { s.runPictureRead(ctx, key, id, r) }) {
			delete(s.picReads, key)
			r.err = errClosed
			close(r.done)
		}
	}
	s.picMu.Unlock()
	select {
	case <-r.done:
		return r.path, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// runPictureRead keeps the first caller's context values but not its
// cancellation, so one caller giving up doesn't fail the others.
func (s *Source) runPictureRead(ctx context.Context, key, id string, r *pictureRead) {
	ctx, done := s.work.Detach(ctx)
	defer done()
	// The page and the picture, each a call of its own.
	ctx, cancel := context.WithTimeout(ctx, 2*source.CallTimeout)
	defer cancel()
	r.path, r.err = s.readArtistImage(ctx, id)
	s.picMu.Lock()
	delete(s.picReads, key)
	s.picMu.Unlock()
	close(r.done)
}

// readArtistImage drops a noted address that is gone and reads the page for
// another. An artist without a picture is noted as such; source.ErrNotFound
// says there is none, any other error that it isn't known yet.
func (s *Source) readArtistImage(ctx context.Context, id string) (string, error) {
	dead := ""
	if s.pictures != nil {
		if u, ok := s.pictures.ArtistPicture(ctx, s.lib.ID, id); ok {
			if u == "" {
				return "", source.ErrNoCover
			}
			path, err := s.Cover(ctx, u, 0)
			if err == nil {
				s.noteArtist(id, u, sameAgain)
			}
			if !errors.Is(err, errGone) {
				return path, err
			}
			if err := s.pictures.ForgetPicture(ctx, s.lib.ID, id, u); err != nil {
				return "", err
			}
			dead = u
		}
	}
	u, kept := s.keptPicture(id, dead)
	if !kept {
		// While the service refuses the connection, only the open page asks.
		if s.StreamsWait() > 0 && source.PriorityOf(ctx) != source.PriorityForeground {
			return "", source.ErrRateLimited
		}
		var err error
		if u, err = s.pagePicture(givingWay(ctx), id); err != nil {
			return "", err
		}
	}
	path, err := "", error(source.ErrNoCover)
	if u != "" && u != dead {
		path, err = s.Cover(ctx, u, 0)
	}
	if errors.Is(err, source.ErrNotFound) {
		u = ""
	}
	s.fillGap(ctx, id, u)
	return path, err
}

// fillGap stores what a page said, unless an address has been noted.
func (s *Source) fillGap(ctx context.Context, id, url string) {
	if s.pictures == nil {
		return
	}
	if noted, ok := s.pictures.ArtistPicture(ctx, s.lib.ID, id); ok && noted != "" {
		return
	}
	s.writePictures(ctx, map[string]string{id: url})
}

// keptPicture is the picture of a page still kept, unless it is the dead one.
func (d *discovery) keptPicture(id, dead string) (string, bool) {
	v, ok := d.fresh("artist|" + id)
	page, isPage := v.(source.ArtistPage)
	if !ok || !isPage || dead != "" && page.Artist.CoverID == dead {
		return "", false
	}
	return page.Artist.CoverID, true
}

// tileWait is how long a tile's page read gives way to everything else before
// it queues with the background reads, so a long sync can't starve it.
const tileWait = 5 * time.Second

// givingWay lets a read nobody waits for go behind the others at first.
func givingWay(ctx context.Context) context.Context {
	if source.PriorityOf(ctx) == source.PriorityForeground {
		return ctx
	}
	since := time.Now()
	return source.WithPriorityFunc(ctx, func() source.Priority {
		if time.Since(since) < tileWait {
			return source.PriorityPrefetch
		}
		return source.PriorityBackground
	})
}

// pagePicture is the picture address on an artist's page, "" when the artist
// has none. The related artists' pictures are noted on the way.
func (d *discovery) pagePicture(ctx context.Context, id string) (string, error) {
	n, err := d.c.BrowseAnon(ctx, id, "")
	if err != nil {
		// A bad request can be passing; only a missing page says there is no artist.
		var he innertube.HTTPError
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			return "", nil
		}
		return "", err
	}
	h, name := artistHeader(n)
	if name == "" {
		return "", fmt.Errorf("artist %s: the page wasn't understood", id)
	}
	// A page without sections still has a header to read.
	_, _ = d.artistPage(id, n, false)
	return innertube.Thumbnail(h.Get("thumbnail")), nil
}
