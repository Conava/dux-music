package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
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
	errNoAnswer = source.CodeError{Code: "serverUnreachable", Message: "YouTube Music didn't answer"}
	errNoTracks = source.CodeError{Code: "noTracks", Message: "YouTube Music sent no tracks for this playlist"}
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
	limit := playlistLimit(id)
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
	return s.assemble(id, first, tracks, partial)
}

// assemble builds the playlist from its first page, for the header, and the
// tracks read so far.
func (s *Source) assemble(id string, first innertube.Node, tracks []source.Track, partial bool) (source.Playlist, error) {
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
	if !p.ReadOnly {
		for _, t := range tracks {
			s.inOwnPlaylist.Store(t.ID, true)
		}
	}
	return p, nil
}

// playlistLimit is how many tracks a playlist reads.
func playlistLimit(id string) int {
	if strings.HasPrefix(id, mixPrefix) && !strings.HasPrefix(id, editorialPrefix) {
		return maxMixTracks
	}
	return maxListItems
}

// CatalogPlaylist is any playlist of the catalog, saved or not, for a page
// that waits for it: what loaded in time counts.
func (s *Source) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	p, err := s.readPlaylist(ctx, id, catalogRestBudget)
	return p, noAnswer(err)
}

// ReadPlaylist is Playlist, or CatalogPlaylist with catalog, for a reply to a
// client: a complete read is kept for a few minutes and answers the next one.
// Syncs and rules call Playlist and CatalogPlaylist, which always read fresh.
func (s *Source) ReadPlaylist(ctx context.Context, id string, catalog bool) (source.Playlist, error) {
	if p, ok := s.keptPlaylist(id); ok {
		return p, nil
	}
	// A read in progress ends with the whole list kept: wait for it rather
	// than read the pages again. If it fails, read fresh.
	s.mu.Lock()
	f := s.playlistReads[id]
	s.mu.Unlock()
	if f != nil {
		f.boostNow()
		select {
		case <-f.end:
		case <-ctx.Done():
			return source.Playlist{}, ctx.Err()
		}
		if p, ok := s.keptPlaylist(id); ok {
			return p, nil
		}
	}
	gen := s.pagesGeneration()
	var p source.Playlist
	var err error
	if catalog {
		p, err = s.CatalogPlaylist(ctx, id)
	} else {
		p, err = s.Playlist(ctx, id)
	}
	if err == nil && !p.Partial {
		s.storePage(playlistKeyPrefix+id, withOwnTracks(p), gen)
	}
	return p, err
}

// noAnswer words the errors of a service that didn't answer in time.
func noAnswer(err error) error {
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, source.ErrNoConnection), errors.As(err, &op):
		return errNoAnswer
	}
	return err
}

func (s *Source) keptPlaylist(id string) (source.Playlist, bool) {
	v, ok := s.fresh(playlistKeyPrefix + id)
	p, isP := v.(source.Playlist)
	return withOwnTracks(p), ok && isP
}

// withOwnTracks gives p a copy of its track list. What the cache holds is
// shared, and callers (the save rules stamp the tracks) change what they get.
func withOwnTracks(p source.Playlist) source.Playlist {
	p.Tracks = slices.Clone(p.Tracks)
	return p
}

// playlistRestTimeout bounds the background read of the pages after the first.
const playlistRestTimeout = 2 * time.Minute

// maxRestWalks bounds the playlists whose later pages are read at once.
const maxRestWalks = 2

// playlistFlight is the read of one playlist that concurrent callers share.
type playlistFlight struct {
	ready chan struct{} // closed once first and err are set
	end   chan struct{} // closed when the read is over and its result kept
	// boost is closed when a caller waits for the whole list: the rest then
	// skips the queue for a slot and reads at foreground priority.
	boost     chan struct{}
	boosted   atomic.Bool
	boostOnce sync.Once
	first     source.Playlist
	err       error
	// dones wait for the rest of the playlist; guarded by Source.mu.
	dones []restWaiter
}

// restWaiter is a caller waiting to hear of the rest of a playlist. early says
// it was answered with a first page read before the flight began, so it also
// hears of a playlist that turned out to be whole or to fail on its first page.
type restWaiter struct {
	fn    func(source.Playlist, error)
	early bool
}

// boostNow makes the read urgent: someone waits for the whole list.
func (f *playlistFlight) boostNow() {
	f.boostOnce.Do(func() {
		f.boosted.Store(true)
		close(f.boost)
	})
}

// PlaylistFirst returns the playlist as soon as its first page is read. When
// more pages follow, the reply is Partial and they are read once per playlist,
// in the background and at background priority, whatever becomes of ctx: done
// is called with the whole playlist, or with the error that cut the read
// short. A complete playlist is kept for the next request. A prefetch (see
// source.PriorityPrefetch) reads the first page only and never calls done.
// catalog words a failure to answer for a page.
func (s *Source) PlaylistFirst(ctx context.Context, id string, catalog bool, done func(source.Playlist, error)) (source.Playlist, error) {
	if !checkBrowseID(id) {
		return source.Playlist{}, fmt.Errorf("playlist %q: %w", id, source.ErrNotFound)
	}
	if p, ok := s.keptPlaylist(id); ok {
		return p, nil
	}
	wrap := func(err error) error {
		err = notFoundErr(err, "playlist "+id)
		if catalog {
			err = noAnswer(err)
		}
		return err
	}
	if source.PriorityOf(ctx) == source.PriorityPrefetch {
		gen := s.pagesGeneration()
		p, err := s.firstPageOnly(ctx, id)
		switch {
		case err != nil:
		case p.Partial:
			s.storePrefetched(id, p, gen)
		default:
			s.storePage(playlistKeyPrefix+id, withOwnTracks(p), gen)
		}
		return p, wrap(err)
	}
	pre, early := s.prefetchedPlaylist(id)
	f, started := s.joinPlaylistRead(id, done, early)
	if started {
		read, done := s.work.Detach(ctx)
		run := func() {
			defer done()
			s.readPlaylistFlight(read, id, f)
		}
		if !s.work.Go(run) {
			run() // a closed library: the read is cancelled and ends at once
		}
		if early {
			// the first page a prefetch read answers at once; the rest follows
			return pre, nil
		}
	}
	select {
	case <-f.ready:
		if f.err != nil {
			return source.Playlist{}, wrap(f.err)
		}
		return withOwnTracks(f.first), nil
	case <-ctx.Done():
		return source.Playlist{}, ctx.Err()
	}
}

