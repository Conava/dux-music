package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// PlaylistReader reads one playlist by its id, to its end or not at all.
type PlaylistReader interface {
	Playlist(ctx context.Context, id string) (Playlist, error)
}

// OriginalFile is a source that stores its tracks as files and hands them out
// unchanged. suffix is the server's word for the file's type and may be
// anything. The URL carries credentials like StreamURL.
type OriginalFile interface {
	OriginalFileURL(ctx context.Context, id string) (url, suffix string, err error)
}

// CanSave says whether the tracks of src can be saved as files.
func CanSave(src Source) bool { return is[FormatStream](src) || is[OriginalFile](src) }

// ItemPlaylist is the kind of a playlist, next to the Item kinds that take
// favorites.
const ItemPlaylist = "playlist"

// CanList says whether src can list the tracks of an item of kind.
func CanList(src Source, kind string) bool {
	switch kind {
	case ItemTrack:
		return true
	case ItemAlbum, ItemArtist:
		return is[Browser](src) || is[OnlineCatalog](src)
	case ItemPlaylist:
		return is[PlaylistReader](src) || is[OnlineCatalog](src)
	}
	return false
}

// Lister lists the whole of an album, a playlist or an artist, saved in the
// library or not. A failure anywhere fails the list, so that a cut-short one
// never passes for the item.
type Lister struct {
	Src Source
	// Browser lists the saved library; nil is Src itself when it can.
	Browser Browser
	// Turn runs one read of the service when it may be made; nil makes it at
	// once.
	Turn func(ctx context.Context, read func() error) error
}

func (l Lister) browser() Browser {
	if l.Browser != nil {
		return l.Browser
	}
	b, _ := l.Src.(Browser)
	return b
}

func inTurn[T any](ctx context.Context, l Lister, read func() (T, error)) (T, error) {
	if l.Turn == nil {
		return read()
	}
	var v T
	err := l.Turn(ctx, func() error {
		var err error
		v, err = read()
		return err
	})
	return v, err
}

// LimitedSongs is an ArtistSongs that doesn't list every song of an artist who
// has too many.
type LimitedSongs interface {
	// ArtistSongsLimited says whether the list read last was cut off.
	ArtistSongsLimited(artistID string) bool
}

// Listing is what an item holds.
type Listing struct {
	Tracks []Track
	// Name is the item's, "" when unknown.
	Name string
	// Limited says that the service has more tracks than it lists.
	Limited bool
}

// Item lists the tracks of an item.
func (l Lister) Item(ctx context.Context, kind, id string) (Listing, error) {
	switch kind {
	case ItemAlbum:
		a, err := l.album(ctx, id)
		return Listing{Tracks: a.Tracks, Name: Clean(a.Name)}, err
	case ItemPlaylist:
		p, err := l.playlist(ctx, id)
		return Listing{Tracks: p.Tracks, Name: Clean(p.Name)}, err
	case ItemArtist:
		return l.artist(ctx, id)
	}
	return Listing{}, fmt.Errorf("a %s has no list of tracks", kind)
}

// errNoTracks is a catalog item that came without tracks. No album or artist
// there is empty, and taken for one it would make a rule drop its copies.
var errNoTracks = CodeError{"noTracks", "the service sent no tracks"}

// album prefers the catalog: the saved library may hold only some of an
// album's tracks.
func (l Lister) album(ctx context.Context, id string) (Album, error) {
	if c, ok := l.Src.(OnlineCatalog); ok {
		a, err := inTurn(ctx, l, func() (Album, error) { return c.CatalogAlbum(ctx, id) })
		if err == nil && len(a.Tracks) == 0 {
			err = errNoTracks
		}
		return a, err
	}
	b := l.browser()
	if b == nil {
		return Album{}, ErrUnsupported
	}
	return b.Album(ctx, id)
}

func (l Lister) playlist(ctx context.Context, id string) (Playlist, error) {
	if r, ok := l.Src.(PlaylistReader); ok {
		return inTurn(ctx, l, func() (Playlist, error) { return r.Playlist(ctx, id) })
	}
	c, ok := l.Src.(OnlineCatalog)
	if !ok {
		return Playlist{}, ErrUnsupported
	}
	p, err := inTurn(ctx, l, func() (Playlist, error) { return c.CatalogPlaylist(ctx, id) })
	if err == nil && p.Partial {
		return Playlist{}, fmt.Errorf("the playlist didn't load to its end: %w", ErrTimedOut)
	}
	return p, err
}

