package ytmusic

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	coreOwnPlaylistID    = "PLz3ZqAZeG8B6Z_ikpeOLTC6ybfYXgZtCR"
	coreSavedPlaylistID  = "PLsavedByAnother1"
	coreOwnPlaylistToken = "CONT-playlist-own-more"
)

var coreVideoIDs = regexp.MustCompile(`"videoId":"([A-Za-z0-9_-]{11})"`)

// coreOwnPlaylistPages is the recorded own playlist with a second page: the
// recording fits one page, so the continuation repeats its rows with other
// video ids.
func coreOwnPlaylistPages(t *testing.T) (first, second []byte) {
	t.Helper()
	var rows []any
	first = coreEdit(t, coreFixture(t, "playlist-own.json"), func(root map[string]any) {
		shelf := corePath(t, root, "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents", 0, "musicPlaylistShelfRenderer").(map[string]any)
		rows = shelf["contents"].([]any)
		shelf["continuations"] = []any{map[string]any{"nextContinuationData": map[string]any{"continuation": coreOwnPlaylistToken}}}
	})
	raw, err := json.Marshal(rows)
	require.NoError(t, err)
	moved := coreVideoIDs.ReplaceAllString(string(raw), `"videoId":"${1}"`)
	for _, m := range coreVideoIDs.FindAllStringSubmatch(string(raw), -1) {
		moved = strings.ReplaceAll(moved, m[1], m[1][:9]+"QQ")
	}
	second = coreWithLoggedIn(`{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":` + moved + `}}}`)
	return first, second
}

func TestOwnPlaylistFollowsItsContinuationAndIsEditable(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	first, second := coreOwnPlaylistPages(t)
	srv.browse["VL"+coreOwnPlaylistID] = first
	srv.cont[coreOwnPlaylistToken] = second
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)
	src.account = "Test Account"

	own, err := src.Playlist(coreCtx(t), coreOwnPlaylistID)
	require.NoError(t, err)
	assert.Equal(t, "My Playlist 1", own.Name)
	assert.False(t, own.ReadOnly, "an own playlist can be edited")
	assert.Equal(t, "Test Account", own.Owner)
	assert.Len(t, own.Tracks, 10, "both pages")
	assert.Equal(t, 10, own.TrackCount)
	ids := map[string]bool{}
	for _, tr := range own.Tracks {
		ids[tr.ID] = true
		assert.Equal(t, "yt", tr.Library)
	}
	assert.Len(t, ids, 10)
	assert.NotEmpty(t, own.CoverID)
	assert.Equal(t, 1, srv.count("continue:"))

	saved, err := src.CatalogPlaylist(coreCtx(t), coreSavedPlaylistID)
	require.NoError(t, err)
	assert.True(t, saved.ReadOnly, "somebody else's playlist is read-only")
	assert.Equal(t, "Daily Top Music Videos - Germany", saved.Name)
	assert.Equal(t, "YouTube Charts", saved.Owner)
	assert.Len(t, saved.Tracks, 5)
}

func TestPlaylistsListSkipsLikedMusicAndMarksOwnOnesEditable(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.account = coreFixture(t, "account.json")
	srv.cont["CONT-library-playlists-1"] = coreWithLoggedIn(`{"continuationContents":{"gridContinuation":{"items":[]}}}`)
	srv.browse[browsePlaylists] = coreEdit(t, coreFixture(t, "library-playlists.json"), func(root map[string]any) {
		grid := corePath(t, root, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "gridRenderer").(map[string]any)
		items := grid["items"].([]any)
		// A saved playlist of another account: the own card with another owner and id.
		raw, err := json.Marshal(items[2])
		require.NoError(t, err)
		other := strings.NewReplacer("Test Account", "Somebody Else", "My Playlist 1", "Saved Mix", "VLPLNzJpYDvTWq8KHkLle7DCDbYtqLD6b6AC", "VL"+coreSavedPlaylistID).Replace(string(raw))
		var card any
		require.NoError(t, json.Unmarshal([]byte(other), &card))
		grid["items"] = append(items, card)
	})
	src := coreSource(t, srv)

	got, err := src.Playlists(coreCtx(t))
	require.NoError(t, err)

	require.Len(t, got, 2, "no Liked Music, no New playlist")
	assert.Equal(t, "My Playlist 1", got[0].Name)
	assert.Equal(t, "PLNzJpYDvTWq8KHkLle7DCDbYtqLD6b6AC", got[0].ID)
	assert.False(t, got[0].ReadOnly)
	assert.Equal(t, 9, got[0].TrackCount)
	assert.Equal(t, "Saved Mix", got[1].Name)
	assert.Equal(t, coreSavedPlaylistID, got[1].ID)
	assert.True(t, got[1].ReadOnly)
	assert.Equal(t, "Somebody Else", got[1].Owner)
}
