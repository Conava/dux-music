package ytmusic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/aifilter"
)

// withLabels gives a Source the filter of a rig whose label service answers
// after delay.
func withLabels(t *testing.T, s *Source, delay time.Duration, labelled ...string) *labelService {
	rig := newHideRig(t, nil, labelled...)
	rig.labels.delay = delay
	s.discovery.hide = rig.d.hide
	return rig.labels
}

func TestARateLimitOnLabelChecksDoesNotHoldSearch(t *testing.T) {
	var searches, labels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("fields"):
			labels.Add(1)
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
		case strings.HasSuffix(r.URL.Path, "/search"):
			searches.Add(1)
			_, _ = w.Write([]byte(discFixture(t, "search-all.json")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s, err := build(source.Library{ID: "yt", Kind: Kind, Enabled: true}, source.Env{Secrets: &coreSecrets{vals: map[string]string{}}, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	defer s.Close()
	s.SetHideAI(true)

	for i := range 3 {
		_, err = s.CatalogSearch(t.Context(), fmt.Sprint("q", i), 10)
		require.NoError(t, err, "search %d: a 429 on the label checks holds no other request", i)
		time.Sleep(100 * time.Millisecond)
	}
	assert.EqualValues(t, 3, searches.Load())
	assert.Positive(t, labels.Load())
}

func TestARuleReadsAnArtistsSongsWholeWhateverIsHidden(t *testing.T) {
	rig := newHideRig(t, songsRoutes("artist-songs.json"), "Rgrt_8mXrK8")
	rig.d.SetHideAI(false)
	all, _, err := rig.d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 10000)
	require.NoError(t, err)
	rig.d.SetHideAI(true)

	shown, _, err := rig.d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 10000)
	require.NoError(t, err)
	assert.Len(t, shown, len(all)-1, "the screen leaves the labelled song out")

	whole, _, err := rig.d.CatalogArtistSongs(source.WithWhole(t.Context()), artistID, source.SortPlays, 0, 10000)
	require.NoError(t, err)
	assert.Len(t, whole, len(all), "a rule, download or save reads it")
	page, err := rig.d.CatalogArtist(source.WithWhole(t.Context()), artistID)
	require.NoError(t, err)
	assert.Len(t, page.TopTracks, 5, "the page's own top songs too")
	releases, err := rig.d.CatalogArtistReleases(source.WithWhole(t.Context()), artistID, source.SortNewest)
	require.NoError(t, err)
	assert.NotEmpty(t, releases)
}

func TestArtistSongsPageOverTheWholeListSoNoSongIsSkipped(t *testing.T) {
	rig := newHideRig(t, songsRoutes("artist-songs.json"), "Rgrt_8mXrK8")
	var got []string
	for off := 0; off >= 0; {
		p, next, err := rig.d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, off, 2)
		require.NoError(t, err)
		require.LessOrEqual(t, len(p), 2)
		got = append(got, discIDs(p, discTrackID)...)
		off = next
	}
	assert.Equal(t, []string{"khnokW3Mw24", "wU26xVT_vBU", "Jb6gcoR266U", "qe8Q7mjxjig"}, got, "every unlabelled song once")
}

func TestAnArtistsPageThatAllLabelledSongsLeaveEmptyStillEnds(t *testing.T) {
	probe := newHideRig(t, songsRoutes("artist-songs.json"))
	all, _, err := probe.d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 10000)
	require.NoError(t, err)
	rig := newHideRig(t, songsRoutes("artist-songs.json"), discIDs(all, discTrackID)[:3]...)
	p, next, err := rig.d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 3)
	require.NoError(t, err)
	assert.Empty(t, p)
	assert.Equal(t, 3, next, "an empty page names the next offset, so the list goes on")
}

func TestSwitchingOffBringsBackWhatTrendingHeldWhileHiding(t *testing.T) {
	routes := map[string]string{"browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": "moods.json"}
	s, _ := newShelfSource(t, routes, nil)
	l := withLabels(t, s, 0)
	s.SetHideAI(false)
	all, err := s.HomeShelf(t.Context(), source.ShelfTrending)
	require.NoError(t, err)
	l.mu.Lock()
	l.labelled[all.Items[0].Track.ID] = true
	l.mu.Unlock()

	s.SetHideAI(true)
	s.hide.checks.Check(t.Context(), []string{all.Items[0].Track.ID}, time.Second)
	on, err := s.HomeShelf(t.Context(), source.ShelfTrending)
	require.NoError(t, err)
	assert.Len(t, on.Items, len(all.Items)-1)

	s.SetHideAI(false)
	off, err := s.HomeShelf(t.Context(), source.ShelfTrending)
	require.NoError(t, err)
	assert.Len(t, off.Items, len(all.Items), "the shelf is held whole and cut on the way out")
}

