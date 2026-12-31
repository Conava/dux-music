package ytmusic

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

const coreSavedAlbumID = "MPREbSavedAlbum1"

// coreSavedAlbums is the saved albums grid with one album, built from the
// card shape of a recorded album: the account that was recorded had none.
// The grid sits in an item section, like the recorded empty state's message.
func coreSavedAlbums(t *testing.T) []byte {
	t.Helper()
	card := map[string]any{"musicTwoRowItemRenderer": map[string]any{
		"title": map[string]any{"runs": []any{map[string]any{"text": "Random Access Memories"}}},
		"subtitle": map[string]any{"runs": []any{
			map[string]any{"text": "Album"}, map[string]any{"text": " • "},
			map[string]any{"text": "Daft Punk", "navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{
				"browseId":                              "UCRr1xG_2WIDs18a6cIiCxeA",
				"browseEndpointContextSupportedConfigs": map[string]any{"browseEndpointContextMusicConfig": map[string]any{"pageType": "MUSIC_PAGE_TYPE_ARTIST"}}}}},
			map[string]any{"text": " • "}, map[string]any{"text": "2013"},
		}},
		"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{
			"browseId":                              coreSavedAlbumID,
			"browseEndpointContextSupportedConfigs": map[string]any{"browseEndpointContextMusicConfig": map[string]any{"pageType": "MUSIC_PAGE_TYPE_ALBUM"}}}},
		"thumbnailRenderer": map[string]any{"musicThumbnailRenderer": map[string]any{"thumbnail": map[string]any{"thumbnails": []any{
			map[string]any{"url": "https://lh3.googleusercontent.com/saved=w226-h226-l90-rj", "width": 226, "height": 226}}}}},
	}}
	page := map[string]any{"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
		map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
			map[string]any{"itemSectionRenderer": map[string]any{"contents": []any{
				map[string]any{"gridRenderer": map[string]any{"items": []any{card}}}}}}}}}}}}}}}
	data, err := json.Marshal(page)
	require.NoError(t, err)
	return coreWithLoggedIn(string(data))
}

// coreLibraryServer serves the recorded library lists plus the saved album.
func coreLibraryServer(t *testing.T) *coreServer {
	t.Helper()
	srv := newCoreServer(t)
	srv.browse[browseSongs] = coreFixture(t, "library-songs.json")
	// One saved song that nobody liked: the recorded account liked them all.
	cont := coreFixture(t, "library-songs-cont.json")
	unliked := bytes.Replace(cont, []byte(`"target":{"videoId":"KgLo-4YNKEm"},"likeStatus":"LIKE"`), []byte(`"target":{"videoId":"KgLo-4YNKEm"},"likeStatus":"INDIFFERENT"`), 1)
	require.NotEqual(t, cont, unliked, "the fixture changed")
	srv.cont["CONT-library-songs-1"] = unliked
	srv.browse[browseLiked] = coreFixture(t, "liked.json")
	srv.browse[browseSavedAlbums] = coreSavedAlbums(t)
	srv.browse[browseLibraryArtist] = coreFixture(t, "library-artists.json")
	srv.cont["CONT-library-artists-1"] = coreWithLoggedIn(`{"continuationContents":{"musicShelfContinuation":{"contents":[]}}}`)
	srv.browse[browseSubscriptions] = coreFixture(t, "library-subscriptions.json")
	srv.browse[coreSavedAlbumID] = coreFixture(t, "album.json")
	return srv
}

func TestADislikeSeenInAListIsKnown(t *testing.T) {
	srv := coreLibraryServer(t)
	disliked := bytes.Replace(coreFixture(t, "library-songs.json"), []byte(`"likeStatus":"LIKE"`), []byte(`"likeStatus":"DISLIKE"`), 1)
	srv.browse[browseSongs] = disliked
	src := coreSource(t, srv)
	_, _, err := src.readTracks(coreCtx(t), browseSongs, innertube.AuthRequired)
	require.NoError(t, err)

	var known []string
	tracks, _, err := src.readTracks(coreCtx(t), browseSongs, innertube.AuthRequired)
	require.NoError(t, err)
	src.remember(tracks)
	for _, tr := range tracks {
		if src.KnownDisliked(tr.ID) {
			known = append(known, tr.ID)
		}
	}
	assert.Len(t, known, 1)
}

