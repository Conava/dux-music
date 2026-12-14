package ytmusic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/innertube"
)

const loggedIn = `"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"1"}]}]}`

type call struct {
	endpoint string
	body     map[string]any
}

// fakeYT answers InnerTube writes with the recorded shapes and every read
// from a fixture, and records each request.
type fakeYT struct {
	mu    sync.Mutex
	calls []call
	// reply overrides the answer of an endpoint (the body after responseContext).
	reply map[string]string
	// page answers browse requests by browseId or continuation token.
	page map[string]string
}

func (f *fakeYT) writes() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.endpoint != "browse" {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeYT) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeYT) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	endpoint := strings.TrimPrefix(r.URL.Path, "/youtubei/v1/")
	f.mu.Lock()
	f.calls = append(f.calls, call{endpoint, body})
	f.mu.Unlock()
	if endpoint == "browse" {
		key, _ := body["browseId"].(string)
		if tok, ok := body["continuation"].(string); ok {
			key = tok
		}
		data, ok := f.page[key]
		if !ok {
			http.Error(w, "no page "+key, http.StatusNotFound)
			return
		}
		if !strings.Contains(data, "responseContext") {
			data = "{" + loggedIn + strings.Replace(data, "{", ",", 1)
			data = strings.Replace(data, "{"+loggedIn+",}", "{"+loggedIn+"}", 1)
		}
		_, _ = w.Write([]byte(data))
		return
	}
	tail, ok := f.reply[endpoint]
	if !ok {
		tail = `"status":"STATUS_SUCCEEDED"`
	}
	_, _ = w.Write([]byte(`{` + loggedIn + `,` + tail + `}`))
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return string(b)
}

func newTestWriter(t *testing.T, f *fakeYT) (*writer, *[]source.Track) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Cookies: "SAPISID=abc; SID=def", Base: srv.URL})
	require.NoError(t, err)
	var seen []source.Track
	w := newWriter(c, func(tr []source.Track) { seen = append(seen, tr...) })
	w.library = "yt"
	return w, &seen
}

const ownID = "PLz3ZqAZeG8B6Z_ikpeOLTC6ybfYXgZtCR"

// ownPlaylist serves playlist-own.json for the playlist and an empty
// continuation page.
func ownPlaylist(t *testing.T) *fakeYT {
	return &fakeYT{page: map[string]string{
		"VL" + ownID:          fixture(t, "playlist-own.json"),
		"CONT-playlist-own-1": `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[]}}}`,
	}}
}

// setVideoIDs and videoIDs of playlist-own.json in order; read from the
// fixture so the test fails if the writer picks the wrong field.
func ownIDs(t *testing.T) (videoIDs, setIDs []string) {
	n, err := innertube.ParseNode([]byte(fixture(t, "playlist-own.json")))
	require.NoError(t, err)
	for _, r := range n.Find("musicResponsiveListItemRenderer") {
		lt, ok := innertube.TrackFromListItem(r)
		require.True(t, ok)
		videoIDs = append(videoIDs, lt.Track.ID)
		setIDs = append(setIDs, lt.SetVideoID)
	}
	require.Len(t, setIDs, 5)
	return
}

func actionsOf(t *testing.T, c call) []map[string]any {
	t.Helper()
	require.Equal(t, "browse/edit_playlist", c.endpoint)
	var out []map[string]any
	for _, a := range c.body["actions"].([]any) {
		out = append(out, a.(map[string]any))
	}
	return out
}

