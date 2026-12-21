package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	// favoritesTTL is how long Favorites is served without reading the lists
	// again; the manager checks every 15 minutes.
	favoritesTTL = 15 * time.Minute
	// maxFavoritePages bounds the continuations read for one list.
	maxFavoritePages = 200

	statusSucceeded = "STATUS_SUCCEEDED"
)

// writer holds the calls that change the signed-in account: own playlists,
// likes, saved albums and subscriptions. The source embeds it.
type writer struct {
	c        *innertube.Client
	remember func([]source.Track)
	// onLike runs after a like or subscription changed the library lists.
	onLike func()
	// onEdit runs after an own playlist was changed or deleted.
	onEdit func()
	// library stamps the results' Library field.
	library string
	now     func() time.Time

	mu      sync.Mutex
	favs    source.SearchResult
	favsAt  time.Time
	favsOK  bool
	favsGen int
}

func newWriter(c *innertube.Client, remember func([]source.Track)) *writer {
	if remember == nil {
		remember = func([]source.Track) {}
	}
	return &writer{c: c, remember: remember, now: time.Now}
}

// listEntry is one playlist row as far as an edit needs it.
type listEntry struct{ videoID, setID string }

// CreatePlaylist makes a private playlist holding trackIDs.
func (w *writer) CreatePlaylist(ctx context.Context, name string, trackIDs []string) (source.Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return source.Playlist{}, errors.New("a playlist needs a name")
	}
	body := map[string]any{"title": name, "description": "", "privacyStatus": "PRIVATE"}
	if len(trackIDs) > 0 {
		body["videoIds"] = trackIDs
	}
	n, err := w.c.Post(ctx, "playlist/create", body, innertube.AuthRequired)
	if err != nil {
		return source.Playlist{}, err
	}
	id := n.Get("playlistId").Str()
	if id == "" {
		return source.Playlist{}, errors.New("couldn't create the playlist: YouTube Music sent no playlist")
	}
	w.dropFavorites()
	return source.Playlist{Library: w.library, ID: id, Name: name, TrackCount: len(trackIDs)}, nil
}

// UpdatePlaylist applies the rename, the removals and the additions in one
// request. Positions are checked against the playlist as it is now.
func (w *writer) UpdatePlaylist(ctx context.Context, id string, edit source.PlaylistEdit) error {
	id = innertube.PlaylistID(strings.TrimSpace(id))
	if id == "" {
		return errors.New("no playlist given")
	}
	if slices.ContainsFunc(edit.RemoveIndexes, func(i int) bool { return i < 0 }) {
		return errors.New("a position can't be negative")
	}
	var actions []map[string]any
	var names []string
	if edit.Name != nil {
		name := strings.TrimSpace(*edit.Name)
		if name == "" {
			return errors.New("a playlist needs a name")
		}
		actions = append(actions, map[string]any{"action": "ACTION_SET_PLAYLIST_NAME", "playlistName": name})
		names = append(names, "rename")
	}
	if len(edit.RemoveIndexes) > 0 {
		list, err := w.readPlaylist(ctx, id)
		if err != nil {
			return err
		}
		for _, i := range slices.Compact(slices.Sorted(slices.Values(edit.RemoveIndexes))) {
			if i >= len(list) {
				return fmt.Errorf("position %d is past the end of the playlist (%d tracks)", i, len(list))
			}
			if list[i].setID == "" {
				return errChanged
			}
			actions = append(actions, map[string]any{"action": "ACTION_REMOVE_VIDEO", "setVideoId": list[i].setID, "removedVideoId": list[i].videoID})
		}
		names = append(names, "remove")
	}
	if len(edit.Add) > 0 {
		for _, v := range edit.Add {
			if v == "" {
				return errors.New("a track id is empty")
			}
			actions = append(actions, map[string]any{"action": "ACTION_ADD_VIDEO", "addedVideoId": v, "dedupeOption": "DEDUPE_OPTION_SKIP"})
		}
		names = append(names, "add")
	}
	if len(actions) == 0 {
		return nil
	}
	return w.edit(ctx, id, actions, strings.Join(names, ", "))
}

var errChanged = errors.New("the playlist changed on YouTube Music, reload it and try again")