func TestAHeartEndsAKnownDislike(t *testing.T) {
	src := coreSource(t, coreLibraryServer(t))
	src.remember([]source.Track{{ID: "abcdefghijk", Disliked: true}})
	require.NoError(t, src.SetFavorite(coreCtx(t), "track", "abcdefghijk", true))
	assert.False(t, src.KnownDisliked("abcdefghijk"))
}

// A list longer than the app reads says so, so that nothing beyond it is
// taken for gone.
func TestAListReadOnlyInPartSaysSo(t *testing.T) {
	src := coreSource(t, coreLibraryServer(t))
	ctx := coreCtx(t)
	whole, err := src.Favorites(ctx)
	require.NoError(t, err)
	assert.False(t, whole.Cut)

	old := maxListItems
	maxListItems = 2
	defer func() { maxListItems = old }()
	part, err := src.Favorites(ctx)
	require.NoError(t, err)
	assert.True(t, part.Cut)
	page, err := src.TrackPage(ctx, source.TrackQuery{Limit: 4})
	require.NoError(t, err)
	assert.True(t, page.Cut)
	_, err = src.FollowedArtists(ctx)
	assert.Error(t, err, "a follow missing from a part would read as taken back")
}

func TestAfterTheFirstSyncLikedSongsSavedAlbumsArtistsAndPlaylistsShow(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	src := coreSource(t, srv)
	ctx := coreCtx(t)

	// The walk's order: artists, albums, then track pages until an empty one.
	artists, err := src.Artists(ctx)
	require.NoError(t, err)
	albums, err := src.Albums(ctx, "")
	require.NoError(t, err)

	var tracks []source.Track
	total := 0
	for offset := 0; ; {
		page, err := src.TrackPage(ctx, source.TrackQuery{Offset: offset, Limit: 4})
		require.NoError(t, err)
		if total != 0 {
			assert.Equal(t, total, page.Total, "Total stays the same while paging")
		}
		total = page.Total
		if len(page.Tracks) == 0 {
			break
		}
		tracks = append(tracks, page.Tracks...)
		offset += len(page.Tracks)
	}

	// 4 saved songs + 5 more on the continuation + 1 liked song that isn't
	// saved + the saved album's 5 tracks; 4 liked songs are also saved.
	assert.Equal(t, 15, total)
	assert.Len(t, tracks, 15)
	ids := map[string]bool{}
	for _, tr := range tracks {
		assert.False(t, ids[tr.ID], "%s listed twice", tr.ID)
		ids[tr.ID] = true
		assert.Equal(t, "yt", tr.Library)
	}

	byID := map[string]source.Track{}
	for _, tr := range tracks {
		byID[tr.ID] = tr
	}
	assert.True(t, byID["8MXasMJ_UDu"].Favorite, "a saved song that is liked")
	assert.True(t, byID["VN7FKHN3ENZ"].Favorite, "a liked song that isn't in the saved list")
	assert.False(t, byID["KgLo-4YNKEm"].Favorite, "a saved song nobody liked is no favorite")
	album := byID["IluRBvnYMoY"]
	assert.Equal(t, 1, album.TrackNo)
	assert.Equal(t, coreSavedAlbumID, album.AlbumID)
	assert.Equal(t, "Random Access Memories", album.Album)
	assert.Equal(t, "Daft Punk", album.AlbumArtist)
	assert.Equal(t, 2013, album.Year)
	assert.False(t, album.Favorite)

	var saved *source.Album
	for i := range albums {
		if albums[i].ID == coreSavedAlbumID {
			saved = &albums[i]
		}
	}
	require.NotNil(t, saved, "the saved album is listed")
	assert.True(t, saved.Favorite)
	assert.Equal(t, 5, saved.TrackCount)
	require.Len(t, albums, 1, "the list holds the saved albums only")
	liked := 0
	for _, tr := range tracks {
		if tr.AlbumID != "" && tr.AlbumID != coreSavedAlbumID {
			liked++
			assert.NotEmpty(t, tr.Album, "a library song keeps its album")
		}
	}
	assert.Positive(t, liked, "songs of albums that aren't saved are still tracks with their album id")

	byArtist := map[string]source.Artist{}
	for _, a := range artists {
		byArtist[a.ID] = a
	}
	require.Contains(t, byArtist, "UCRr1xG_2WIDs18a6cIiCxeA")
	assert.Equal(t, 1, byArtist["UCRr1xG_2WIDs18a6cIiCxeA"].AlbumCount)
	assert.True(t, byArtist["UCiZ8cjwraSUaPTwITehZiEg"].Favorite, "a subscription is a favorite artist")
	assert.False(t, strings.HasPrefix(artists[0].ID, "MPLA"), "library artist ids lose their prefix")
}

