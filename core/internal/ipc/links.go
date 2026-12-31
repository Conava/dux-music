package ipc

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// LinkPlayer is what opening a link needs of the player.
type LinkPlayer interface {
	Play(ctx context.Context, tracks []source.Track, start int, origin player.Origin) error
	Enqueue(ctx context.Context, tracks []source.Track, next bool) error
}

// linkReply is what a link names. Item is a track, album, artist or playlist as the catalog answers it.
type linkReply struct {
	Kind    string `json:"kind"`
	Library string `json:"library"`
	Title   string `json:"title"`
	Artist  string `json:"artist,omitempty"`
	Item    any    `json:"item"`
	// tracks are what playing or queueing the item adds.
	tracks []source.Track
}

var (
	errLinkUnsupported = source.CodeError{Code: "linkUnsupported", Message: "this link can't be opened"}
	errLinkNoLibrary   = source.CodeError{Code: "linkNoLibrary", Message: "opening this link needs a YouTube Music source"}
	errLinkNotFound    = source.CodeError{Code: "linkNotFound", Message: "this link is private or doesn't exist"}
)

// pendingLink waits for the window, which may only be starting.
type pendingLink struct {
	mu   sync.Mutex
	link *linkReply
}

// RegisterLinks adds the methods that open the web links of a source and hand them out.
func RegisterLinks(r *Registry, d *Deps, pl LinkPlayer) {
	pending := &pendingLink{}
	r.Group("links", func(ctx context.Context, w *ConnWriter, req Request) { handleLinks(ctx, w, req, *d, pl, pending) },
		MethodSpec{Name: "links.resolve", Desc: "What a web link to a song, album, artist or playlist names", Params: []ParamSpec{Req("link", "")}, Read: true},
		MethodSpec{Name: "links.open", Desc: "Open a web link: a song plays, the rest shows in the window", Params: []ParamSpec{Req("link", ""), Opt("action", "open (default), play or queue")}},
		MethodSpec{Name: "links.pending", Desc: "The link the window is asked to show, once"},
		MethodSpec{Name: "links.share", Desc: "The web link of an item of a source that has them", Params: []ParamSpec{Req("library", ""), Req("kind", "track, album, artist or playlist"), Req("id", "")}, Read: true},
	)
}

func handleLinks(ctx context.Context, w *ConnWriter, req Request, deps Deps, pl LinkPlayer, pending *pendingLink) {
	p := req.Params
	ctx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()
	switch req.Method {
	case "links.pending":
		pending.mu.Lock()
		link := pending.link
		pending.link = nil
		pending.mu.Unlock()
		if link == nil {
			link = &linkReply{}
		}
		w.Respond(req.ID, link)
	case "links.share":
		s, err := Capability[source.ShareLinks](deps.Libraries, Str(p, "library"), "links")
		if err != nil {
			respondLocal(w, req.ID, err)
			return
		}
		link, ok := s.ShareLink(Str(p, "kind"), Str(p, "id"))
		if !ok {
			w.RespondError(req.ID, "this item has no link")
			return
		}
		w.Respond(req.ID, map[string]string{"link": link})
	case "links.resolve", "links.open":
		action := Str(p, "action")
		if action == "" {
			action = "open"
		}
		if action != "open" && action != "play" && action != "queue" {
			w.RespondError(req.ID, "action must be open, play or queue")
			return
		}
		link, err := resolveLink(ctx, deps, strings.TrimSpace(Str(p, "link")))
		if err == nil && req.Method == "links.open" {
			err = openLink(ctx, deps, pl, pending, link, action)
		}
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		w.Respond(req.ID, link)
	}
}

func openLink(ctx context.Context, deps Deps, pl LinkPlayer, pending *pendingLink, link *linkReply, action string) error {
	// A song has no page: opening it plays it.
	if action == "open" && link.Kind != source.ItemTrack {
		pending.mu.Lock()
		pending.link = link
		pending.mu.Unlock()
		deps.Bus.Publish(TopicUI, map[string]any{"action": "openLink"})
		return nil
	}
	if len(link.tracks) == 0 {
		return errors.New("nothing to play")
	}
	if action == "queue" {
		return pl.Enqueue(ctx, link.tracks, false)
	}
	return pl.Play(ctx, link.tracks, 0, player.Origin{Kind: "adhoc"})
}

// resolveLink reads what the link names from the first library that knows it.
func resolveLink(ctx context.Context, deps Deps, link string) (*linkReply, error) {
	if link == "" {
		return nil, errLinkUnsupported
	}
	srcs, err := deps.Libraries.Working(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range srcs {
		s, ok := src.(source.ShareLinks)
		if !ok {
			continue
		}
		target, ok := s.ParseLink(link)
		if !ok {
			continue
		}
		reply, err := readTarget(ctx, deps, src, target)
		if errors.Is(err, source.ErrNotFound) {
			return nil, errLinkNotFound
		}
		return reply, err
	}
	if deps.Libraries.KnowsLink(link) {
		return nil, errLinkNoLibrary
	}
	return nil, errLinkUnsupported
}

func readTarget(ctx context.Context, deps Deps, src source.Source, target source.LinkTarget) (*linkReply, error) {
	out := &linkReply{Kind: target.Kind, Library: src.Library().ID}
	if target.Kind == source.ItemTrack {
		t, err := src.Track(ctx, target.ID)
		if err != nil {
			return nil, err
		}
		t = trackList(deps, []source.Track{t})[0]
		out.Title, out.Artist, out.Item, out.tracks = t.Title, t.Artist, t, []source.Track{t}
		return out, nil
	}
	catalog, ok := src.(source.OnlineCatalog)
	if !ok {
		return nil, errLinkUnsupported
	}
	switch target.Kind {
	case source.ItemAlbum:
		a, err := catalog.CatalogAlbum(ctx, target.ID)
		if err != nil {
			return nil, err
		}
		a = albumsReply(deps, []source.Album{a})[0]
		out.Title, out.Artist, out.Item, out.tracks = a.Name, a.Artist, a, a.Tracks
	case source.ItemArtist:
		a, err := catalog.CatalogArtist(ctx, target.ID)
		if err != nil {
			return nil, err
		}
		artist := artistsReply(deps, []source.Artist{a.Artist})[0]
		out.Title, out.Item, out.tracks = artist.Name, artist, a.TopTracks
	case source.ItemPlaylist:
		pl, err := catalog.CatalogPlaylist(ctx, target.ID)
		if err != nil {
			return nil, err
		}
		// An album's share link names its playlist, whose tracks are all of the album.
		if album := albumOf(target.ID, pl.Tracks); album != "" {
			return readTarget(ctx, deps, src, source.LinkTarget{Kind: source.ItemAlbum, ID: album})
		}
		pl = playlistsReply(deps, []source.Playlist{pl})[0]
		deps.Libraries.DatePlaylist(ctx, src.Library().ID, &pl)
		out.Title, out.Item, out.tracks = pl.Name, pl, pl.Tracks
	default:
		return nil, errLinkUnsupported
	}
	return out, nil
}

// albumOf is the one album of an album playlist's tracks, "" for any other playlist.
func albumOf(playlist string, tracks []source.Track) string {
	if !strings.HasPrefix(playlist, "OLAK5uy_") || len(tracks) == 0 {
		return ""
	}
	for _, t := range tracks {
		if t.AlbumID != tracks[0].AlbumID {
			return ""
		}
	}
	return tracks[0].AlbumID
}
