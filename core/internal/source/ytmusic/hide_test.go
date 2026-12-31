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

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

// What the list and the labels leave out, and that switching off brings it back
// without reading anything anew.
func TestHidingLeavesOutListedArtistsAndLabelledTracks(t *testing.T) {
	const radio, other = "next IluRBvnYMoY RDAMVMIluRBvnYMoY", "UCJw8VyO6e3v6S0327AsgwcQ"
	probe := newHideRig(t, map[string]string{"search q " + searchFilters["tracks"]: discFixture(t, "search-songs.json")})
	songs, err := probe.d.CatalogSearchPage(t.Context(), "q", "tracks", "")
	require.NoError(t, err)
	require.NotEmpty(t, songs.Tracks)

	// the artist's own related list names listedArtist where the fixture names another channel
	related := strings.ReplaceAll(strings.ReplaceAll(discFixture(t, "artist.json"), realArtist, other), "UCTeQHMg70EcOb26_h81iAgg", listedArtist)
	search := func(d *discovery) (ids []string, err error) {
		res, err := d.CatalogSearch(t.Context(), "q", 10)
		ids = append(discIDs(res.Artists, func(a source.Artist) string { return a.ID }), discIDs(res.Tracks, discTrackID)...)
		return append(ids, discIDs(res.Albums, func(a source.Album) string { return a.ArtistID })...), err
	}
	page := func(kind string) func(*discovery) ([]string, error) {
		return func(d *discovery) ([]string, error) {
			p, err := d.CatalogSearchPage(t.Context(), "q", kind, "")
			ids := discIDs(p.Artists, func(a source.Artist) string { return a.ID })
			ids = append(ids, discIDs(p.Albums, func(a source.Album) string { return a.ArtistID })...)
			return append(append(ids, discIDs(p.Tracks, func(tr source.Track) string { return tr.ArtistID })...), discIDs(p.Tracks, discTrackID)...), err
		}
	}
	kindRoute := func(kind, file string) map[string]string {
		return map[string]string{"search q " + searchFilters[kind]: asListed(discFixture(t, file))}
	}
	artist := func(id string) func(*discovery) ([]string, error) {
		return func(d *discovery) ([]string, error) {
			p, err := d.CatalogArtist(t.Context(), id)
			ids := discIDs(p.TopTracks, discTrackID)
			return append(ids, discIDs(p.Related, func(a source.Artist) string { return a.ID })...), err
		}
	}
	for name, tc := range map[string]struct {
		routes   map[string]string
		labelled []string
		call     func(*discovery) ([]string, error)
		gone     []string // left out while hiding
		stays    []string // shown either way
	}{
		"a search": {map[string]string{"search q": asListed(discFixture(t, "search-all.json"))}, nil, search,
			[]string{listedArtist, "khnokW3Mw24"}, []string{"UClYV6hHlupm_S_ObS1W-DYw"}},
		"labelled tracks in a search": {map[string]string{"search q": discFixture(t, "search-all.json")}, []string{"khnokW3Mw24", "mZdfvOuRvFc"}, search,
			[]string{"khnokW3Mw24", "mZdfvOuRvFc"}, []string{"52fNscjkST4", "iNjGNNoUjkk", "4j064xpolDw", "RRMbhEdmhYw"}},
		"a page of songs":   {kindRoute("tracks", "search-songs.json"), nil, page("tracks"), []string{listedArtist}, nil},
		"a page of albums":  {kindRoute("albums", "search-albums.json"), nil, page("albums"), []string{listedArtist}, nil},
		"a page of artists": {kindRoute("artists", "search-artists.json"), nil, page("artists"), []string{listedArtist}, nil},
		"a labelled song on a page": {map[string]string{"search q " + searchFilters["tracks"]: discFixture(t, "search-songs.json")}, []string{songs.Tracks[0].ID}, page("tracks"),
			[]string{songs.Tracks[0].ID}, nil},
		"a radio keeps its seed": {map[string]string{radio: asListed(discFixture(t, "next-radio.json"))}, []string{"D-NvQ6VJYtE"},
			func(d *discovery) ([]string, error) {
				got, err := d.Radio(t.Context(), "IluRBvnYMoY", 50)
				return discIDs(got, discTrackID), err
			}, []string{"D-NvQ6VJYtE", "IuwwuuvnvCs"}, []string{"IluRBvnYMoY", "s3a4OQR-10M", "WuzkuHDrBAo"}},
		"similar tracks": {map[string]string{radio: asListed(discFixture(t, "next-radio.json"))}, nil,
			func(d *discovery) ([]string, error) {
				got, err := d.SimilarTracks(t.Context(), source.Track{ID: "IluRBvnYMoY"}, 5)
				return discIDs(got, discTrackID), err
			}, []string{"IuwwuuvnvCs"}, []string{"s3a4OQR-10M", "WuzkuHDrBAo"}},
		"an artist's top songs": {map[string]string{"browse " + realArtist: discFixture(t, "artist.json")}, []string{"khnokW3Mw24"}, artist(realArtist),
			[]string{"khnokW3Mw24"}, nil},
		"an artist's similar artists": {map[string]string{"browse " + other: related}, nil, artist(other), []string{listedArtist}, nil},
		// the page the user opened shows everything
		"a listed artist's own page": {map[string]string{"browse " + listedArtist: asListed(discFixture(t, "artist.json"))}, []string{"khnokW3Mw24"}, artist(listedArtist),
			nil, []string{"khnokW3Mw24"}},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newHideRig(t, tc.routes, tc.labelled...)
			if tc.gone == nil {
				rig.d.hide.checks.Check(t.Context(), tc.labelled, time.Second)
			}
			on, err := tc.call(rig.d)
			require.NoError(t, err)
			rig.d.SetHideAI(false)
			off, err := tc.call(rig.d)
			require.NoError(t, err)
			for _, id := range tc.gone {
				assert.NotContains(t, on, id)
			}
			for _, id := range tc.stays {
				assert.Contains(t, on, id)
				assert.Contains(t, off, id)
			}
			if tc.gone == nil {
				assert.ElementsMatch(t, off, on)
			} else {
				assert.Greater(t, len(off), len(on))
				assert.Subset(t, off, on)
			}
			rig.d.SetHideAI(true)
			again, err := tc.call(rig.d)
			require.NoError(t, err)
			assert.Equal(t, on, again, "on again applies at once")
		})
	}
}