func TestWithNoSavedAlbumsTheAlbumsListIsEmptyAndTheTracksAreAllThere(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	srv.browse[browseSavedAlbums] = coreWithLoggedIn(`{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"gridRenderer":{"items":[]}}]}}}}]}}}`)
	src := coreSource(t, srv)
	ctx := coreCtx(t)

	albums, err := src.Albums(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, albums)
	page, err := src.TrackPage(ctx, source.TrackQuery{Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, 10, page.Total, "the saved and liked songs, with no album's tracks added")
	withAlbum := 0
	for _, tr := range page.Tracks {
		if tr.AlbumID != "" {
			withAlbum++
		}
	}
	assert.Positive(t, withAlbum)
}

func TestCatalogChangedSeesAListsFirstPageChange(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	src := coreSource(t, srv)
	ctx := coreCtx(t)

	changed, stamp, err := src.CatalogChanged(ctx, "")
	require.NoError(t, err)
	assert.True(t, changed, "the first check always asks for a read")
	require.NotEmpty(t, stamp)

	changed, again, err := src.CatalogChanged(ctx, stamp)
	require.NoError(t, err)
	assert.False(t, changed, "identical first pages")
	assert.Equal(t, stamp, again)

	// A song saved since: the first page of the songs list has another id.
	srv.mu.Lock()
	srv.browse[browseSongs] = bytes.ReplaceAll(srv.browse[browseSongs], []byte("8MXasMJ_UDu"), []byte("NEWSONG0001"))
	srv.mu.Unlock()
	changed, next, err := src.CatalogChanged(ctx, stamp)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.NotEqual(t, stamp, next)
	assert.False(t, src.CatalogBusy(ctx))
}

func TestTrackPageSortsByTitleAndFallsBackToItsOwnOrder(t *testing.T) {
	t.Parallel()
	src := coreSource(t, coreLibraryServer(t))
	ctx := coreCtx(t)

	byTitle, err := src.TrackPage(ctx, source.TrackQuery{Sort: source.SortTitle, Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, source.SortTitle, byTitle.Sort)
	titles := make([]string, len(byTitle.Tracks))
	for i, tr := range byTitle.Tracks {
		titles[i] = strings.ToLower(tr.Title)
	}
	assert.IsNonDecreasing(t, titles)

	added, err := src.TrackPage(ctx, source.TrackQuery{Sort: source.SortAdded, Limit: 3})
	require.NoError(t, err)
	assert.Equal(t, source.SortNone, added.Sort, "no date to sort by")
	assert.Len(t, added.Tracks, 3)
	assert.Equal(t, byTitle.Total, added.Total)
}

func TestAlbumReadsTheAlbumPage(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse[coreSavedAlbumID] = coreFixture(t, "album.json")
	src := coreSource(t, srv)

	a, err := src.Album(coreCtx(t), coreSavedAlbumID)
	require.NoError(t, err)

	assert.Equal(t, "Random Access Memories", a.Name)
	assert.Equal(t, "Daft Punk", a.Artist)
	assert.Equal(t, 2013, a.Year)
	assert.Equal(t, "https://yt3.googleusercontent.com/N55arCGj69gtw6thXK8JUPisxoVYiwuIEQ7I6SGlkEyNcSJ7xIWPe76Vuu1SiUqRyx5w9qvR_zV8fV3CWQ", a.CoverID)
	require.Len(t, a.Tracks, 5)
	assert.Equal(t, []int{1, 2, 3, 4, 5}, []int{a.Tracks[0].TrackNo, a.Tracks[1].TrackNo, a.Tracks[2].TrackNo, a.Tracks[3].TrackNo, a.Tracks[4].TrackNo})
	assert.Equal(t, 5, a.TrackCount)

	_, err = src.Album(coreCtx(t), "MPREbUnknown1")
	assert.ErrorIs(t, err, source.ErrNotFound)
	_, err = src.Album(coreCtx(t), "../etc")
	assert.ErrorIs(t, err, source.ErrNotFound)
}

func TestListThatFailsFailsTheWholeReadSoNothingIsRemoved(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	delete(srv.browse, browseSubscriptions)
	src := coreSource(t, srv)

	_, err := src.Artists(coreCtx(t))
	assert.Error(t, err)
	_, err = src.TrackPage(coreCtx(t), source.TrackQuery{Limit: 10})
	assert.Error(t, err, "no partial library to page through")
}

func TestASnapshotIsKeptAndALikeMakesTheNextWalkReadAgain(t *testing.T) {
	t.Parallel()
	st := testenv.NewSteps(t)
	srv := coreLibraryServer(t)
	src := coreSource(t, srv)
	ctx := coreCtx(t)

	st.Step("an old snapshot is rebuilt from the lists, saved albums are read once")
	_, err := src.Artists(ctx)
	require.NoError(st, err)
	src.mu.Lock()
	src.snap.built = src.snap.built.Add(-time.Hour) // the next walk starts a new snapshot
	src.mu.Unlock()
	_, err = src.Artists(ctx)
	require.NoError(st, err)

	assert.Equal(st, 2, srv.count("browse:"+browseSongs), "lists are read for every snapshot")
	assert.Equal(st, 1, srv.count("browse:"+coreSavedAlbumID), "an album's tracks are kept")

	st.Step("a walk under way keeps its snapshot after a like, the next one reads again")
	_, err = src.Artists(ctx)
	require.NoError(st, err)
	require.NoError(st, src.SetFavorite(ctx, source.ItemTrack, "NEWSONG0001", true))
	_, err = src.TrackPage(ctx, source.TrackQuery{Offset: 4, Limit: 4})
	require.NoError(st, err)
	assert.Equal(st, 2, srv.count("browse:"+browseLiked), "a walk's later pages keep its snapshot")
	_, err = src.Artists(ctx)
	require.NoError(st, err)
	assert.Equal(st, 3, srv.count("browse:"+browseLiked), "the next walk reads the liked songs again")
}

func TestConcurrentReadsShareOneSnapshotBuild(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	src := coreSource(t, srv)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_, errs[i] = src.Artists(t.Context())
				return
			}
			_, errs[i] = src.TrackPage(t.Context(), source.TrackQuery{Limit: 5})
		}()
	}
	wg.Wait()

	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, 1, srv.count("browse:"+browseSongs), "one build for all readers")
}

func TestAWalkNeverJoinsABuildThatStartedBeforeALike(t *testing.T) {
	t.Parallel()
	srv := coreLibraryServer(t)
	src := coreSource(t, srv)

	stale := &snapshotFlight{done: make(chan struct{})}
	src.mu.Lock()
	src.flight = stale
	src.mu.Unlock()
	src.dropSnapshot() // the like lands while that build runs

	got := make(chan *snapshot, 1)
	go func() {
		sn, _ := src.current(t.Context(), startMaxAge)
		got <- sn
	}()
	time.Sleep(50 * time.Millisecond)
	stale.snap = &snapshot{built: time.Now()}
	src.mu.Lock()
	src.flight = nil
	src.mu.Unlock()
	close(stale.done)

	sn := <-got
	require.NotNil(t, sn)
	assert.NotSame(t, stale.snap, sn, "the walk builds its own snapshot")
}