func TestWriterEditingAnOwnPlaylistChangesItOnYouTubeMusic(t *testing.T) {
	ctx := context.Background()
	videos, sets := ownIDs(t)

	t.Run("create", func(t *testing.T) {
		f := &fakeYT{reply: map[string]string{"playlist/create": `"playlistId":"PLnew"`}}
		w, _ := newTestWriter(t, f)
		p, err := w.CreatePlaylist(ctx, "Road trip", []string{"v1", "v2"})
		require.NoError(t, err)
		assert.Equal(t, source.Playlist{Library: "yt", ID: "PLnew", Name: "Road trip", TrackCount: 2}, p)
		got := f.writes()
		require.Len(t, got, 1)
		assert.Equal(t, "playlist/create", got[0].endpoint)
		assert.Equal(t, "Road trip", got[0].body["title"])
		assert.Equal(t, "PRIVATE", got[0].body["privacyStatus"])
		assert.Equal(t, []any{"v1", "v2"}, got[0].body["videoIds"])
	})

	t.Run("rename and add", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		name := "New name"
		require.NoError(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Name: &name, Add: []string{"a1", "a2"}}))
		got := f.writes()
		require.Len(t, got, 1)
		assert.Equal(t, ownID, got[0].body["playlistId"])
		acts := actionsOf(t, got[0])
		require.Len(t, acts, 3)
		assert.Equal(t, map[string]any{"action": "ACTION_SET_PLAYLIST_NAME", "playlistName": "New name"}, acts[0])
		assert.Equal(t, map[string]any{"action": "ACTION_ADD_VIDEO", "addedVideoId": "a1", "dedupeOption": "DEDUPE_OPTION_SKIP"}, acts[1])
		assert.Equal(t, "a2", acts[2]["addedVideoId"])
	})

	t.Run("remove by position sends the setVideoId read from the playlist", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		require.NoError(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{1, 3, 1}}))
		got := f.writes()
		require.Len(t, got, 1)
		acts := actionsOf(t, got[0])
		require.Len(t, acts, 2)
		assert.Equal(t, map[string]any{"action": "ACTION_REMOVE_VIDEO", "setVideoId": sets[1], "removedVideoId": videos[1]}, acts[0])
		assert.Equal(t, sets[3], acts[1]["setVideoId"])
	})

	t.Run("move puts the track before its successor", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 0, 2))
		acts := actionsOf(t, f.writes()[0])
		// After the move the order is 1, 2, 0, 3, 4: the successor is item 3.
		assert.Equal(t, map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": sets[0], "movedSetVideoIdSuccessor": sets[3]}, acts[0])

		f = ownPlaylist(t)
		w, _ = newTestWriter(t, f)
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 1, 4))
		acts = actionsOf(t, f.writes()[0])
		assert.Equal(t, sets[1], acts[0]["setVideoId"])
		assert.NotContains(t, acts[0], "movedSetVideoIdSuccessor", "moved to the end has no successor")
	})

	t.Run("delete", func(t *testing.T) {
		f := &fakeYT{}
		w, _ := newTestWriter(t, f)
		require.NoError(t, w.DeletePlaylist(ctx, ownID))
		got := f.writes()
		require.Len(t, got, 1)
		assert.Equal(t, "playlist/delete", got[0].endpoint)
		assert.Equal(t, ownID, got[0].body["playlistId"])
	})
}

func TestWriterFollowsPlaylistContinuations(t *testing.T) {
	f := ownPlaylist(t)
	f.page["CONT-playlist-own-1"] = `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` +
		`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"vLast","playlistSetVideoId":"SLAST"},` +
		`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Last"}]}}}]}}]}}}`
	w, _ := newTestWriter(t, f)
	require.NoError(t, w.UpdatePlaylist(context.Background(), ownID, source.PlaylistEdit{RemoveIndexes: []int{5}}))
	acts := actionsOf(t, f.writes()[0])
	assert.Equal(t, "SLAST", acts[0]["setVideoId"])
}

func TestWriterRefusesBadPositionsAndStalePlaylists(t *testing.T) {
	ctx := context.Background()
	t.Run("negative positions never reach the network", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		assert.Error(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{-1}}))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, -1, 0))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 0, -2))
		assert.Zero(t, f.count())
	})
	t.Run("positions past the end send no write", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0, 5}}), "position")
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 0, 5))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 5, 0))
		assert.Empty(t, f.writes())
	})
	t.Run("a row without a setVideoId means the playlist changed", func(t *testing.T) {
		f := &fakeYT{page: map[string]string{"VL" + ownID: `{"contents":[{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"v1"},` +
			`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"T"}]}}}]}}]}`}}
		w, _ := newTestWriter(t, f)
		assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0}}), "changed")
		assert.Empty(t, f.writes())
	})
	t.Run("an empty edit sends nothing", func(t *testing.T) {
		f := ownPlaylist(t)
		w, _ := newTestWriter(t, f)
		require.NoError(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{}))
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 2, 2))
		assert.Zero(t, f.count())
		assert.Empty(t, f.writes())
	})
}

func TestWriterRepliesWithoutSuccessAreErrorsNamingTheAction(t *testing.T) {
	ctx := context.Background()
	failing := func(ep string) *fakeYT {
		f := ownPlaylist(t)
		f.reply = map[string]string{ep: `"status":"STATUS_FAILED"`}
		return f
	}
	f := failing("browse/edit_playlist")
	w, _ := newTestWriter(t, f)
	n := "x"
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Name: &n}), "rename")
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Add: []string{"a"}}), "add")
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0}}), "remove")
	assert.ErrorContains(t, w.MovePlaylistTrack(ctx, ownID, 0, 1), "move")

	f = failing("playlist/delete")
	w, _ = newTestWriter(t, f)
	assert.ErrorContains(t, w.DeletePlaylist(ctx, ownID), "delete")

	f = &fakeYT{reply: map[string]string{"playlist/create": `"status":"STATUS_FAILED"`}}
	w, _ = newTestWriter(t, f)
	_, err := w.CreatePlaylist(ctx, "x", nil)
	assert.ErrorContains(t, err, "create")
}