// joinPlaylistRead adds done to the read of id in progress, starting one
// (started) when there is none. early marks a done whose caller got its first
// page elsewhere, which only counts when it starts the read.
func (s *Source) joinPlaylistRead(id string, done func(source.Playlist, error), early bool) (f *playlistFlight, started bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f = s.playlistReads[id]
	if f == nil {
		f = &playlistFlight{ready: make(chan struct{}), end: make(chan struct{}), boost: make(chan struct{})}
		if s.playlistReads == nil {
			s.playlistReads = map[string]*playlistFlight{}
		}
		s.playlistReads[id] = f
		started = true
	}
	if done != nil {
		f.dones = append(f.dones, restWaiter{fn: done, early: early && started})
	}
	return f, started
}

// readPlaylistFlight reads the playlist for the callers of f: the first page
// at the priority ctx carries, the rest at background priority once one of the
// maxRestWalks slots is free.
func (s *Source) readPlaylistFlight(ctx context.Context, id string, f *playlistFlight) {
	gen := s.pagesGeneration()
	ctx, cancel := context.WithTimeout(ctx, playlistRestTimeout)
	defer cancel()
	var tracks []source.Track
	var head innertube.Node
	more, holding := false, false
	s.mu.Lock()
	if s.restSlots == nil {
		s.restSlots = make(chan struct{}, maxRestWalks)
	}
	slots := s.restSlots
	s.mu.Unlock()
	defer func() {
		if holding {
			<-slots
		}
	}()
	_, err := s.walkPages(ctx, "VL"+id, innertube.AuthOptional, playlistLimit(id), func(row innertube.Node) {
		if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok {
			tracks = append(tracks, s.fillTrack(lt))
		}
	}, func(first innertube.Node, hasMore bool) context.Context {
		head, more = first, hasMore
		p, err := s.assemble(id, first, slices.Clone(tracks), hasMore)
		f.first, f.err = p, err
		if err == nil && !hasMore {
			s.storePage(playlistKeyPrefix+id, withOwnTracks(p), gen)
		}
		if err != nil || !hasMore {
			// no rest to read: only a caller already told of one still waits
			s.endPlaylistRead(id, f, p, err, false)
		}
		close(f.ready)
		if err != nil || !hasMore {
			return nil
		}
		select {
		case slots <- struct{}{}:
			holding = true
		case <-f.boost:
		case <-ctx.Done():
			return ctx
		}
		return source.WithPriorityFunc(ctx, func() source.Priority {
			if f.boosted.Load() {
				return source.PriorityForeground
			}
			return source.PriorityBackground
		})
	})
	select {
	case <-f.ready:
	default: // the first page failed
		f.err = err
		s.endPlaylistRead(id, f, source.Playlist{}, err, false)
		close(f.ready)
		return
	}
	if !more || f.err != nil {
		return
	}
	var full source.Playlist
	if err == nil {
		full, err = s.assemble(id, head, tracks, false)
	}
	if err == nil {
		s.storePage(playlistKeyPrefix+id, full, gen)
	} else {
		log.Infof("ytmusic: playlist %s stops after %d tracks: %v", id, len(tracks), err)
		full = source.Playlist{}
	}
	s.endPlaylistRead(id, f, full, err, true)
}

// endPlaylistRead ends the read of id, whose result is kept by now, and tells
// the waiting callers: all of them, or with all false only those answered
// early.
func (s *Source) endPlaylistRead(id string, f *playlistFlight, full source.Playlist, err error, all bool) {
	s.mu.Lock()
	if s.playlistReads[id] == f {
		delete(s.playlistReads, id)
	}
	dones := f.dones
	f.dones = nil
	select {
	case <-f.end:
	default:
		close(f.end)
	}
	s.mu.Unlock()
	for _, d := range dones {
		if all || d.early {
			d.fn(full, err)
		}
	}
}

// firstPageOnly reads the first page of a playlist and stops there.
func (s *Source) firstPageOnly(ctx context.Context, id string) (source.Playlist, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var tracks []source.Track
	var out source.Playlist
	var outErr error
	got := false
	_, err := s.walkPages(ctx, "VL"+id, innertube.AuthOptional, playlistLimit(id), func(row innertube.Node) {
		if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok {
			tracks = append(tracks, s.fillTrack(lt))
		}
	}, func(first innertube.Node, more bool) context.Context {
		got = true
		out, outErr = s.assemble(id, first, tracks, more)
		return nil
	})
	if !got {
		return source.Playlist{}, err
	}
	return out, outErr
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
