package ytmusic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
	"github.com/Conava/dux-music/core/internal/testenv"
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
	// status answers an endpoint with an HTTP error instead.
	status map[string]int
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
	if code := f.status[endpoint]; code != 0 {
		http.Error(w, "refused", code)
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

func newTestWriter(t *testing.T, f *fakeYT) *writer {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Cookies: "SAPISID=abc; SID=def", Base: srv.URL, Rate: testRate})
	require.NoError(t, err)
	w := newWriter(c)
	w.library = "yt"
	return w
}

const ownID = "PLz3ZqAZeG8B6Z_ikpeOLTC6ybfYXgZtCR"

// ownPlaylist serves playlist-own.json for the playlist.
func ownPlaylist(t *testing.T) *fakeYT {
	return &fakeYT{page: map[string]string{"VL" + ownID: fixture(t, "playlist-own.json")}}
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
		w := newTestWriter(t, f)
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
		w := newTestWriter(t, f)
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
		w := newTestWriter(t, f)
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
		w := newTestWriter(t, f)
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 0, 2, nil))
		acts := actionsOf(t, f.writes()[0])
		// After the move the order is 1, 2, 0, 3, 4: the successor is item 3.
		assert.Equal(t, map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": sets[0], "movedSetVideoIdSuccessor": sets[3]}, acts[0])

		f = ownPlaylist(t)
		w = newTestWriter(t, f)
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 1, 4, nil))
		acts = actionsOf(t, f.writes()[0])
		assert.Equal(t, sets[1], acts[0]["setVideoId"])
		assert.NotContains(t, acts[0], "movedSetVideoIdSuccessor", "moved to the end has no successor")
	})

	t.Run("delete", func(t *testing.T) {
		f := &fakeYT{}
		w := newTestWriter(t, f)
		require.NoError(t, w.DeletePlaylist(ctx, ownID))
		got := f.writes()
		require.Len(t, got, 1)
		assert.Equal(t, "playlist/delete", got[0].endpoint)
		assert.Equal(t, ownID, got[0].body["playlistId"])
	})
}

// onePage is a playlist page holding rows.
func onePage(rows string) string {
	return `{"contents":{"twoColumnBrowseResultsRenderer":{"secondaryContents":{"sectionListRenderer":{"contents":[` +
		`{"musicPlaylistShelfRenderer":{"contents":[` + rows + `]}}]}}}}}`
}

// longOwnPlaylist is playlist-own.json with more of it behind token.
func longOwnPlaylist(t *testing.T, token string) string {
	t.Helper()
	var page map[string]any
	require.NoError(t, json.Unmarshal([]byte(fixture(t, "playlist-own.json")), &page))
	at := func(n any, key string) any { return n.(map[string]any)[key] }
	list := at(at(at(at(page, "contents"), "twoColumnBrowseResultsRenderer"), "secondaryContents"), "sectionListRenderer")
	shelf := at(at(list, "contents").([]any)[0], "musicPlaylistShelfRenderer").(map[string]any)
	shelf["contents"] = append(shelf["contents"].([]any), map[string]any{"continuationItemRenderer": map[string]any{
		"continuationEndpoint": map[string]any{"continuationCommand": map[string]any{"token": token}}}})
	out, err := json.Marshal(page)
	require.NoError(t, err)
	return string(out)
}

func TestWriterFollowsPlaylistContinuations(t *testing.T) {
	f := ownPlaylist(t)
	f.page["VL"+ownID] = longOwnPlaylist(t, "CONT-playlist-own-1")
	f.page["CONT-playlist-own-1"] = `{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[` +
		`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"vLast","playlistSetVideoId":"SLAST"},` +
		`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Last"}]}}}]}}]}}]}`
	w := newTestWriter(t, f)
	require.NoError(t, w.UpdatePlaylist(context.Background(), ownID, source.PlaylistEdit{RemoveIndexes: []int{5}}))
	acts := actionsOf(t, f.writes()[0])
	assert.Equal(t, "SLAST", acts[0]["setVideoId"])
}

