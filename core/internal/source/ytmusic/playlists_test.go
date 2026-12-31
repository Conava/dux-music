package ytmusic

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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

const (
	coreMixID    = "RDTMAK5uy_x_4NE4ffURndRzU1M0hhti9zZk06KeKvR"
	coreMixToken = "CONT-discover-mix-1"
)

// coreMixPages serves the recorded mix and n pages of 60 songs after it, each
// naming the next one.
func coreMixPages(t *testing.T, srv *coreServer, id string, n int) {
	t.Helper()
	srv.browse["VL"+id] = coreFixture(t, "discover-mix.json")
	var row string
	coreEdit(t, coreFixture(t, "discover-mix.json"), func(root map[string]any) {
		raw, err := json.Marshal(corePath(t, root, "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents", 0, "musicPlaylistShelfRenderer", "contents", 0))
		require.NoError(t, err)
		row = string(raw)
	})
	video := coreVideoIDs.FindStringSubmatch(row)[1]
	token := coreMixToken
	for page := range n {
		rows := make([]string, 60)
		for i := range rows {
			rows[i] = strings.ReplaceAll(row, video, fmt.Sprintf("mix%04d%04d", page, i))
		}
		next := fmt.Sprintf("CONT-mix-%d", page)
		srv.cont[token] = coreWithLoggedIn(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[` + strings.Join(rows, ",") +
			`,{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"` + next + `"}}}}]}}]}`)
		token = next
	}
}

// A mix has no end; an editorial playlist has one.
func TestAMixStopsAtAHundredTracksAndAnEditorialPlaylistIsReadToItsEnd(t *testing.T) {
	const editorial = "RDCLAK5uy_k8d0XHQgAWWSZe7l7tUp0xLmEV_ncPxck"
	for _, tc := range []struct {
		name, id      string
		pages, tracks int
	}{
		{"a mix", coreMixID, 4, 100},
		{"an editorial playlist", editorial, 2, 125},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newCoreServer(t)
			coreMixPages(t, srv, tc.id, tc.pages)
			if tc.id == editorial {
				srv.cont["CONT-mix-1"] = coreWithLoggedIn(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[]}}]}`)
			}
			pl, err := coreSource(t, srv).CatalogPlaylist(coreCtx(t), tc.id)
			require.NoError(t, err)
			assert.Equal(t, "Discover Mix", pl.Name)
			assert.Equal(t, "YouTube Music", pl.Owner)
			assert.Contains(t, pl.CoverID, "/image/mixart")
			assert.True(t, pl.ReadOnly)
			assert.False(t, pl.Partial)
			assert.Len(t, pl.Tracks, tc.tracks)
			if tc.id == coreMixID {
				assert.Equal(t, 2, srv.count("continue:"), "no page after the hundredth track")
			}
		})
	}
}

func TestAPlaylistPageShowsWhatLoadedWhenALaterPageFails(t *testing.T) {
	t.Parallel()
	for name, stall := range map[string]string{"refused": "", "stalled": coreMixToken} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := newCoreServer(t)
			srv.stall = stall
			coreMixPages(t, srv, coreMixID, 0)
			src := coreSource(t, srv)

			pl, err := src.readPlaylist(coreCtx(t), coreMixID, 100*time.Millisecond)
			require.NoError(t, err)
			assert.Len(t, pl.Tracks, 5)
			assert.True(t, pl.Partial)

			ctx, cancel := context.WithTimeout(coreCtx(t), 500*time.Millisecond)
			defer cancel()
			_, err = src.Playlist(ctx, coreMixID)
			assert.Error(t, err, "a sync never takes a cut list for the whole one")
		})
	}
}

func TestAPlaylistThatCannotLoadNamesTheReason(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse["VL"+coreMixID] = coreEdit(t, coreFixture(t, "discover-mix.json"), func(root map[string]any) {
		corePath(t, root, "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer").(map[string]any)["contents"] = []any{}
	})
	src := coreSource(t, srv)

	_, err := src.CatalogPlaylist(coreCtx(t), coreMixID)
	assert.ErrorIs(t, err, errNoTracks, "a mix without tracks is a failure, not an empty playlist")
	_, err = src.Playlist(coreCtx(t), coreMixID)
	assert.ErrorIs(t, err, errNoTracks, "an empty list would delete a rule's copies")
	_, err = src.CatalogPlaylist(coreCtx(t), "RDTMAK5uy_unknown")
	assert.ErrorIs(t, err, source.ErrNotFound)

	ctx, cancel := context.WithTimeout(coreCtx(t), 0)
	defer cancel()
	_, err = src.CatalogPlaylist(ctx, coreMixID)
	assert.ErrorIs(t, err, errNoAnswer, "out of time")
	// A source of its own: a kept connection to a server that has just gone
	// ends the request another way.
	down := newCoreServer(t)
	down.Close()
	_, err = coreSource(t, down).CatalogPlaylist(coreCtx(t), coreMixID)
	assert.ErrorIs(t, err, errNoAnswer, "offline")
}
