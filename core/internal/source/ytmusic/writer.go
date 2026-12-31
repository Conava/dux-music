package ytmusic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const statusSucceeded = "STATUS_SUCCEEDED"

// writer holds the calls that change the signed-in account: own playlists,
// likes, saved albums and subscriptions. The source embeds it.
type writer struct {
	c *innertube.Client
	// onLike runs after a like or subscription changed the library lists.
	onLike func()
	// onEdit runs after an edit was sent, whatever came of it, and when a
	// playlist isn't what an edit expected: a kept copy may be out of date.
	onEdit func()
	// library stamps the results' Library field.
	library string
}

func newWriter(c *innertube.Client) *writer { return &writer{c: c} }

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
	return source.Playlist{Library: w.library, ID: id, Name: name, TrackCount: len(trackIDs)}, nil
}

// UpdatePlaylist applies the rename, the removals and the additions in one
// request. A removal names its row by setVideoId, so a change on another
// device after the read can't make it hit another row.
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
	if len(edit.RemoveIndexes)+len(edit.Expect) > 0 {
		rows := 0
		for _, i := range edit.RemoveIndexes {
			rows = max(rows, i+1)
		}
		list, err := w.readRows(ctx, id, rows, edit.Expect)
		if err != nil {
			return err
		}
		for _, i := range slices.Compact(slices.Sorted(slices.Values(edit.RemoveIndexes))) {
			if i >= len(list) {
				return fmt.Errorf("position %d is past the end of the playlist (%d tracks)", i, len(list))
			}
			if list[i].setID == "" {
				return w.changed()
			}
			actions = append(actions, map[string]any{"action": "ACTION_REMOVE_VIDEO", "setVideoId": list[i].setID, "removedVideoId": list[i].videoID})
		}
		if len(edit.RemoveIndexes) > 0 {
			names = append(names, "remove")
		}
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
	w.edited()
	return nil
}

// MovePlaylistTrack moves the track at position from so that it ends up at
// position to.
func (w *writer) MovePlaylistTrack(ctx context.Context, id string, from, to int, expect source.PlaylistRows) error {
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
	// one row more: the track goes before it
	list, err := w.readRows(ctx, id, max(from, to)+2, expect)
	if err != nil {
		return err
	}
	if from >= len(list) || to >= len(list) {
		return errors.New("a position is past the end of the playlist")
	}
	moved := list[from]
	if moved.setID == "" {
		return w.changed()
	}
	order := slices.Insert(slices.Delete(slices.Clone(list), from, from+1), to, moved)
	act := map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": moved.setID}
	if to+1 < len(order) {
		next := order[to+1].setID
		if next == "" {
			return w.changed()
		}
		act["movedSetVideoIdSuccessor"] = next
	}
	return w.edit(ctx, id, []map[string]any{act}, "move")
}

func (w *writer) edit(ctx context.Context, id string, actions []map[string]any, what string) error {
	defer w.edited()
	n, err := w.c.Post(ctx, "browse/edit_playlist", map[string]any{"playlistId": id, "actions": actions}, innertube.AuthRequired)
	if err != nil {
		return err
	}
	if n.Get("status").Str() != statusSucceeded {
		return fmt.Errorf("couldn't %s in the playlist: YouTube Music refused it", what)
	}
	return nil
}

func (w *writer) edited() {
	if w.onEdit != nil {
		w.onEdit()
	}
}

func (w *writer) changed() error {
	w.edited()
	return source.ErrPlaylistChanged
}

// readRows lists the playlist's rows from the service, at least the first n if
// it has them, and checks the ones the edit expects.
func (w *writer) readRows(ctx context.Context, id string, n int, expect source.PlaylistRows) ([]listEntry, error) {
	n = max(n, expect.Reach())
	var out []listEntry
	var ids []string
	// Pages the edit doesn't need would only give the playlist time to change.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	_, _, err := walkPages(ctx, w.c, "VL"+id, innertube.AuthRequired, maxListItems, func(row innertube.Node) {
		if lt, ok := innertube.TrackFromListItem(row.Get("musicResponsiveListItemRenderer")); ok {
			out = append(out, listEntry{lt.Track.ID, lt.SetVideoID})
			ids = append(ids, lt.Track.ID)
		}
		if len(out) >= n {
			stop()
		}
	}, nil)
	if err != nil && (len(out) < n || !errors.Is(err, context.Canceled)) {
		return nil, err
	}
	if expect.Check(ids) != nil {
		return nil, w.changed()
	}
	return out, nil
}

// The service's privacy values by the names the app uses.
var privacyValues = map[string]string{
	source.VisibilityPrivate:  "PRIVATE",
	source.VisibilityUnlisted: "UNLISTED",
	source.VisibilityPublic:   "PUBLIC",
}

// PlaylistVisibility says who can see an own playlist. Only the edit header of
// an own playlist tells.
func (w *writer) PlaylistVisibility(ctx context.Context, id string) (string, error) {
	id = innertube.PlaylistID(strings.TrimSpace(id))
	if id == "" {
		return "", errors.New("no playlist given")
	}
	n, err := w.c.Post(ctx, "browse", innertube.BrowseBody("VL"+id, ""), innertube.AuthRequired)
	if err != nil {
		return "", err
	}
	got := n.First("musicPlaylistEditHeaderRenderer").Get("privacy").Str()
	for name, value := range privacyValues {
		if value == got {
			return name, nil
		}
	}
	return "", errors.New("couldn't read who can see the playlist")
}

