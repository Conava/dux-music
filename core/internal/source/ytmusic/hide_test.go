package ytmusic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/aifilter"
	"github.com/Conava/dux-music/core/internal/testenv"
)

const (
	// realArtist is the artist of most fixtures; the tests list a made-up
	// channel in its place.
	realArtist   = "UCRr1xG_2WIDs18a6cIiCxeA"
	listedArtist = "UCLLLLLLLLLLLLLLLLLLLLLL"
)

// aiOverlay is the badge the service puts on a labelled track, trimmed to
// the path the filter reads.
const aiOverlay = `{"subtitleBadges":[{"musicInlineBadgeRenderer":{"onTap":{"elementsCommand":{"showActionSheetCommand":{"listOption":[{"type":{"componentType":{"model":{"musicInfoPanelDetailsModel":{"infoPanelDetailsViewModel":{"bodyText":{"commandRuns":[{"onTap":{"innertubeCommand":{"urlEndpoint":{"url":"//support.google.com/youtube/answer/15447836?hl=en"}}}}]}}}}}}}]}}}}}]}`

// labelService answers the next endpoint like the service: the labelled
// videos carry the AI badge. delay holds every answer; status fails them.
type labelService struct {
	*httptest.Server
	mu       sync.Mutex
	labelled map[string]bool
	asked    []string
	heads    int
	status   int
	delay    time.Duration
}

func newLabelService(t *testing.T, labelled ...string) *labelService {
	s := &labelService{labelled: map[string]bool{}}
	for _, id := range labelled {
		s.labelled[id] = true
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			s.mu.Lock()
			s.heads++
			s.mu.Unlock()
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			VideoID string `json:"videoId"`
		}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.asked = append(s.asked, body.VideoID)
		status, delay, ai := s.status, s.delay, s.labelled[body.VideoID]
		s.mu.Unlock()
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		overlay := "{}"
		if ai {
			overlay = aiOverlay
		}
		_, _ = fmt.Fprintf(w, `{"currentVideoEndpoint":{"watchEndpoint":{"videoId":%q}},"playerOverlays":{"playerOverlayRenderer":%s}}`,
			body.VideoID, overlay)
	}))
	t.Cleanup(s.Close)
	return s
}

// opened is how many times the connection was opened ahead of a check.
func (s *labelService) opened() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heads
}

func (s *labelService) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

// hideRig is a discovery with the filter on, a blocklist holding listedArtist
// and a label service.
type hideRig struct {
	d      *discovery
	tube   *discTube
	labels *labelService
	list   *aifilter.List
}

func listText(ids ...string) string {
	return "! test list\n" + strings.Join(ids, "\n") + "\n"
}

func newHideRig(t *testing.T, routes map[string]string, labelled ...string) *hideRig {
	t.Helper()
	d, f, _ := newTestDiscovery(t, routes)
	lists := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(listText(listedArtist)))
	}))
	t.Cleanup(lists.Close)
	labels := newLabelService(t, labelled...)
	list := aifilter.NewList(aifilter.ListOptions{URL: lists.URL, Dir: t.TempDir(), Client: lists.Client(), MinIDs: 1})
	require.NoError(t, list.Refresh(t.Context()))
	checks := aifilter.NewChecker(aifilter.CheckerOptions{Client: labels.Client(), Base: labels.URL, Dir: t.TempDir(), Timeout: time.Second})
	d.hide = &hider{sharedFilter: &sharedFilter{list: list, checks: checks}}
	// before the servers close: they wait for the requests in flight
	t.Cleanup(list.Close)
	t.Cleanup(checks.Close)
	d.SetHideAI(true)
	return &hideRig{d: d, tube: f, labels: labels, list: list}
}

func asListed(s string) string { return strings.ReplaceAll(s, realArtist, listedArtist) }