// Positions are counted over every page, and a video that is in the list twice
// is told apart by the row, not by the video.
func TestWriterFindsATrackBeyondTheFirstPageAndOneThatAppearsTwice(t *testing.T) {
	st := testenv.NewSteps(t)
	ctx := context.Background()
	videos, sets := ownIDs(t)
	// Positions 5 and 6 are on the second page; 5 repeats the video at 1.
	f := ownPlaylist(t)
	f.page["VL"+ownID] = longOwnPlaylist(t, "CONT-playlist-own-1")
	f.page["CONT-playlist-own-1"] = `{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[` +
		listRow(videos[1], "SDUP") + `,` + listRow("vLast", "SLAST") + `]}}]}`
	all := append(slices.Clone(videos), videos[1], "vLast")
	w := newTestWriter(t, f)
	sent := func() []map[string]any {
		got := f.writes()
		require.NotEmpty(st, got)
		return actionsOf(t, got[len(got)-1])
	}
	remove := func(at int, set, video string) {
		require.NoError(st, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{at}, Expect: source.PlaylistRows{at: video}}))
		assert.Equal(st, []map[string]any{{"action": "ACTION_REMOVE_VIDEO", "setVideoId": set, "removedVideoId": video}}, sent(), "remove %d", at)
	}
	move := func(from, to int, set, successor string) {
		require.NoError(st, w.MovePlaylistTrack(ctx, ownID, from, to, source.PlaylistRows{from: all[from], to: all[to]}))
		want := map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": set}
		if successor != "" {
			want["movedSetVideoIdSuccessor"] = successor
		}
		assert.Equal(st, []map[string]any{want}, sent(), "move %d to %d", from, to)
	}

	st.Step("removing takes the row at the position, on either page")
	remove(6, "SLAST", "vLast")
	remove(5, "SDUP", videos[1])
	remove(1, sets[1], videos[1])

	st.Step("moving takes it too, and names the row it lands before")
	move(5, 0, "SDUP", sets[0])
	move(6, 5, "SLAST", "SDUP")
	move(1, 5, sets[1], "SLAST")
	move(0, 6, sets[0], "")

	st.Step("only the pages up to the last row that counts are read")
	before := f.count()
	remove(1, sets[1], videos[1])
	assert.Equal(st, 2, f.count()-before, "one page and the edit")
}

func listRow(video, set string) string {
	return `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"` + video + `","playlistSetVideoId":"` + set + `"},` +
		`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"T"}]}}}]}}`
}

// The client saw a b c d a. Whatever another device did to a row the edit
// names, nothing of the edit is sent and the pages kept for a reload go.
func TestAnEditForAnOlderPlaylistIsRefused(t *testing.T) {
	ctx := context.Background()
	name := "New"
	removeC := func(w *writer) error {
		return w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Name: &name, Add: []string{"x"}, RemoveIndexes: []int{2}, Expect: source.PlaylistRows{2: "c"}})
	}
	removeFirstA := func(w *writer) error {
		return w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0}, Expect: source.PlaylistRows{0: "a", 4: "a"}})
	}
	moveCUp := func(w *writer) error {
		return w.MovePlaylistTrack(ctx, ownID, 2, 0, source.PlaylistRows{2: "c", 0: "a"})
	}
	for _, tc := range []struct {
		name, now string
		edit      func(*writer) error
		refused   bool
	}{
		{"nothing changed, remove", "abcda", removeC, false},
		{"nothing changed, move", "abcda", moveCUp, false},
		{"only later rows changed", "abcdna", removeC, false},
		{"track inserted before, remove", "nabcda", removeC, true},
		{"track inserted before, move", "nabcda", moveCUp, true},
		{"track removed before, remove", "bcda", removeC, true},
		{"track removed before, move", "bcda", moveCUp, true},
		{"track moved, remove", "abdca", removeC, true},
		{"track moved, move", "abdca", moveCUp, true},
		{"other neighbour at the target", "bacda", moveCUp, true},
		{"one of two copies gone", "abcd", removeFirstA, true},
		{"emptied", "", removeC, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rows []string
			for i, v := range tc.now {
				rows = append(rows, listRow(string(v), fmt.Sprintf("S%d", i)))
			}
			f := &fakeYT{page: map[string]string{"VL" + ownID: onePage(strings.Join(rows, ","))}}
			w := newTestWriter(t, f)
			dropped := 0
			w.onEdit = func() { dropped++ }
			err := tc.edit(w)
			assert.Equal(t, 1, dropped, "a reload reads the service again")
			if !tc.refused {
				require.NoError(t, err)
				assert.Len(t, f.writes(), 1)
				return
			}
			assert.ErrorIs(t, err, source.ErrPlaylistChanged)
			assert.Empty(t, f.writes())
		})
	}
}