// SetPlaylistVisibility changes who can see an own playlist.
func (w *writer) SetPlaylistVisibility(ctx context.Context, id, visibility string) error {
	value, ok := privacyValues[visibility]
	if !ok {
		return errors.New("visibility must be private, unlisted or public")
	}
	now, err := w.PlaylistVisibility(ctx, id)
	if err != nil || now == visibility {
		return err
	}
	_, err = w.shareEdit(ctx, id, "change who can see the playlist", privacyAction(value))
	return err
}

// CreatePlaylistInvite returns a link that lets others add to the playlist.
// A private playlist can't have collaborators: unlist agrees to make it
// unlisted. The link is a secret and never goes into a log or an error.
func (w *writer) CreatePlaylistInvite(ctx context.Context, id string, unlist bool) (string, error) {
	now, err := w.PlaylistVisibility(ctx, id)
	if err != nil {
		return "", err
	}
	var actions []map[string]any
	private := now == source.VisibilityPrivate
	if private {
		if !unlist {
			return "", source.CodeError{Code: "playlistPrivate", Message: "the playlist is private; a link makes it unlisted (unlist=true)"}
		}
		actions = append(actions, privacyAction(privacyValues[source.VisibilityUnlisted]))
	}
	actions = append(actions, map[string]any{"action": "ACTION_CREATE_COLLABORATION_INVITE_LINK"})
	n, err := w.shareEdit(ctx, id, "create the link", actions...)
	link := ""
	if err == nil {
		if link = inviteLink(n.First("collaborationInviteLink").Str()); link == "" {
			err = errors.New("couldn't create the link: YouTube Music sent no link")
		}
	}
	if err == nil {
		return link, nil
	}
	if private {
		// the request may have reached the service even when its reply didn't arrive
		if _, undo := w.shareEdit(context.WithoutCancel(ctx), id, "make the playlist private again", privacyAction(privacyValues[source.VisibilityPrivate])); undo != nil {
			return "", source.CodeError{Code: "playlistExposed", Message: err.Error() + "; the playlist may be unlisted now"}
		}
	}
	return "", err
}

// WithdrawPlaylistInvite closes the playlist to contributions. The service
// refuses when collaboration was never turned on.
func (w *writer) WithdrawPlaylistInvite(ctx context.Context, id string) error {
	// the read proves the session and that the playlist is an own one
	if _, err := w.PlaylistVisibility(ctx, id); err != nil {
		return err
	}
	_, err := w.shareEdit(ctx, id, "withdraw the link", map[string]any{"action": "ACTION_SET_CLOSED_TO_CONTRIBUTIONS", "closedToContributions": true})
	return err
}

func privacyAction(value string) map[string]any {
	return map[string]any{"action": "ACTION_SET_PLAYLIST_PRIVACY", "playlistPrivacy": value}
}

// inviteLink is s if it is a link to YouTube, else "".
func inviteLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != "music.youtube.com" && u.Host != "www.youtube.com" {
		return ""
	}
	return s
}

// shareEdit is an edit that follows a read of the playlist, so a 403 means the
// service refuses the edit and not that the session is gone.
func (w *writer) shareEdit(ctx context.Context, id, what string, actions ...map[string]any) (innertube.Node, error) {
	defer w.edited()
	body := map[string]any{"playlistId": innertube.PlaylistID(strings.TrimSpace(id)), "actions": actions}
	n, err := w.c.Post(ctx, "browse/edit_playlist", body, innertube.AuthOptional)
	var he innertube.HTTPError
	switch {
	case errors.As(err, &he) && he.Status == http.StatusUnauthorized:
		return innertube.Node{}, innertube.ErrSignedOut
	case errors.As(err, &he) && he.Status == http.StatusForbidden:
		return innertube.Node{}, fmt.Errorf("couldn't %s: YouTube Music refused it", what)
	case err != nil:
		return innertube.Node{}, err
	case n.Get("status").Str() != statusSucceeded:
		return innertube.Node{}, fmt.Errorf("couldn't %s: YouTube Music refused it", what)
	}
	return n, nil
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
	if w.onLike != nil {
		w.onLike()
	}
	return nil
}

// SetDislike implements source.Dislikes; false also removes a like, so call it
// only for a dislike that was set here.
func (w *writer) SetDislike(ctx context.Context, id string, disliked bool) error {
	if id == "" {
		return errors.New("no id given")
	}
	endpoint := "like/removelike"
	if disliked {
		endpoint = "like/dislike"
	}
	n, err := w.c.Post(ctx, endpoint, map[string]any{"target": map[string]any{"videoId": id}}, innertube.AuthRequired)
	if err != nil {
		return err
	}
	if st := n.Get("status").Str(); st != "" && st != statusSucceeded {
		return errors.New("couldn't dislike the track: YouTube Music refused it")
	}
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