func TestSearchLeavesOutAListedArtistAndWhatItMade(t *testing.T) {
	routes := map[string]string{"search q": asListed(discFixture(t, "search-all.json"))}
	rig := newHideRig(t, routes)

	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"UClYV6hHlupm_S_ObS1W-DYw"}, discIDs(res.Artists, func(a source.Artist) string { return a.ID }))
	assert.Empty(t, res.Albums, "the albums are all by the listed artist")
	assert.Empty(t, res.Tracks)

	rig.d.SetHideAI(false)
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Artists, 2, "off shows everything again without a rebuild")
	assert.Len(t, res.Albums, 2)
	assert.Len(t, res.Tracks, 6)

	rig.d.SetHideAI(true)
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Empty(t, res.Tracks, "on again applies at once")
}

func TestSearchPagesLeaveOutAListedArtist(t *testing.T) {
	for kind, file := range map[string]string{"tracks": "search-songs.json", "albums": "search-albums.json", "artists": "search-artists.json"} {
		t.Run(kind, func(t *testing.T) {
			rig := newHideRig(t, map[string]string{"search q " + searchFilters[kind]: asListed(discFixture(t, file))})
			page, err := rig.d.CatalogSearchPage(t.Context(), "q", kind, "")
			require.NoError(t, err)
			ids := fmt.Sprint(page.Tracks, page.Albums, page.Artists)
			assert.NotContains(t, ids, listedArtist)
			rig.d.SetHideAI(false)
			page, err = rig.d.CatalogSearchPage(t.Context(), "q", kind, "")
			require.NoError(t, err)
			assert.Contains(t, fmt.Sprint(page.Tracks, page.Albums, page.Artists), listedArtist, "off shows the artist")
		})
	}
}

func TestSearchChecksTracksBeforeShowingThemSoALabelledOneNeverAppears(t *testing.T) {
	routes := map[string]string{"search q": discFixture(t, "search-all.json")}
	rig := newHideRig(t, routes, "khnokW3Mw24", "mZdfvOuRvFc")

	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"52fNscjkST4", "iNjGNNoUjkk", "4j064xpolDw", "RRMbhEdmhYw"}, discIDs(res.Tracks, discTrackID),
		"the first answer already lacks the labelled tracks")
	assert.Equal(t, 6, rig.labels.requests(), "one request per track")

	_, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Equal(t, 6, rig.labels.requests(), "a repeat asks nothing")

	rig.d.SetHideAI(false)
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Tracks, 6, "off shows them, the verdicts stay")
}

func TestSearchPageChecksTracksBeforeShowingThem(t *testing.T) {
	routes := map[string]string{"search q " + searchFilters["tracks"]: discFixture(t, "search-songs.json")}
	probe := newHideRig(t, routes)
	all, err := probe.d.CatalogSearchPage(t.Context(), "q", "tracks", "")
	require.NoError(t, err)
	require.NotEmpty(t, all.Tracks)

	rig := newHideRig(t, routes, all.Tracks[0].ID)
	page, err := rig.d.CatalogSearchPage(t.Context(), "q", "tracks", "")
	require.NoError(t, err)
	assert.Len(t, page.Tracks, len(all.Tracks)-1)
	assert.NotContains(t, discIDs(page.Tracks, discTrackID), all.Tracks[0].ID, "never shown on the first answer")
}

// A check that isn't back in time holds nothing up, and counts the next time.
func TestASearchDoesNotWaitPastItsBudgetForLabels(t *testing.T) {
	st := testenv.NewSteps(t)
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, daftTracks...)
	rig.labels.delay = 900 * time.Millisecond
	rig.d.hide.budget = 200 * time.Millisecond

	st.Step("what isn't decided by the budget is shown")
	start := time.Now()
	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(st, err)
	assert.Less(st, time.Since(start), 800*time.Millisecond, "the answer doesn't wait past its budget")
	assert.Len(st, res.Artists, 2)
	assert.Len(st, res.Tracks, 6)

	st.Step("the late verdicts apply to the next answer")
	require.Eventually(st, func() bool {
		return !slices.ContainsFunc(daftTracks, func(id string) bool { return rig.d.hide.checks.Known(id) != aifilter.AI })
	}, testenv.Wait, 10*time.Millisecond)
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(st, err)
	assert.Empty(st, res.Tracks)
	assert.Len(st, res.Artists, 1)
}