func TestNewFromFollowedArtistsReadsTheArtistsWithoutCheckingTheirSongs(t *testing.T) {
	s, _ := newShelfSource(t, followedRoutes(t), nil)
	l := withLabels(t, s, 800*time.Millisecond)
	s.SetHideAI(true)
	_, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)
	assert.Zero(t, l.requests(), "the shelf shows albums; an artist's top songs aren't asked about")
}

func TestARadioGoesOnToTheNextPageWhenTheFirstLeavesNothingElse(t *testing.T) {
	panel := discJSONAt(t, "next-radio.json", "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer", "tabs").([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["musicQueueRenderer"].(map[string]any)["content"].(map[string]any)["playlistPanelRenderer"].(map[string]any)["contents"]
	cont := discMarshal(t, map[string]any{"continuationContents": map[string]any{"playlistPanelContinuation": map[string]any{"contents": panel}}})
	firstIDs := []string{"IluRBvnYMoY", "IuwwuuvnvCs", "D-NvQ6VJYtE", "s3a4OQR-10M", "WuzkuHDrBAo"}
	var second []string
	for i, id := range firstIDs {
		n := fmt.Sprintf("cont%07d", i)
		cont = strings.ReplaceAll(cont, id, n)
		second = append(second, n)
	}
	routes := map[string]string{
		"next IluRBvnYMoY RDAMVMIluRBvnYMoY":  discFixture(t, "next-radio.json"),
		"next continuation CONT-next-radio-1": cont,
	}
	rig := newHideRig(t, routes, firstIDs[1:]...)
	got, err := rig.d.Radio(t.Context(), "IluRBvnYMoY", 4)
	require.NoError(t, err)
	assert.Equal(t, append([]string{"IluRBvnYMoY"}, second[:3]...), discIDs(got, discTrackID), "the seed, then the next page's tracks")
}

func TestAListedArtistsOwnPageStaysWhole(t *testing.T) {
	routes := map[string]string{"browse " + listedArtist: asListed(discFixture(t, "artist.json"))}
	probe := newHideRig(t, routes)
	probe.d.SetHideAI(false)
	whole, err := probe.d.CatalogArtist(t.Context(), listedArtist)
	require.NoError(t, err)
	require.NotEmpty(t, whole.TopTracks)

	rig := newHideRig(t, routes, whole.TopTracks[0].ID)
	rig.d.hide.checks.Check(t.Context(), []string{whole.TopTracks[0].ID}, time.Second)
	on, err := rig.d.CatalogArtist(t.Context(), listedArtist)
	require.NoError(t, err)
	assert.Equal(t, len(whole.TopTracks), len(on.TopTracks), "the page the user opened shows everything, a labelled song too")
	assert.Equal(t, len(whole.Related), len(on.Related))
}

func TestASearchWhileHomeIsLoadingIsCheckedBeforeItIsShown(t *testing.T) {
	rig := newHideRig(t, nil)
	rig.labels.delay = 413 * time.Millisecond
	mk := func(p string, n int) source.Shelf {
		sh := source.Shelf{}
		for i := range n {
			sh.Items = append(sh.Items, source.ShelfItem{Type: "track", Track: &source.Track{ID: fmt.Sprintf("%s%08d", p, i), ArtistID: "UCfine"}})
		}
		return sh
	}
	h := rig.d.hide
	var wg sync.WaitGroup
	open := func(after time.Duration, sh source.Shelf) {
		wg.Go(func() {
			time.Sleep(after)
			h.prefetch(sh)
			h.shelf(context.Background(), sh)
		})
	}
	open(0, mk("dis", 100))
	open(100*time.Millisecond, mk("trd", 40))
	time.Sleep(300 * time.Millisecond)

	var search []source.Track
	for i := range 6 {
		search = append(search, source.Track{ID: fmt.Sprintf("sea%08d", i), ArtistID: "UCfine"})
	}
	start := time.Now()
	h.verify(t.Context(), search, aifilter.Search)
	took := time.Since(start)
	t.Logf("search waited %v behind Discover (100) and Trending (40)", took)
	for _, tr := range search {
		assert.NotEqual(t, aifilter.Unknown, h.checks.Known(tr.ID), "%s was shown unchecked", tr.ID)
	}
	assert.Less(t, took, 900*time.Millisecond, "one round of checks, not behind Home's")
	wg.Wait()
}

func TestAutoplayChecksOnlyThePicksNotTheWholeRadio(t *testing.T) {
	rig := newHideRig(t, map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": discFixture(t, "next-radio.json")}, "D-NvQ6VJYtE")
	similar, err := rig.d.SimilarTracks(t.Context(), source.Track{ID: "IluRBvnYMoY"}, 50)
	require.NoError(t, err)
	require.NotEmpty(t, similar)
	assert.Zero(t, rig.labels.requests(), "a candidate list costs no check")

	picks := similar[:2]
	kept := rig.d.LeaveOutAI(t.Context(), picks)
	assert.Equal(t, 2, rig.labels.requests(), "the picks are asked about")
	assert.Len(t, kept, 1, "the labelled one leaves")
}

func TestARadioWaitsForLabelsOnceForAllItsPages(t *testing.T) {
	panel := discJSONAt(t, "next-radio.json", "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer", "tabs").([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["musicQueueRenderer"].(map[string]any)["content"].(map[string]any)["playlistPanelRenderer"].(map[string]any)
	ids := []string{"IluRBvnYMoY", "IuwwuuvnvCs", "D-NvQ6VJYtE", "s3a4OQR-10M", "WuzkuHDrBAo"}
	routes := map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": discFixture(t, "next-radio.json")}
	token := "CONT-next-radio-1"
	for p := range radioPages {
		next := fmt.Sprintf("CONT-radio-%d", p)
		page := discMarshal(t, map[string]any{"continuationContents": map[string]any{"playlistPanelContinuation": map[string]any{
			"contents":      panel["contents"],
			"continuations": []any{map[string]any{"nextRadioContinuationData": map[string]any{"continuation": next}}}}}})
		for i, id := range ids {
			page = strings.ReplaceAll(page, id, fmt.Sprintf("p%dtrk%06d", p, i))
		}
		routes["next continuation "+token] = page
		token = next
	}
	rig := newHideRig(t, routes)
	rig.labels.delay = 700 * time.Millisecond

	start := time.Now()
	got, err := rig.d.Radio(t.Context(), "IluRBvnYMoY", 50)
	require.NoError(t, err)
	assert.Greater(t, len(got), 10, "the radio read its pages")
	assert.Less(t, time.Since(start), 1500*time.Millisecond, "one wait for labels, not one per page")
}

func TestSeeAllChecksTheWholePageBeforeShowingIt(t *testing.T) {
	routes := discoverWithMore(t)
	s, _ := newShelfSource(t, routes, nil)
	l := withLabels(t, s, 100*time.Millisecond)
	s.SetHideAI(false)
	first, err := s.HomeShelf(t.Context(), source.ShelfDiscover)
	require.NoError(t, err)

	rows := discJSONAt(t, "discover-mix.json", "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents").([]any)[0].(map[string]any)["musicPlaylistShelfRenderer"].(map[string]any)["contents"].([]any)
	one := strings.Trim(discMarshal(t, rows[:len(rows)-1]), "[]")
	var copies, want []string
	for k := range 6 {
		c := one
		for i, it := range first.Items {
			id := fmt.Sprintf("dsc%02d%06d", k, i)
			c = strings.ReplaceAll(c, it.Track.ID, id)
			want = append(want, id)
		}
		copies = append(copies, c)
	}
	routes["browse continuation CONT-discover-mix-1"] = `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` + strings.Join(copies, ",") + `]}}}`

	s.SetHideAI(true)
	page, err := s.HomeShelfPage(t.Context(), source.ShelfDiscover, "CONT-discover-mix-1")
	require.NoError(t, err)
	require.Len(t, page.Items, len(want), "a page longer than the first dozen")
	assert.GreaterOrEqual(t, len(want), 25)
	for _, id := range want {
		assert.NotEqual(t, aifilter.Unknown, s.hide.checks.Known(id), "%s is shown unchecked", id)
	}
	assert.Equal(t, len(want), l.requests())
}

func TestASearchOpensTheFilterConnectionOnlyWhileHidingIsOn(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")})
	rig.d.SetHideAI(false)
	_, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	time.Sleep(100 * time.Millisecond)
	assert.Zero(t, rig.labels.opened(), "nothing is opened while the option is off")

	rig.d.SetHideAI(true)
	_, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return rig.labels.opened() == 1 }, 2*time.Second, time.Millisecond)
}

func TestSeeAllAnswersWithEveryTrackCheckedWhenAsked(t *testing.T) {
	doc := discJSONAt(t, "discover-mix.json").(map[string]any)
	shelfNode := doc["contents"].(map[string]any)["twoColumnBrowseResultsRenderer"].(map[string]any)["secondaryContents"].(map[string]any)["sectionListRenderer"].(map[string]any)["contents"].([]any)[0].(map[string]any)["musicPlaylistShelfRenderer"].(map[string]any)
	rows := shelfNode["contents"].([]any)
	body := discMarshal(t, rows[:len(rows)-1])
	idPattern := regexp.MustCompile(`"videoId":"([A-Za-z0-9_-]{11})"`)
	var origin []string
	for _, m := range idPattern.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(origin, m[1]) {
			origin = append(origin, m[1])
		}
	}
	var many []any
	for k := range 6 {
		c := body
		for i, id := range origin {
			c = strings.ReplaceAll(c, id, fmt.Sprintf("dsc%02d%06d", k, i))
		}
		var copy []any
		require.NoError(t, json.Unmarshal([]byte(c), &copy))
		many = append(many, copy...)
	}
	shelfNode["contents"] = append(many, rows[len(rows)-1])
	routes := map[string]string{"browse FEmusic_mixed_for_you": "mixed-for-you.json", discoverMixBrowse: discMarshal(t, doc)}

	s, _ := newShelfSource(t, routes, nil)
	labelled := "dsc00000001"
	l := withLabels(t, s, 300*time.Millisecond, labelled)
	s.SetHideAI(true)

	shelf, err := s.HomeShelf(source.WithSeeAll(t.Context()), source.ShelfDiscover)
	require.NoError(t, err)
	require.Greater(t, len(shelf.Items), shelfFirst)
	for _, it := range shelf.Items {
		assert.NotEqual(t, aifilter.Unknown, s.hide.checks.Known(it.Track.ID), "%s is shown unchecked", it.Track.ID)
		assert.NotEqual(t, labelled, it.Track.ID)
	}
	assert.False(t, shelf.Unchecked)
	assert.Equal(t, len(shelf.Items)+1, l.requests(), "every track was asked about, the labelled one included")
}

func TestAShelfSaysWhenItLeftWithTracksStillUnchecked(t *testing.T) {
	s, _ := newShelfSource(t, discoverWithMore(t), nil)
	withLabels(t, s, 3*time.Second)
	s.hide.budget = 150 * time.Millisecond
	s.SetHideAI(true)

	shelf, err := s.HomeShelf(t.Context(), source.ShelfDiscover)
	require.NoError(t, err)
	assert.True(t, shelf.Unchecked, "the checks didn't come back in time")

	s.SetHideAI(false)
	shelf, err = s.HomeShelf(t.Context(), source.ShelfDiscover)
	require.NoError(t, err)
	assert.False(t, shelf.Unchecked, "nothing is checked while the option is off")
}

func TestMarksAnswerFromWhatIsKnownAndAskNothing(t *testing.T) {
	rig := newHideRig(t, nil, "khnokW3Mw24")
	rig.d.SetHideAI(false)
	q := source.AIQuery{
		Tracks:  []source.AITrack{{ID: "khnokW3Mw24", ArtistID: realArtist}, {ID: "mZdfvOuRvFc", ArtistID: listedArtist}, {ID: "cleanTrk001", ArtistID: realArtist}},
		Artists: []string{listedArtist, realArtist},
	}
	got := rig.d.MarkedAI(t.Context(), q)
	assert.Equal(t, []string{"mZdfvOuRvFc"}, got.Tracks, "a listed artist's track is known at once")
	assert.Equal(t, []string{listedArtist}, got.Artists)
	assert.ElementsMatch(t, []string{"khnokW3Mw24", "cleanTrk001"}, got.Unknown)
	assert.Zero(t, rig.labels.requests(), "marking an answer never waits for or asks a check")

	got = rig.d.CheckMarkedAI(t.Context(), q)
	assert.ElementsMatch(t, []string{"khnokW3Mw24", "mZdfvOuRvFc"}, got.Tracks)
	assert.Empty(t, got.Unknown)
	assert.Equal(t, 2, rig.labels.requests(), "only the two unknown tracks are asked")
	assert.Equal(t, []string{"khnokW3Mw24", "mZdfvOuRvFc"}, sortedCopy(rig.d.MarkedAI(t.Context(), q).Tracks), "later answers carry it")
}

func TestMarksStayEmptyWhileHidingIsOn(t *testing.T) {
	rig := newHideRig(t, nil, "khnokW3Mw24")
	q := source.AIQuery{Tracks: []source.AITrack{{ID: "khnokW3Mw24", ArtistID: listedArtist}}, Artists: []string{listedArtist}}
	assert.Equal(t, source.AIVerdicts{}, rig.d.MarkedAI(t.Context(), q))
	assert.Equal(t, source.AIVerdicts{}, rig.d.CheckMarkedAI(t.Context(), q))
	assert.Zero(t, rig.labels.requests())
}

func TestMarksShowAnArtistTheChecksLearned(t *testing.T) {
	const artist = "UCaaaaaaaaaaaaaaaaaaaaaa"
	rig := newHideRig(t, nil, "learnedtr01", "learnedtr02", "learnedtr03")
	rig.d.SetHideAI(false)
	var tracks []source.AITrack
	for _, id := range []string{"learnedtr01", "learnedtr02", "learnedtr03"} {
		tracks = append(tracks, source.AITrack{ID: id, ArtistID: artist})
	}
	got := rig.d.CheckMarkedAI(t.Context(), source.AIQuery{Tracks: tracks, Artists: []string{artist}})
	assert.Equal(t, []string{artist}, got.Artists)
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

var daftTracks = []string{"mZdfvOuRvFc", "khnokW3Mw24", "52fNscjkST4", "iNjGNNoUjkk", "4j064xpolDw", "RRMbhEdmhYw"}

func TestOneSearchAnswerLeavesOutAnArtistWhoseSongsAreAllLabelledWithItsAlbumsAndSongs(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, daftTracks...)
	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"UClYV6hHlupm_S_ObS1W-DYw"}, discIDs(res.Artists, func(a source.Artist) string { return a.ID }), "the artist's card and tile are gone in the same answer")
	assert.Empty(t, res.Albums)
	assert.Empty(t, res.Tracks)

	rig.d.SetHideAI(false)
	res, err = rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Artists, 2, "off shows it all")
	assert.Len(t, res.Albums, 2)
}