// A check that isn't back in time, or a service that is down, holds nothing up.
func TestLabelsHoldNoAnswerPastTheBudget(t *testing.T) {
	const radio = "next IluRBvnYMoY RDAMVMIluRBvnYMoY"
	pages := radioPagesRoutes(t)
	for name, tc := range map[string]struct {
		routes           map[string]string
		delay, budget    time.Duration
		status           int
		deadline, within time.Duration
		tracks           int // at least
		radio            bool
	}{
		"a search's own budget":      {map[string]string{"search q": discFixture(t, "search-all.json")}, 900 * time.Millisecond, 200 * time.Millisecond, 0, time.Minute, time.Second, 6, false},
		"a failing label service":    {map[string]string{"search q": discFixture(t, "search-all.json")}, 0, 0, 500, time.Minute, time.Second, 6, false},
		"a radio's own budget":       {map[string]string{radio: discFixture(t, "next-radio.json")}, 5 * time.Second, 150 * time.Millisecond, 0, time.Minute, 2 * time.Second, 5, true},
		"the caller's deadline":      {map[string]string{radio: discFixture(t, "next-radio.json")}, 5 * time.Second, 0, 0, time.Second, 2 * time.Second, 5, true},
		"once for all a radio pages": {pages, 5 * time.Second, 500 * time.Millisecond, 0, time.Minute, 1500 * time.Millisecond, 11, true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newHideRig(t, tc.routes, daftTracks...)
			if !strings.Contains(name, "search") && tc.status == 0 {
				rig = newHideRig(t, tc.routes, "D-NvQ6VJYtE")
			}
			rig.labels.delay, rig.labels.status = tc.delay, tc.status
			if tc.budget > 0 {
				rig.d.hide.budget = tc.budget
			}
			ask := func() (int, []string) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
				defer cancel()
				start := time.Now()
				var tracks []source.Track
				var artists []source.Artist
				var err error
				if tc.radio {
					tracks, err = rig.d.Radio(ctx, "IluRBvnYMoY", 50)
				} else {
					var res source.CatalogResult
					res, err = rig.d.CatalogSearch(ctx, "q", 10)
					tracks, artists = res.Tracks, res.Artists
				}
				require.NoError(t, err)
				assert.Less(t, time.Since(start), tc.within)
				return len(tracks), discIDs(artists, func(a source.Artist) string { return a.ID })
			}
			n, _ := ask()
			assert.GreaterOrEqual(t, n, tc.tracks, "what isn't known by then is let through")
			switch {
			case tc.status != 0:
				// while the checker backs off nothing waits for it
				rig.labels.delay = 5 * time.Second
				ask()
			case tc.budget > 0 && !tc.radio:
				require.Eventually(t, func() bool {
					return !slices.ContainsFunc(daftTracks, func(id string) bool { return rig.d.hide.checks.Known(id) != aifilter.AI })
				}, testenv.Wait, 10*time.Millisecond)
				n, artists := ask()
				assert.Zero(t, n, "the late verdicts apply to the next answer")
				assert.Len(t, artists, 1)
			}
		})
	}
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
		// The last page: one after it would be read ahead too, and counted.
		"search": strings.Replace(discFixture(t, "search-songs-cont.json"), `"nextContinuationData"`, `"none"`, 1),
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