func TestAFailingLabelServiceShowsTracksAtOnce(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, "khnokW3Mw24")
	rig.labels.status = 500
	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Tracks, 6)

	// While the checker backs off nothing waits for it.
	rig.labels.delay = 5 * time.Second
	start := time.Now()
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Tracks, 6)
	assert.Less(t, time.Since(start), time.Second)
}

func TestAnArtistPageChecksItsTopTracks(t *testing.T) {
	rig := newHideRig(t, map[string]string{"browse " + realArtist: discFixture(t, "artist.json")}, "khnokW3Mw24")
	page, err := rig.d.CatalogArtist(t.Context(), realArtist)
	require.NoError(t, err)
	assert.Len(t, page.TopTracks, 4)
	assert.NotContains(t, discIDs(page.TopTracks, discTrackID), "khnokW3Mw24")
}

func TestARadioKeepsItsSeedAndLeavesOutListedArtistsAndLabelledTracks(t *testing.T) {
	routes := map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": asListed(discFixture(t, "next-radio.json"))}
	rig := newHideRig(t, routes, "D-NvQ6VJYtE")

	got, err := rig.d.Radio(t.Context(), "IluRBvnYMoY", 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"IluRBvnYMoY", "s3a4OQR-10M", "WuzkuHDrBAo"}, discIDs(got, discTrackID),
		"the seed stays though its artist is listed, the other tracks by that artist and the labelled one leave")

	similar, err := rig.d.SimilarTracks(t.Context(), source.Track{ID: "IluRBvnYMoY"}, 5)
	require.NoError(t, err)
	assert.Equal(t, []string{"s3a4OQR-10M", "WuzkuHDrBAo"}, discIDs(similar, discTrackID))

	rig.d.SetHideAI(false)
	all, err := rig.d.Radio(t.Context(), "IluRBvnYMoY", 50)
	require.NoError(t, err)
	assert.Len(t, all, 5)
}

// Labels never fail a radio or hold it longer than the budget or the caller allows.
func TestARadioDoesntWaitPastItsBudgetForLabels(t *testing.T) {
	for _, tc := range []struct {
		name             string
		budget, deadline time.Duration
	}{
		{"its own budget", 150 * time.Millisecond, time.Minute},
		{"the caller's deadline", 0, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newHideRig(t, map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": discFixture(t, "next-radio.json")}, "D-NvQ6VJYtE")
			rig.labels.delay = 5 * time.Second
			if tc.budget > 0 {
				rig.d.hide.budget = tc.budget
			}
			ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
			defer cancel()
			start := time.Now()
			got, err := rig.d.Radio(ctx, "IluRBvnYMoY", 50)
			require.NoError(t, err)
			assert.Less(t, time.Since(start), 2*time.Second)
			assert.Len(t, got, 5, "what isn't known by then is let through")
		})
	}
}

func TestAnArtistPageLeavesOutListedSimilarArtistsAndCollaborations(t *testing.T) {
	other := "UCJw8VyO6e3v6S0327AsgwcQ"
	page := discFixture(t, "artist.json")
	routes := map[string]string{"browse " + other: strings.ReplaceAll(page, realArtist, other)}
	rig := newHideRig(t, routes)
	rig.list = nil
	// The artist's own related list names listedArtist where the fixture
	// names another channel.
	routes["browse "+other] = strings.ReplaceAll(routes["browse "+other], "UCTeQHMg70EcOb26_h81iAgg", listedArtist)
	d, _, _ := newTestDiscovery(t, routes)
	d.hide = rig.d.hide
	d.SetHideAI(true)

	got, err := d.CatalogArtist(t.Context(), other)
	require.NoError(t, err)
	for _, r := range got.Related {
		assert.NotEqual(t, listedArtist, r.ID)
	}
	d.SetHideAI(false)
	got, err = d.CatalogArtist(t.Context(), other)
	require.NoError(t, err)
	var ids []string
	for _, r := range got.Related {
		ids = append(ids, r.ID)
	}
	assert.Contains(t, ids, listedArtist, "off shows them again")
}