func TestSongsPastTheLimitStillCountAsEvidenceForTheArtist(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, daftTracks...)
	res, err := rig.d.CatalogSearch(t.Context(), "q", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"UClYV6hHlupm_S_ObS1W-DYw"}, discIDs(res.Artists, func(a source.Artist) string { return a.ID }))
	assert.Empty(t, res.Albums)
}

func TestAHumanArtistWithSomeLabelledSongsKeepsItsCardAndItsOtherSongs(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, daftTracks[:3]...)
	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Len(t, res.Artists, 2)
	assert.Len(t, res.Albums, 2)
	assert.ElementsMatch(t, daftTracks[3:], discIDs(res.Tracks, func(x source.Track) string { return x.ID }))
}

func TestWhatTheChecksCouldNotDecideInTheBudgetStaysShown(t *testing.T) {
	rig := newHideRig(t, map[string]string{"search q": discFixture(t, "search-all.json")}, daftTracks...)
	rig.labels.delay = 3 * time.Second
	rig.d.hide.budget = 200 * time.Millisecond
	start := time.Now()
	res, err := rig.d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), time.Second, "the answer doesn't wait past its budget")
	assert.Len(t, res.Artists, 2, "undecided is shown")
	assert.Len(t, res.Tracks, 6)
}

func TestALearnedArtistStillGetsItsSongsCheckedSoCleanOnesClearIt(t *testing.T) {
	const artist = "UCaaaaaaaaaaaaaaaaaaaaaa"
	rig := newHideRig(t, nil, "learnedtr01", "learnedtr02", "learnedtr03")
	h := rig.d.hide
	var labelled, clean []source.Track
	for _, id := range []string{"learnedtr01", "learnedtr02", "learnedtr03"} {
		labelled = append(labelled, source.Track{ID: id, ArtistID: artist})
	}
	for i := range 40 {
		clean = append(clean, source.Track{ID: fmt.Sprintf("cleantrk%03d", i), ArtistID: artist})
	}
	h.verifyWithin(t.Context(), labelled, aifilter.Display, time.Second)
	require.True(t, h.checks.ArtistAI(artist))

	before := rig.labels.requests()
	h.verifyWithin(t.Context(), clean, aifilter.Display, 5*time.Second)
	assert.Equal(t, 40, rig.labels.requests()-before, "its songs are asked about although the artist already shows as AI")
	assert.False(t, h.checks.ArtistAI(artist), "forty clean songs clear it")
}
