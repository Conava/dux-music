package ytmusic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
)

// A song in favorites or a playlist is never filtered, wherever it is suggested.
func TestASavedSongIsSuggestedThoughLabelledOrByAListedArtist(t *testing.T) {
	t.Run("search", func(t *testing.T) {
		rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, "khnokW3Mw24", "mZdfvOuRvFc")
		rig.d.hide.saved = func(id string) bool { return id == "khnokW3Mw24" }

		res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
		require.NoError(t, err)
		ids := discIDs(res.Tracks, discTrackID)
		assert.Contains(t, ids, "khnokW3Mw24")
		assert.NotContains(t, ids, "mZdfvOuRvFc")
		marks := rig.d.hide.verdicts(source.AIQuery{Tracks: []source.AITrack{{ID: "khnokW3Mw24"}}})
		assert.Equal(t, []string{"khnokW3Mw24"}, marks.Tracks, "it is still known as AI")
	})
	t.Run("radio and autoplay", func(t *testing.T) {
		rig := newHideRig(t, map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": asListed(discFixture(t, "next-radio.json"))}, "D-NvQ6VJYtE")
		rig.d.hide.saved = func(string) bool { return true }

		got, err := rig.d.Radio(t.Context(), "IluRBvnYMoY", 50)
		require.NoError(t, err)
		assert.Len(t, got, 5)
		similar, err := rig.d.SimilarTracks(t.Context(), source.Track{ID: "IluRBvnYMoY"}, 5)
		require.NoError(t, err)
		assert.Len(t, similar, 4)
		assert.Len(t, rig.d.LeaveOutAI(t.Context(), similar), 4)
	})
}

// The account's own playlists aren't stored, so reading one is what tells.
func TestASongOfAnOwnAccountPlaylistCountsAsSaved(t *testing.T) {
	srv := newCoreServer(t)
	srv.browse["VL"+coreOwnPlaylistID] = coreFixture(t, "playlist-own.json")
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)

	other, err := src.CatalogPlaylist(coreCtx(t), coreSavedPlaylistID)
	require.NoError(t, err)
	own, err := src.Playlist(coreCtx(t), coreOwnPlaylistID)
	require.NoError(t, err)
	assert.True(t, src.hide.saved(own.Tracks[0].ID))
	assert.False(t, src.hide.saved(other.Tracks[0].ID), "somebody else's playlist is not the user's")
}

// Badges ask the service nothing on a metered connection.
func TestNoBadgeChecksOnAMeteredConnection(t *testing.T) {
	rig := newHideRig(t, nil, "D-NvQ6VJYtE")
	metered := true
	checks := aifilter.NewChecker(aifilter.CheckerOptions{Client: rig.labels.Client(), Base: rig.labels.URL, Metered: func() bool { return metered }})
	t.Cleanup(checks.Close)
	rig.d.hide.checks = checks
	rig.d.SetHideAI(false)
	q := source.AIQuery{Tracks: []source.AITrack{{ID: "D-NvQ6VJYtE"}}}

	got := rig.d.CheckMarkedAI(t.Context(), q)
	assert.Zero(t, rig.labels.requests())
	assert.Equal(t, []string{"D-NvQ6VJYtE"}, got.Unknown)

	metered = false
	assert.Equal(t, []string{"D-NvQ6VJYtE"}, rig.d.CheckMarkedAI(t.Context(), q).Tracks)
}