func TestWriterRefusesBadPositionsAndStalePlaylists(t *testing.T) {
	ctx := context.Background()
	t.Run("negative positions never reach the network", func(t *testing.T) {
		f := ownPlaylist(t)
		w := newTestWriter(t, f)
		assert.Error(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{-1}}))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, -1, 0, nil))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 0, -2, nil))
		assert.Zero(t, f.count())
	})
	t.Run("positions past the end send no write", func(t *testing.T) {
		f := ownPlaylist(t)
		w := newTestWriter(t, f)
		assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0, 5}}), "position")
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 0, 5, nil))
		assert.Error(t, w.MovePlaylistTrack(ctx, ownID, 5, 0, nil))
		assert.Empty(t, f.writes())
	})
	t.Run("a row without a setVideoId means the playlist changed", func(t *testing.T) {
		f := &fakeYT{page: map[string]string{"VL" + ownID: onePage(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"v1"},` +
			`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"T"}]}}}]}}`)}}
		w := newTestWriter(t, f)
		assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0}}), "changed")
		assert.Empty(t, f.writes())
	})
	t.Run("an empty edit sends nothing", func(t *testing.T) {
		f := ownPlaylist(t)
		w := newTestWriter(t, f)
		require.NoError(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{}))
		require.NoError(t, w.MovePlaylistTrack(ctx, ownID, 2, 2, nil))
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
	w := newTestWriter(t, f)
	n := "x"
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Name: &n}), "rename")
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{Add: []string{"a"}}), "add")
	assert.ErrorContains(t, w.UpdatePlaylist(ctx, ownID, source.PlaylistEdit{RemoveIndexes: []int{0}}), "remove")
	assert.ErrorContains(t, w.MovePlaylistTrack(ctx, ownID, 0, 1, nil), "move")

	f = failing("playlist/delete")
	w = newTestWriter(t, f)
	assert.ErrorContains(t, w.DeletePlaylist(ctx, ownID), "delete")

	f = &fakeYT{reply: map[string]string{"playlist/create": `"status":"STATUS_FAILED"`}}
	w = newTestWriter(t, f)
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
			w := newTestWriter(t, f)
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

	t.Run("a dislike is set and taken back", func(t *testing.T) {
		f := &fakeYT{}
		w := newTestWriter(t, f)
		require.NoError(t, w.SetDislike(ctx, "vid1", true))
		require.NoError(t, w.SetDislike(ctx, "vid1", false))
		got := f.writes()
		require.Len(t, got, 2)
		assert.Equal(t, []string{"like/dislike", "like/removelike"}, []string{got[0].endpoint, got[1].endpoint})
		assert.Equal(t, "vid1", got[0].body["target"].(map[string]any)["videoId"])
		assert.Error(t, w.SetDislike(ctx, "", true))
	})
	t.Run("a refused like is an error", func(t *testing.T) {
		f := &fakeYT{reply: map[string]string{"like/like": `"status":"STATUS_FAILED"`}}
		w := newTestWriter(t, f)
		assert.ErrorContains(t, w.SetFavorite(ctx, "track", "v", true), "like")
	})
	t.Run("an unknown kind or an empty id is refused", func(t *testing.T) {
		f := &fakeYT{}
		w := newTestWriter(t, f)
		assert.Error(t, w.SetFavorite(ctx, "genre", "x", true))
		assert.Error(t, w.SetFavorite(ctx, "track", "", true))
		assert.Zero(t, f.count())
	})
}

func favoritePages(t *testing.T) *fakeYT {
	albumCard, err := os.ReadFile("innertube/testdata/album_card.json")
	require.NoError(t, err)
	return &fakeYT{page: map[string]string{
		"VLLM": fixture(t, "liked.json"),
		"FEmusic_liked_albums": `{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[` +
			`{"gridRenderer":{"items":[` + string(albumCard) + `]}}]}}}}]}}}`,
		"FEmusic_library_corpus_artists": fixture(t, "library-subscriptions.json"),
	}}
}

// Every read is the lists as they are now: the manager applies what it gets,
// so an older list would take back a heart a sync has just brought in.
func TestFavoritesListWhatTheAccountHoldsNow(t *testing.T) {
	st := testenv.NewSteps(t)
	f := favoritePages(t)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true},
		source.Env{Secrets: &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SAPISID=abc; SID=def"}}, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(st, err)
	t.Cleanup(func() { _ = s.Close() })

	st.Step("likes, saved albums and subscriptions are listed as favorites")
	res, err := s.Favorites(t.Context())
	require.NoError(st, err)
	require.Len(st, res.Tracks, 5)
	require.Len(st, res.Artists, 5)
	require.Len(st, res.Albums, 1)
	for _, tr := range res.Tracks {
		assert.True(st, tr.Favorite)
		assert.Equal(st, "yt", tr.Library)
	}
	assert.Equal(st, "MPREb_album1", res.Albums[0].ID)
	assert.True(st, res.Albums[0].Favorite)
	assert.True(st, res.Artists[0].Favorite)
	_, known := s.tracks.get(res.Tracks[0].ID)
	assert.True(st, known, "the liked tracks are remembered")

	st.Step("a change made on another device is in the next read")
	f.page["VLLM"] = `{}`
	res, err = s.Favorites(t.Context())
	require.NoError(st, err)
	assert.Empty(st, res.Tracks)

	st.Step("a list that fails fails the read, and nothing of it is kept")
	delete(f.page, "FEmusic_liked_albums")
	_, err = s.Favorites(t.Context())
	require.Error(st, err)
	f.page["FEmusic_liked_albums"] = `{}`
	res, err = s.Favorites(t.Context())
	require.NoError(st, err)
	assert.Empty(st, res.Albums)
	assert.NotNil(st, res.Albums)
}