// DeletePlaylist deletes an own playlist.
func (w *writer) DeletePlaylist(ctx context.Context, id string) error {
	id = innertube.PlaylistID(strings.TrimSpace(id))
	if id == "" {
		return errors.New("no playlist given")
	}
	n, err := w.c.Post(ctx, "playlist/delete", map[string]any{"playlistId": id}, innertube.AuthRequired)
	if err != nil {
		return err
	}
	if n.Get("status").Str() != statusSucceeded {
		return errors.New("couldn't delete the playlist: YouTube Music refused it")
	}
	w.dropFavorites()
	w.edited()
	return nil
}

// MovePlaylistTrack moves the track at position from so that it ends up at
// position to.
func (w *writer) MovePlaylistTrack(ctx context.Context, id string, from, to int) error {
	id = innertube.PlaylistID(strings.TrimSpace(id))
	if id == "" {
		return errors.New("no playlist given")
	}
	if from < 0 || to < 0 {
		return errors.New("a position can't be negative")
	}
	if from == to {
		return nil
	}
	list, err := w.readPlaylist(ctx, id)
	if err != nil {
		return err
	}
	if from >= len(list) || to >= len(list) {
		return fmt.Errorf("positions must be 0 to %d", len(list)-1)
	}
	moved := list[from]
	if moved.setID == "" {
		return errChanged
	}
	order := slices.Insert(slices.Delete(slices.Clone(list), from, from+1), to, moved)
	act := map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": moved.setID}
	if to+1 < len(order) {
		next := order[to+1].setID
		if next == "" {
			return errChanged
		}
		act["movedSetVideoIdSuccessor"] = next
	}
	return w.edit(ctx, id, []map[string]any{act}, "move")
}

func (w *writer) edit(ctx context.Context, id string, actions []map[string]any, what string) error {
	n, err := w.c.Post(ctx, "browse/edit_playlist", map[string]any{"playlistId": id, "actions": actions}, innertube.AuthRequired)
	if err != nil {
		return err
	}
	if n.Get("status").Str() != statusSucceeded {
		return fmt.Errorf("couldn't %s in the playlist: YouTube Music refused it", what)
	}
	w.edited()
	return nil
}

func (w *writer) edited() {
	if w.onEdit != nil {
		w.onEdit()
	}
}

// readPlaylist lists the playlist's rows in order, following continuations.
func (w *writer) readPlaylist(ctx context.Context, id string) ([]listEntry, error) {
	var out []listEntry
	err := w.pages(ctx, "VL"+id, func(n innertube.Node) {
		for _, r := range n.Find("musicResponsiveListItemRenderer") {
			if lt, ok := innertube.TrackFromListItem(r); ok {
				out = append(out, listEntry{lt.Track.ID, lt.SetVideoID})
			}
		}
	})
	return out, err
}

// pages reads a browse page and its continuations, handing each reply to visit.
func (w *writer) pages(ctx context.Context, browseID string, visit func(innertube.Node)) error {
	n, err := w.c.Post(ctx, "browse", innertube.BrowseBody(browseID, ""), innertube.AuthRequired)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for range maxFavoritePages {
		visit(n)
		tok := continuation(n)
		if tok == "" || seen[tok] {
			return nil
		}
		seen[tok] = true
		if n, err = w.c.Post(ctx, "browse", map[string]any{"continuation": tok}, innertube.AuthRequired); err != nil {
			return err
		}
	}
	return nil
}

func continuation(n innertube.Node) string {
	if t := n.First("nextContinuationData").Get("continuation").Str(); t != "" {
		return t
	}
	return n.First("continuationCommand").Get("token").Str()
}

// SetFavorite likes a track, likes an album (through its audio playlist) or
// subscribes to an artist's channel; favorite false undoes it.
func (w *writer) SetFavorite(ctx context.Context, kind, id string, favorite bool) error {
	if !source.ValidItemKind(kind) {
		return fmt.Errorf("%q is not track, album or artist", kind)
	}
	if id == "" {
		return errors.New("no id given")
	}
	var endpoint string
	var body map[string]any
	switch kind {
	case "track":
		endpoint, body = likeEndpoint(favorite), map[string]any{"target": map[string]any{"videoId": id}}
	case "album":
		pl, err := w.audioPlaylistID(ctx, id)
		if err != nil {
			return err
		}
		endpoint, body = likeEndpoint(favorite), map[string]any{"target": map[string]any{"playlistId": pl}}
	default:
		endpoint = "subscription/subscribe"
		if !favorite {
			endpoint = "subscription/unsubscribe"
		}
		body = map[string]any{"channelIds": []string{id}}
	}
	n, err := w.c.Post(ctx, endpoint, body, innertube.AuthRequired)
	if err != nil {
		return err
	}
	// These endpoints reply with the response context only; a status, when
	// present, must say it worked.
	if st := n.Get("status").Str(); st != "" && st != statusSucceeded {
		return fmt.Errorf("couldn't %s the %s: YouTube Music refused it", favoriteVerb(kind, favorite), kind)
	}
	w.dropFavorites()
	if w.onLike != nil {
		w.onLike()
	}
	return nil
}