func TestWriterSetFavoriteHitsTheRightEndpoint(t *testing.T) {
	ctx := context.Background()
	albumPage := fixture(t, "album.json")
	const audioID = "OLAK5uy_kNhM2yaBTOVwrcZJepB1C9P3-n5_Sfy5c"
	cases := []struct {
		kind, id string
		on       bool
		endpoint string
		key, val string
	}{
		{"track", "vid1", true, "like/like", "videoId", "vid1"},
		{"track", "vid1", false, "like/removelike", "videoId", "vid1"},
		{"album", "MPREb_x", true, "like/like", "playlistId", audioID},
		{"album", "MPREb_x", false, "like/removelike", "playlistId", audioID},
		{"artist", "UCabc", true, "subscription/subscribe", "channelIds", "UCabc"},
		{"artist", "UCabc", false, "subscription/unsubscribe", "channelIds", "UCabc"},
	}
	for _, c := range cases {
		t.Run(c.kind+" "+c.endpoint, func(t *testing.T) {
			f := &fakeYT{page: map[string]string{"MPREb_x": albumPage}}
			w, _ := newTestWriter(t, f)
			require.NoError(t, w.SetFavorite(ctx, c.kind, c.id, c.on))
			got := f.writes()
			require.Len(t, got, 1)
			assert.Equal(t, c.endpoint, got[0].endpoint)
			if c.key == "channelIds" {
				assert.Equal(t, []any{c.val}, got[0].body[c.key])
				return
			}
			if c.key == "videoId" {
				assert.Equal(t, c.val, got[0].body["target"].(map[string]any)["videoId"])
				return
			}
			assert.Equal(t, c.val, got[0].body["target"].(map[string]any)["playlistId"])
		})
	}

	t.Run("a refused like is an error", func(t *testing.T) {
		f := &fakeYT{reply: map[string]string{"like/like": `"status":"STATUS_FAILED"`}}
		w, _ := newTestWriter(t, f)
		assert.ErrorContains(t, w.SetFavorite(ctx, "track", "v", true), "like")
	})
	t.Run("an unknown kind or an empty id is refused", func(t *testing.T) {
		f := &fakeYT{}
		w, _ := newTestWriter(t, f)
		assert.Error(t, w.SetFavorite(ctx, "genre", "x", true))
		assert.Error(t, w.SetFavorite(ctx, "track", "", true))
		assert.Zero(t, f.count())
	})
}

func favoritePages(t *testing.T) *fakeYT {
	albumCard, err := os.ReadFile("innertube/testdata/album_card.json")
	require.NoError(t, err)
	return &fakeYT{page: map[string]string{
		"VLLM":                           fixture(t, "liked.json"),
		"FEmusic_liked_albums":           `{"contents":{"gridRenderer":{"items":[` + string(albumCard) + `]}}}`,
		"FEmusic_library_corpus_artists": fixture(t, "library-subscriptions.json"),
	}}
}

func browseCount(f *fakeYT) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func TestWriterFavoritesAreCachedUntilAWrite(t *testing.T) {
	ctx := context.Background()
	f := favoritePages(t)
	w, seen := newTestWriter(t, f)

	res, err := w.Favorites(ctx)
	require.NoError(t, err)
	require.Len(t, res.Tracks, 5)
	require.Len(t, res.Artists, 5)
	require.Len(t, res.Albums, 1)
	for _, tr := range res.Tracks {
		assert.True(t, tr.Favorite)
		assert.Equal(t, "yt", tr.Library)
	}
	assert.Equal(t, "MPREb_album1", res.Albums[0].ID)
	assert.True(t, res.Albums[0].Favorite)
	assert.True(t, res.Artists[0].Favorite)
	assert.Len(t, *seen, 5, "tracks go to remember")
	reads := browseCount(f)
	assert.Equal(t, 3, reads)

	_, err = w.Favorites(ctx)
	require.NoError(t, err)
	assert.Equal(t, reads, browseCount(f), "second call is served from the cache")

	require.NoError(t, w.SetFavorite(ctx, "track", "vid1", true))
	before := browseCount(f)
	_, err = w.Favorites(ctx)
	require.NoError(t, err)
	assert.Equal(t, before+3, browseCount(f), "a write drops the cache")

	// Caller mutations must not leak into the cache.
	res, _ = w.Favorites(ctx)
	res.Tracks[0].Title = "changed"
	again, _ := w.Favorites(ctx)
	assert.NotEqual(t, "changed", again.Tracks[0].Title)

	// 15 minutes later it reads again.
	now := w.now()
	w.now = func() time.Time { return now.Add(favoritesTTL + time.Second) }
	before = browseCount(f)
	_, err = w.Favorites(ctx)
	require.NoError(t, err)
	assert.Equal(t, before+3, browseCount(f))
}

func TestWriterFavoritesErrorsAreNotCached(t *testing.T) {
	f := favoritePages(t)
	delete(f.page, "FEmusic_liked_albums")
	w, _ := newTestWriter(t, f)
	_, err := w.Favorites(context.Background())
	require.Error(t, err)
	f.page["FEmusic_liked_albums"] = `{}`
	res, err := w.Favorites(context.Background())
	require.NoError(t, err)
	assert.Empty(t, res.Albums)
	assert.NotNil(t, res.Albums)
}