// The page the user opened shows everything, a labelled song too.
func TestAListedArtistsOwnPageStaysWhole(t *testing.T) {
	rig := newHideRig(t, map[string]string{"browse " + listedArtist: asListed(discFixture(t, "artist.json"))}, "khnokW3Mw24")
	rig.d.hide.checks.Check(t.Context(), []string{"khnokW3Mw24"}, time.Second)
	require.Equal(t, aifilter.AI, rig.d.hide.checks.Known("khnokW3Mw24"))
	on, err := rig.d.CatalogArtist(t.Context(), listedArtist)
	require.NoError(t, err)
	assert.Len(t, on.TopTracks, 5)
	assert.Contains(t, discIDs(on.TopTracks, discTrackID), "khnokW3Mw24")
	require.NotEmpty(t, on.Sections)
	assert.Len(t, on.Sections[0].Albums, 5)

	rig.d.SetHideAI(false)
	whole, err := rig.d.CatalogArtist(t.Context(), listedArtist)
	require.NoError(t, err)
	assert.Len(t, on.Related, len(whole.Related))
}

func TestHidingCoversShelvesFromTheBackgroundBuildToWhatIsShown(t *testing.T) {
	st := testenv.NewSteps(t)
	rig := newHideRig(t, map[string]string{}, "labelled001")

	st.Step("a shelf built in the background is checked before it is opened")
	track := func(id, artist string) source.ShelfItem {
		return source.ShelfItem{Type: "track", Track: &source.Track{ID: id, ArtistID: artist}}
	}
	rig.d.hide.prefetch(source.Shelf{Items: []source.ShelfItem{
		track("labelled001", realArtist), track("cleantrack1", realArtist), track("listedtrack", listedArtist),
	}})
	require.Eventually(st, func() bool {
		return rig.d.hide.checks.Known("labelled001") == aifilter.AI && rig.d.hide.checks.Known("cleantrack1") == aifilter.Clean
	}, testenv.Wait, 5*time.Millisecond)
	assert.Equal(st, 2, rig.labels.requests(), "the listed artist's track needs no check")

	st.Step("an opened shelf leaves out listed artists and labelled tracks, until switched off")
	byListed := source.Track{ID: "listedtrk01", ArtistID: listedArtist}
	collab := source.Track{ID: "collabtrk001", ArtistID: "UCfine", Artists: []source.ArtistRef{{ID: "UCfine"}, {ID: listedArtist}}}
	fine := source.Track{ID: "finetrack001", ArtistID: "UCfine"}
	shelf := source.Shelf{ID: "s", Items: []source.ShelfItem{
		{Type: source.ItemTrack, Track: &byListed},
		{Type: source.ItemTrack, Track: &collab},
		{Type: source.ItemTrack, Track: &source.Track{ID: "labelled001"}},
		{Type: source.ItemTrack, Track: &fine},
		{Type: source.ItemAlbum, Album: &source.Album{ID: "al1", ArtistID: listedArtist}},
		{Type: source.ItemAlbum, Album: &source.Album{ID: "al2", ArtistID: "UCfine"}},
		{Type: source.ItemArtist, Artist: &source.Artist{ID: listedArtist}},
		{Type: source.ItemArtist, Artist: &source.Artist{ID: "UCfine"}},
		{Type: source.ItemPlaylist, Playlist: &source.Playlist{ID: "pl"}},
	}}
	got := rig.d.hide.shelf(t.Context(), shelf)
	var kept []string
	for _, it := range got.Items {
		switch {
		case it.Track != nil:
			kept = append(kept, it.Track.ID)
		case it.Album != nil:
			kept = append(kept, it.Album.ID)
		case it.Artist != nil:
			kept = append(kept, it.Artist.ID)
		case it.Playlist != nil:
			kept = append(kept, it.Playlist.ID)
		}
	}
	assert.Equal(st, []string{"finetrack001", "al2", "UCfine", "pl"}, kept)
	assert.Len(st, shelf.Items, 9, "the answer the cache holds isn't changed")

	rig.d.SetHideAI(false)
	assert.Len(st, rig.d.hide.shelf(t.Context(), shelf).Items, 9)

	st.Step("nothing is asked while the option is off")
	rig.d.hide.prefetch(source.Shelf{Items: []source.ShelfItem{{Type: "track", Track: &source.Track{ID: "othertrack1", ArtistID: realArtist}}}})
	time.Sleep(50 * time.Millisecond)
	assert.Equal(st, 2, rig.labels.requests())
}