func likeEndpoint(on bool) string {
	if on {
		return "like/like"
	}
	return "like/removelike"
}

func favoriteVerb(kind string, on bool) string {
	switch {
	case kind == "artist" && on:
		return "subscribe to"
	case kind == "artist":
		return "unsubscribe from"
	case on:
		return "like"
	}
	return "remove the like of"
}

// audioPlaylistID finds the OLAK playlist an album page stands for; likes
// and saves of an album go to it.
func (w *writer) audioPlaylistID(ctx context.Context, albumID string) (string, error) {
	if strings.HasPrefix(albumID, "OLAK5uy") {
		return albumID, nil
	}
	n, err := w.c.Browse(ctx, albumID, "")
	if err != nil {
		return "", err
	}
	if u, err := url.Parse(n.First("urlCanonical").Str()); err == nil {
		if l := u.Query().Get("list"); l != "" {
			return l, nil
		}
	}
	for _, e := range n.Find("watchPlaylistEndpoint") {
		if p := e.Get("playlistId").Str(); strings.HasPrefix(p, "OLAK5uy") {
			return p, nil
		}
	}
	return "", errors.New("couldn't find the album on YouTube Music")
}

// Favorites lists liked tracks, saved albums and subscribed artists. The
// answer is kept until the next write or favoritesTTL.
func (w *writer) Favorites(ctx context.Context) (source.SearchResult, error) {
	w.mu.Lock()
	if w.favsOK && w.now().Sub(w.favsAt) < favoritesTTL {
		res := cloneResult(w.favs)
		w.mu.Unlock()
		return res, nil
	}
	gen := w.favsGen
	w.mu.Unlock()

	res, err := w.readFavorites(ctx)
	if err != nil {
		return source.SearchResult{}, err
	}
	w.remember(res.Tracks)

	w.mu.Lock()
	defer w.mu.Unlock()
	// A write that landed while the lists were read makes them stale.
	if gen == w.favsGen {
		w.favs, w.favsAt, w.favsOK = cloneResult(res), w.now(), true
	}
	return res, nil
}

func (w *writer) dropFavorites() {
	w.mu.Lock()
	w.favsOK = false
	w.favsGen++
	w.mu.Unlock()
}

func cloneResult(r source.SearchResult) source.SearchResult {
	return source.SearchResult{Artists: slices.Clone(r.Artists), Albums: slices.Clone(r.Albums), Tracks: slices.Clone(r.Tracks)}
}

func (w *writer) readFavorites(ctx context.Context) (source.SearchResult, error) {
	res := source.SearchResult{Artists: []source.Artist{}, Albums: []source.Album{}, Tracks: []source.Track{}}
	err := w.pages(ctx, "VLLM", func(n innertube.Node) {
		for _, r := range n.Find("musicResponsiveListItemRenderer") {
			if lt, ok := innertube.TrackFromListItem(r); ok {
				t := lt.Track
				t.Library, t.Favorite = w.library, true
				res.Tracks = append(res.Tracks, t)
			}
		}
	})
	if err != nil {
		return res, err
	}
	err = w.pages(ctx, "FEmusic_liked_albums", func(n innertube.Node) {
		for _, c := range n.Find("musicTwoRowItemRenderer") {
			if it, ok := innertube.ItemFromTwoRow(c); ok && (it.Kind == innertube.ItemAlbum || it.Kind == innertube.ItemSingle) {
				a := it.Album
				a.Library, a.Favorite = w.library, true
				res.Albums = append(res.Albums, a)
			}
		}
	})
	if err != nil {
		return res, err
	}
	err = w.pages(ctx, "FEmusic_library_corpus_artists", func(n innertube.Node) {
		for _, r := range n.Find("musicResponsiveListItemRenderer") {
			if it, ok := innertube.ItemFromListRow(r); ok && it.Kind == innertube.ItemArtist {
				a := it.Artist
				a.Library, a.Favorite = w.library, true
				res.Artists = append(res.Artists, a)
			}
		}
	})
	return res, err
}