// artist lists the tracks of the saved albums, then the artist's other songs.
func (l Lister) artist(ctx context.Context, id string) (Listing, error) {
	// Rules, downloads and saves act on everything the artist has, whatever
	// a filter hides from the screen.
	ctx = WithWhole(ctx)
	c, online := l.Src.(OnlineCatalog)
	var out []Track
	name := ""
	if b := l.browser(); b != nil {
		own := l
		if l.Browser != nil {
			own.Turn = nil // the index asks nothing of the service
		}
		albums, err := inTurn(ctx, own, func() ([]Album, error) { return b.Albums(ctx, id) })
		if err != nil && (!online || !errors.Is(err, ErrNotFound)) {
			return Listing{}, err
		}
		for _, a := range albums {
			full, err := inTurn(ctx, own, func() (Album, error) { return b.Album(ctx, a.ID) })
			if err != nil {
				return Listing{}, err
			}
			out = append(out, full.Tracks...)
			if name == "" && a.ArtistID == id {
				name = a.Artist
			}
		}
	}
	if !online {
		return Listing{Tracks: out, Name: Clean(name)}, nil
	}
	page, err := inTurn(ctx, l, func() (ArtistPage, error) { return c.CatalogArtist(ctx, id) })
	if err != nil {
		return Listing{}, err
	}
	songs, limited, err := l.catalogSongs(ctx, c, id, page)
	if err == nil && len(songs) == 0 {
		err = errNoTracks
	}
	if err != nil {
		return Listing{}, err
	}
	return Listing{withOthers(out, songs), Clean(page.Artist.Name), limited}, nil
}

// maxSongsPage asks for an artist's whole list in one page.
const maxSongsPage = 10_000

// catalogSongs is everything the catalog has of an artist: the list of all
// songs, or without one the top songs and the releases.
func (l Lister) catalogSongs(ctx context.Context, c OnlineCatalog, id string, page ArtistPage) (_ []Track, limited bool, _ error) {
	var out []Track
	if s, ok := l.Src.(ArtistSongs); ok && page.SongsID != "" {
		type part struct {
			songs []Track
			next  int
		}
		for at := 0; at >= 0; {
			p, err := inTurn(ctx, l, func() (part, error) {
				songs, next, err := s.CatalogArtistSongs(ctx, id, SortPlays, at, maxSongsPage)
				return part{songs, next}, err
			})
			if err != nil {
				return nil, false, err
			}
			out = append(out, p.songs...)
			if p.next <= at {
				break
			}
			at = p.next
		}
		if f, ok := l.Src.(LimitedSongs); ok {
			limited = f.ArtistSongsLimited(id)
		}
		return out, limited, nil
	}
	out = slices.Clone(page.TopTracks)
	var albums []Album
	if r, ok := l.Src.(ArtistReleases); ok {
		var err error
		if albums, err = inTurn(ctx, l, func() ([]Album, error) { return r.CatalogArtistReleases(ctx, id, SortNewest) }); err != nil {
			return nil, false, err
		}
	} else {
		for _, sec := range page.Sections {
			albums = append(albums, sec.Albums...)
		}
	}
	for _, a := range albums {
		full, err := l.album(ctx, a.ID)
		if errors.Is(err, errNoTracks) {
			continue // none of it can be played
		}
		if err != nil {
			return nil, false, err
		}
		out = withOthers(out, full.Tracks)
	}
	return out, false, nil
}

// withOthers is have with the tracks of more it lacks. A song can be listed as
// another recording than the one on its album, so its title there counts too.
func withOthers(have, more []Track) []Track {
	type place struct{ album, title string }
	ids, places := map[string]bool{}, map[place]bool{}
	for _, t := range have {
		ids[t.ID] = true
		places[place{t.AlbumID, strings.ToLower(t.Title)}] = true
	}
	for _, t := range more {
		if ids[t.ID] || t.AlbumID != "" && places[place{t.AlbumID, strings.ToLower(t.Title)}] {
			continue
		}
		ids[t.ID] = true
		have = append(have, t)
	}
	return have
}

// CodeOf is the code of err for the UI to word, or fallback without one.
func CodeOf(err error, fallback string) string {
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ErrorCode()
	}
	return fallback
}

// Unreachable is err as ErrNoConnection when the server can't be reached: no
// connection came about, or what stands in front of it says that it is away or
// busy (an error with an HTTPStatus). Any other err is returned as it is.
func Unreachable(err error) error {
	if err == nil || errors.Is(err, ErrNoConnection) {
		return err
	}
	var op *net.OpError
	var reply interface{ HTTPStatus() int }
	away := errors.As(err, &op) && op.Op == "dial"
	if errors.As(err, &reply) {
		switch reply.HTTPStatus() {
		case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			away = true
		}
	}
	if !away {
		return err
	}
	return fmt.Errorf("%w (%w)", ErrNoConnection, err)
}

// SendError is err from http.Client.Do without the request's URL, which can
// carry a token. A connection closed before any answer is ErrNoConnection; an
// answer that breaks off later never comes from Do.
func SendError(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w (%w)", ErrNoConnection, err)
	}
	return err
}

// AgeRetryAfter is how long download rules leave an age-blocked track alone.
// The account may have confirmed its age by then.
const AgeRetryAfter = 30 * 24 * time.Hour

// AgeBlocked says that err is a track the service keeps behind its age check,
// which no way of asking gets past. One that lacks a tool isn't.
func AgeBlocked(err error) bool { return CodeOf(err, "") == ErrAgeRestricted.Code }