func TestWhatTheUserOpensOrOwnsIsNeverHidden(t *testing.T) {
	album := asListed(discFixture(t, "album.json"))
	rig := newHideRig(t, map[string]string{"browse MPREb_K8qWMWVqXGi": album}, "ajGKWk0auOc")
	rig.d.hide.checks.Check(t.Context(), []string{"ajGKWk0auOc"}, 0)
	require.Equal(t, aifilter.AI, rig.d.hide.checks.Known("ajGKWk0auOc"))

	s, _ := newShelfSource(t, map[string]string{"browse MPREb_K8qWMWVqXGi": album}, nil)
	s.discovery.hide = rig.d.hide
	got, err := s.CatalogAlbum(t.Context(), "MPREb_K8qWMWVqXGi")
	require.NoError(t, err)
	assert.Len(t, got.Tracks, 5, "an album opened directly lists every track")
	var ids []string
	for _, tr := range got.Tracks {
		ids = append(ids, tr.ID)
	}
	assert.Contains(t, ids, "ajGKWk0auOc")
}

func TestNoListAndNoLabelsLeaveEverythingVisible(t *testing.T) {
	d, _, _ := newTestDiscovery(t, map[string]string{"search q": asListed(discFixture(t, "search-all.json"))})
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	list := aifilter.NewList(aifilter.ListOptions{URL: down.URL, Dir: t.TempDir(), MinIDs: 1})
	checks := aifilter.NewChecker(aifilter.CheckerOptions{Base: down.URL})
	t.Cleanup(list.Close)
	t.Cleanup(checks.Close)
	d.hide = &hider{sharedFilter: &sharedFilter{list: list, checks: checks}}
	d.SetHideAI(true)
	res, err := d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Tracks, 6)
	assert.Len(t, res.Artists, 2)
}

func TestTheNextSearchPageIsReadAndCheckedWhileTheFirstIsShown(t *testing.T) {
	routes := map[string]string{
		"search q " + searchFilters["tracks"]: discFixture(t, "search-songs-page.json"),
		"search":                              discFixture(t, "search-songs-cont.json"),
	}
	probe := newHideRig(t, routes)
	p1, err := probe.d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, "")
	require.NoError(t, err)
	require.NotEmpty(t, p1.Cursor)
	p2, err := probe.d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, p1.Cursor)
	require.NoError(t, err)
	require.NotEmpty(t, p2.Tracks)
	labelled := p2.Tracks[0].ID

	rig := newHideRig(t, routes, labelled)
	rig.labels.delay = 300 * time.Millisecond
	first, err := rig.d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return rig.labels.requests() >= len(first.Tracks)+len(p2.Tracks) }, testenv.Wait, 10*time.Millisecond,
		"the next page's tracks are asked about before it is requested")
	time.Sleep(400 * time.Millisecond)

	next, err := rig.d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, first.Cursor)
	require.NoError(t, err)
	assert.NotContains(t, discIDs(next.Tracks, discTrackID), labelled)
	assert.Len(t, next.Tracks, len(p2.Tracks)-1)
	assert.Equal(t, 1, rig.tube.count("search"), "the page was read once")
}
