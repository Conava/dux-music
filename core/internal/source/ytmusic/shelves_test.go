package ytmusic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestDiscoveryRecommendationShelvesKeepTheirIDs(t *testing.T) {
	cont := discMarshal(t, map[string]any{"continuationContents": map[string]any{"sectionListContinuation": map[string]any{
		"contents": discJSONAt(t, "home-anon.json", "contents", "singleColumnBrowseResultsRenderer", "tabs").([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["sectionListRenderer"].(map[string]any)["contents"],
	}}})
	routes := map[string]string{"browse FEmusic_home": "home.json", "browse continuation CONT-home-1": cont}

	first, _, rem := newTestDiscovery(t, routes)
	a, err := first.Recommendations(t.Context())
	require.NoError(t, err)
	second, _, _ := newTestDiscovery(t, routes)
	b, err := second.Recommendations(t.Context())
	require.NoError(t, err)

	shelfID := func(s source.Shelf) string { return s.ID }
	assert.Equal(t, discIDs(a, shelfID), discIDs(b, shelfID))
	assert.Equal(t, []string{"song-mixes", "FEmusic_new_releases_albums", "listen-together", "song-mixes-2", "throwback", "today-s-biggest-hits"}, discIDs(a, shelfID), "the continuation page adds its shelves, ids stay unique")
	assert.Equal(t, "New releases", a[1].Title)
	assert.Equal(t, "track", a[0].Items[0].Type)
	assert.Equal(t, "album", a[1].Items[1].Type)
	require.NotNil(t, a[1].Items[1].Album)
	assert.Equal(t, "yt", a[1].Items[1].Album.Library)
	assert.NotEmpty(t, rem.tracks)

	var albums []source.Album
	for _, sh := range a {
		for _, it := range sh.Items {
			if it.Type == "album" {
				albums = append(albums, *it.Album)
			}
		}
	}
	got := albumTypes(albums)
	assert.Positive(t, got[source.ReleaseSingle])
	assert.Zero(t, got[""], "no release without a type")
}

// YouTube Music continues an anonymous home feed only for the visitor it was
// served to, and answers anyone else without shelves.
func TestTheAnonymousHomeFeedContinuesAsItsVisitor(t *testing.T) {
	page := discJSONAt(t, "home.json").(map[string]any)
	page["responseContext"] = map[string]any{"visitorData": "visitor-1"}
	cont := `{"continuationContents":{"sectionListContinuation":{"contents":` +
		discMarshal(t, discJSONAt(t, "home-anon.json", "contents", "singleColumnBrowseResultsRenderer", "tabs").([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["sectionListRenderer"].(map[string]any)["contents"]) + `}}}`
	tube := &discTube{routes: map[string]string{"browse FEmusic_home": discMarshal(t, page), "browse continuation CONT-home-1": cont}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte("CONT-home-1")) && r.Header.Get("X-Goog-Visitor-Id") != "visitor-1" {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		tube.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Base: srv.URL, Rate: testRate})
	require.NoError(t, err)

	shelves, err := newDiscovery(c, nil).Recommendations(t.Context())
	require.NoError(t, err)
	assert.Contains(t, discIDs(shelves, func(s source.Shelf) string { return s.ID }), "throwback", "a shelf of the second page")
}

// shelfTube is a discTube that records whether each request carried the
// session, and can hold requests back until the test lets them go.
type shelfTube struct {
	*discTube
	hold func(key string)
	// failAnon answers requests without the session with an error.
	failAnon bool

	mu       sync.Mutex
	unsigned []string
	all      []string
}

func (s *shelfTube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	k := s.key(strings.TrimPrefix(r.URL.Path, "/youtubei/v1/"), body)
	s.mu.Lock()
	s.all = append(s.all, k)
	if r.Header.Get("Authorization") == "" {
		s.unsigned = append(s.unsigned, k)
	}
	s.mu.Unlock()
	if s.failAnon && r.Header.Get("Authorization") == "" {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	if s.hold != nil {
		s.hold(k)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	s.discTube.ServeHTTP(w, r)
}

func (s *shelfTube) requests() (all, unsigned []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.all...), append([]string(nil), s.unsigned...)
}

// newShelfSource builds a signed-in source against a fake serving routes.
func newShelfSource(t *testing.T, routes map[string]string, hold func(string)) (*Source, *shelfTube) {
	t.Helper()
	f := &shelfTube{discTube: &discTube{routes: routes}, hold: hold}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true},
		source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s, f
}

func shelfTitles(shelves []source.Shelf) []string {
	return discIDs(shelves, func(s source.Shelf) string { return s.Title })
}

func onlyArtists(s source.Shelf) bool {
	for _, it := range s.Items {
		if it.Type != "artist" {
			return false
		}
	}
	return len(s.Items) > 0
}

func TestExploreAndTrendingComeFromTheSignedInPages(t *testing.T) {
	st := testenv.NewSteps(t)
	const autumn = "ggMPOg1uX3JBUDJTM2ZUUVJM"
	routes := map[string]string{"browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": "moods.json",
		"browse FEmusic_moods_and_genres_category " + autumn: "category.json"}
	s, f := newShelfSource(t, routes, nil)

	st.Step("Explore follows the account and shows no artist shelf")
	page, err := s.Explore(t.Context())
	require.NoError(st, err)

	all, unsigned := f.requests()
	assert.ElementsMatch(st, []string{"browse FEmusic_explore", "browse FEmusic_moods_and_genres", "browse FEmusic_moods_and_genres"}, all, "only reads, no charts page")
	assert.Equal(st, []string{"browse FEmusic_moods_and_genres"}, unsigned, "Explore follows the account; only the English reference page is anonymous")
	assert.NotEmpty(st, page.NewReleases)
	for _, a := range page.NewReleases {
		assert.Equal(st, "yt", a.Library)
	}
	assert.Equal(st, []string{"Trending", "New music videos"}, shelfTitles(page.Charts))
	for _, sh := range page.Charts {
		assert.False(st, onlyArtists(sh), sh.Title)
	}
	assert.Len(st, page.Moods, 5)
	assert.Len(st, page.Genres, 5)

	st.Step("every new release is an album or a single")
	page, err = s.Explore(t.Context())
	require.NoError(st, err)

	got := albumTypes(page.NewReleases)
	assert.Equal(st, 5, got[source.ReleaseSingle])
	assert.Equal(st, 3, got[source.ReleaseAlbum])
	assert.Len(st, page.NewReleases, 8, "every release has a type")

	st.Step("the Trending shelf is the chart of songs")
	shelf, err := s.HomeShelf(t.Context(), source.ShelfTrending)
	require.NoError(st, err)

	assert.Equal(st, source.ShelfTrending, shelf.ID)
	assert.Equal(st, "Trending", shelf.Title)
	assert.NotEmpty(st, shelf.Items)
	for _, it := range shelf.Items {
		assert.Equal(st, "track", it.Type)
	}

	st.Step("a category's page is signed in too")
	shelves, err := s.ExploreCategory(t.Context(), autumn)
	require.NoError(st, err)
	require.Len(st, shelves, 3)
	assert.Equal(st, "Featured playlists", shelves[1].Title)
	assert.Equal(st, "RDCLAK5uy_k8d0XHQgAWWSZe7l7tUp0xLmEV_ncPxck", shelves[0].Items[0].Playlist.ID)
	_, unsigned = f.requests()
	assert.Len(st, unsigned, 1, "still only the reference")
	_, err = s.ExploreCategory(t.Context(), "a b")
	assert.Error(st, err)
}

// categoryGridJSON is a moods-and-genres page of grids; each is a title and the
// names of its items, whose ids derive from the names.
func categoryGridJSON(grids ...[]string) string {
	var secs []string
	for _, g := range grids {
		var items []string
		for _, name := range g[1:] {
			id := "ggMPOg1u" + base64.RawURLEncoding.EncodeToString([]byte(name))
			items = append(items, fmt.Sprintf(`{"musicNavigationButtonRenderer":{"buttonText":{"runs":[{"text":%q}]},"clickCommand":{"browseEndpoint":{"browseId":"FEmusic_moods_and_genres_category","params":%q}}}}`, name, id))
		}
		secs = append(secs, fmt.Sprintf(`{"gridRenderer":{"header":{"gridHeaderRenderer":{"title":{"runs":[{"text":%q}]}}},"items":[%s]}}`, g[0], strings.Join(items, ",")))
	}
	return `{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[` + strings.Join(secs, ",") + `]}}}}]}}}`
}

func categoryNames(cs []source.Category) []string {
	names := []string{}
	for _, c := range cs {
		names = append(names, c.Name)
	}
	return names
}

// Moods are told from genres by the English reference's ids. A page that can't
// be matched against it still lists both kinds, by order, and isn't kept.
func TestExploreTellsMoodsFromGenres(t *testing.T) {
	moods := []string{"Moods & moments", "Chill", "Focus", "Sleep"}
	genres := []string{"Genres", "Rock", "Classical", "Jazz"}
	picks := []string{"Top picks", "Rock", "Chill", "Jazz"}
	german := []string{"Moods & moments", "Stimmungen", "Genres", "Stile"}
	mixed := []string{"Top picks", "Chill", "Focus", "Sleep", "Rock", "Jazz", "Classical"}
	wantMoods, wantGenres := []string{"Chill", "Focus", "Sleep"}, []string{"Rock", "Classical", "Jazz"}

	tests := []struct {
		name, lang, page string
		localize         []string
		failAnon         bool
		wantGenres       []string
		unreadable       bool // no reference to match
	}{
		{name: "genres grid first", lang: "en", page: categoryGridJSON(genres, moods)},
		{name: "an extra grid before both", lang: "en", page: categoryGridJSON(picks, genres, moods)},
		{name: "moods grid first", lang: "en", page: categoryGridJSON(moods, genres)},
		{name: "translated titles", lang: "de", page: categoryGridJSON(genres, moods), localize: german},
		{name: "a mixed grid is neither", lang: "en", page: categoryGridJSON(mixed, []string{"Genres", "Rock", "Jazz", "Classical"}, moods), wantGenres: []string{"Rock", "Jazz", "Classical"}},
		{name: "reference fetch fails", lang: "de", page: categoryGridJSON(moods, genres), localize: german, failAnon: true, unreadable: true},
		// The id prefix differs from the English page's, so no id matches.
		{name: "reference ids don't match", lang: "de", page: categoryGridJSON(moods, genres), localize: append(german, "ggMPOg1u", "ggMPOg1v"), unreadable: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LC_ALL", tc.lang)
			s, f := newShelfSource(t, map[string]string{"browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": tc.page}, nil)
			f.failAnon = tc.failAnon
			if tc.localize != nil {
				f.localize = strings.NewReplacer(tc.localize...)
			}
			if tc.wantGenres == nil {
				tc.wantGenres = wantGenres
			}
			for range 2 {
				page, err := s.Explore(t.Context())
				require.NoError(t, err)
				assert.Equal(t, wantMoods, categoryNames(page.Moods))
				assert.Equal(t, tc.wantGenres, categoryNames(page.Genres))
				s.discovery.mu.Lock()
				if !tc.unreadable {
					clear(s.discovery.cache)
				}
				s.discovery.mu.Unlock()
			}
			all, unsigned := f.requests()
			signed := countOf(all, "browse FEmusic_moods_and_genres") - len(unsigned)
			assert.Equal(t, 2, signed, "the signed page is read again")
			if !tc.unreadable && tc.lang != "en" {
				assert.Len(t, unsigned, 1, "the English reference is read once")
			}
		})
	}
}

func TestExploreAndTrendingAskedTogetherReadThePagesOnce(t *testing.T) {
	t.Setenv("LC_ALL", "en")
	routes := map[string]string{"browse FEmusic_explore": "explore-signed.json", "browse FEmusic_moods_and_genres": "moods.json"}
	release := make(chan struct{})
	s, f := newShelfSource(t, routes, func(string) { <-release })
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open)
	var wg sync.WaitGroup
	wg.Go(func() {
		_, err := s.Explore(t.Context())
		assert.NoError(t, err)
	})
	require.Eventually(t, func() bool { all, _ := f.requests(); return len(all) > 0 }, testenv.Wait, 5*time.Millisecond)
	wg.Go(func() {
		_, err := s.HomeShelf(t.Context(), source.ShelfTrending)
		assert.NoError(t, err)
	})
	// trending asks while the first read is held; a read of its own would show up in the count
	time.Sleep(100 * time.Millisecond)
	open()
	wg.Wait()
	all, unsigned := f.requests()
	assert.Len(t, all, 3)
	assert.Len(t, unsigned, 1, "the English reference is read once")
}

func TestExploreShowsWhatItCanRead(t *testing.T) {
	// The anonymous charts page has Top artists; served as the explore page,
	// it must not reach the charts.
	routes := map[string]string{"browse FEmusic_explore": "charts.json"}
	s, _ := newShelfSource(t, routes, nil)
	page, err := s.Explore(t.Context())
	require.NoError(t, err, "the moods page failing alone doesn't fail the call")
	assert.Equal(t, []string{"Video charts"}, shelfTitles(page.Charts))
	assert.Empty(t, page.Moods)

	s, f := newShelfSource(t, map[string]string{"browse FEmusic_moods_and_genres": "moods.json"}, nil)
	page, err = s.Explore(t.Context())
	require.NoError(t, err)
	assert.Empty(t, page.Charts)
	assert.Empty(t, page.NewReleases)
	require.Len(t, page.Moods, 5)
	assert.Equal(t, source.Category{ID: "ggMPOg1uX3JBUDJTM2ZUUVJM", Name: "Autumn", Color: "#a4c5ff"}, page.Moods[0])
	_, err = s.Explore(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, f.count("browse FEmusic_moods_and_genres"), "a page with a failed part isn't cached (the English reference is read once)")

	s, _ = newShelfSource(t, nil, nil)
	_, err = s.Explore(t.Context())
	assert.Error(t, err, "both parts failing fails the call")
}

const discoverMixBrowse = "browse VLRDTMAK5uy_h_3UL9xxHSljYlX2G6fxep6tJg13KkFoZ"

func onlyBrowse(t *testing.T, f *shelfTube) {
	t.Helper()
	all, _ := f.requests()
	for _, k := range all {
		assert.True(t, strings.HasPrefix(k, "browse "), "%s isn't a read", k)
	}
}

func TestDiscoverIsTheDiscoverMixTracksFoundByItsCoverKind(t *testing.T) {
	t.Run("Mixed for you lists the mixes without Liked Music", func(t *testing.T) {
		s, f := newShelfSource(t, map[string]string{"browse FEmusic_mixed_for_you": "mixed-for-you.json"}, nil)

		shelf, err := s.HomeShelf(t.Context(), source.ShelfMixes)
		require.NoError(t, err)

		assert.Equal(t, source.ShelfMixes, shelf.ID)
		assert.Equal(t, "Mixed for you", shelf.Title)
		names := discIDs(shelf.Items, func(it source.ShelfItem) string { return it.Playlist.Name })
		assert.Equal(t, []string{"Replay Mix", "Archive Mix", "My Mix 1", "My Mix 2", "My Mix 3", "My Mix 4", "My Mix 5",
			"New Release Mix", "My Supermix", "Discover Mix", "Feel Good Mix 1"}, names)
		assert.Equal(t, "RDTMAK5uy_kdmvbADpdWvhS3MMwHD6luA6k7ZrJDUY0", shelf.Items[0].Playlist.ID)
		assert.Equal(t, "yt", shelf.Items[0].Playlist.Library)
		_, unsigned := f.requests()
		assert.Empty(t, unsigned)
		onlyBrowse(t, f)

		for _, it := range shelf.Items {
			cover := it.Playlist.CoverID
			assert.True(t, strings.HasPrefix(cover, "https://music.youtube.com/image/mixart?r="), "%s: %s", it.Playlist.Name, cover)
			u, err := s.coverURL(cover, 300)
			require.NoError(t, err, "%s has a cover that can be fetched", it.Playlist.Name)
			assert.Equal(t, cover, u, "a mix cover's size is in its r parameter")
		}
	})
	mixes := discFixture(t, "mixed-for-you.json")
	for _, tc := range []struct {
		name      string
		page      string
		title     string
		wantItems bool
	}{
		{"recorded", mixes, "Discover Mix", true},
		{"renamed", strings.ReplaceAll(mixes, `"Discover Mix"`, `"Entdecken-Mix"`), "Entdecken-Mix", true},
		{"no kind", strings.ReplaceAll(mixes, "mixart?r=EMgBGMgBMgIIBg", "mixart?r=EMgBGMgB"), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newShelfSource(t, map[string]string{"browse FEmusic_mixed_for_you": tc.page, discoverMixBrowse: "discover-mix.json"}, nil)

			shelf, err := s.HomeShelf(t.Context(), source.ShelfDiscover)
			require.NoError(t, err)

			assert.Equal(t, source.ShelfDiscover, shelf.ID)
			assert.Equal(t, tc.title, shelf.Title)
			onlyBrowse(t, f)
			if !tc.wantItems {
				assert.Empty(t, shelf.Items)
				assert.Equal(t, 0, f.count(discoverMixBrowse))
				return
			}
			require.Len(t, shelf.Items, 5)
			for _, it := range shelf.Items {
				require.Equal(t, "track", it.Type)
				assert.Equal(t, "yt", it.Track.Library)
			}
			assert.Equal(t, 1, f.count(discoverMixBrowse))
			all, _ := f.requests()
			assert.NotContains(t, strings.Join(all, "\n"), "continuation", "only the first page of the mix")
		})
	}
}

// discoverWithMore is the Discover Mix as recorded, which ends in a continuation token, plus the page that
// token opens: the mix's rows again, without a token.
func discoverWithMore(t *testing.T) map[string]string {
	t.Helper()
	rows := discJSONAt(t, "discover-mix.json", "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents").([]any)[0].(map[string]any)["musicPlaylistShelfRenderer"].(map[string]any)["contents"].([]any)
	rows = rows[:len(rows)-1]
	return map[string]string{
		"browse FEmusic_mixed_for_you":            "mixed-for-you.json",
		discoverMixBrowse:                         "discover-mix.json",
		"browse continuation CONT-discover-mix-1": discMarshal(t, map[string]any{"continuationContents": map[string]any{"musicPlaylistShelfContinuation": map[string]any{"contents": rows}}}),
	}
}

func TestAHomeShelfPagesThroughItsContinuationAndRefusesWhatItCannotPage(t *testing.T) {
	st := testenv.NewSteps(t)
	s, f := newShelfSource(t, discoverWithMore(t), nil)

	st.Step("an unknown shelf is refused without a request")
	for _, id := range []string{"", "listen-again", "Mixes"} {
		_, err := s.HomeShelf(t.Context(), id)
		assert.Error(st, err, id)
	}
	all, _ := f.requests()
	assert.Empty(st, all)

	st.Step("nothing that cannot be paged reaches the service")
	for name, tc := range map[string]struct{ id, cursor string }{
		"a shelf that comes whole": {source.ShelfMixes, "CONT-discover-mix-1"},
		"an unknown shelf":         {"listen-again", "CONT-discover-mix-1"},
		"no cursor":                {source.ShelfDiscover, ""},
		"a made-up cursor":         {source.ShelfDiscover, "x y;z"},
	} {
		_, err := s.HomeShelfPage(t.Context(), tc.id, tc.cursor)
		assert.Error(st, err, name)
	}
	all, _ = f.requests()
	assert.Empty(st, all, "nothing reached the service")

	st.Step("the Discover shelf names its next page and ends after it")
	shelf, err := s.HomeShelf(t.Context(), source.ShelfDiscover)
	require.NoError(st, err)
	require.Len(st, shelf.Items, 5)
	assert.Equal(st, "CONT-discover-mix-1", shelf.Cursor, "the first page names the next one")

	next, err := s.HomeShelfPage(t.Context(), source.ShelfDiscover, shelf.Cursor)
	require.NoError(st, err)
	assert.Len(st, next.Items, 5)
	assert.Equal(st, "track", next.Items[0].Type)
	assert.Empty(st, next.Cursor, "the last page ends the list")
	assert.Equal(st, 1, f.count("browse continuation CONT-discover-mix-1"))
}

func TestMixKind(t *testing.T) {
	r := func(b ...byte) string {
		return "https://music.youtube.com/image/mixart?r=" + base64.RawURLEncoding.EncodeToString(b)
	}
	for _, tc := range []struct {
		name string
		url  string
		want int
	}{
		{"discover", "https://music.youtube.com/image/mixart?r=EMgBGMgBMgIIBg", 6},
		{"supermix", "https://music.youtube.com/image/mixart?r=EMgBGMgBMgIIAQ", 1},
		{"padded", r(0x32, 0x02, 0x08, 0x06) + "%3D%3D", 6},
		{"after other wire types", r(0x09, 1, 2, 3, 4, 5, 6, 7, 8, 0x15, 1, 2, 3, 4, 0x32, 0x02, 0x08, 0x0d), 13},
		{"malformed base64", "https://music.youtube.com/image/mixart?r=E$$!", 0},
		{"no r", "https://music.youtube.com/image/mixart?x=EMgBGMgBMgIIBg", 0},
		{"not a mix cover", "https://lh3.googleusercontent.com/x?r=EMgBGMgBMgIIBg", 0},
		{"truncated", r(0x10, 0xc8, 0x01, 0x32, 0x05, 0x08, 0x06), 0},
		{"truncated varint", r(0x10, 0xc8), 0},
		{"field 6 not a message", r(0x30, 0x06), 0},
		{"empty", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, mixKind(tc.url))
		})
	}
}

// followedArtistPage is artist.json with its Albums and Singles & EPs
// carousels replaced by releases of the given years.
func followedArtistPage(t *testing.T, artist int, albumYears, singleYears []int) string {
	t.Helper()
	var root map[string]any
	require.NoError(t, json.Unmarshal([]byte(discFixture(t, "artist.json")), &root))
	sections := corePath(t, root, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents").([]any)
	fill := func(title, kind string, years []int) {
		for _, sec := range sections {
			car, ok := sec.(map[string]any)["musicCarouselShelfRenderer"].(map[string]any)
			if !ok || corePath(t, car, "header", "musicCarouselShelfBasicHeaderRenderer", "title", "runs", 0, "text") != title {
				continue
			}
			tmpl, err := json.Marshal(car["contents"].([]any)[0])
			require.NoError(t, err)
			var items []any
			for i, y := range years {
				var it map[string]any
				require.NoError(t, json.Unmarshal(tmpl, &it))
				r := it["musicTwoRowItemRenderer"].(map[string]any)
				id := fmt.Sprintf("MPREb_%s%d_%d", kind, artist, i)
				r["navigationEndpoint"].(map[string]any)["browseEndpoint"].(map[string]any)["browseId"] = id
				r["title"] = map[string]any{"runs": []any{map[string]any{"text": id}}}
				runs := []any{map[string]any{"text": fmt.Sprint(y)}}
				if kind == "s" {
					runs = []any{map[string]any{"text": "Single"}, map[string]any{"text": " • "}, map[string]any{"text": fmt.Sprint(y)}}
				}
				r["subtitle"] = map[string]any{"runs": runs}
				items = append(items, it)
			}
			car["contents"] = items
			return
		}
		t.Fatalf("no %s carousel", title)
	}
	fill("Albums", "a", albumYears)
	fill("Singles & EPs", "s", singleYears)
	out, err := json.Marshal(root)
	require.NoError(t, err)
	return string(out)
}

// subscribedArtists are the channel ids of library-subscriptions.json, in order.
var subscribedArtists = []string{"UCiZ8cjwraSUaPTwITehZiEg", "UCxpfLAbrDSgGl0RAVpX8UkK", "UCy0FI7L7n0XjZE3LYUPY6XR", "UCVzULt6rQdoTTeCpeU9NLV2", "UCCRuu-nnqVGtXs8g7Lz2PRY"}

const testYear = 2026

// followedRoutes serves the subscriptions and four artist pages with twelve
// releases from this year and last each; the last artist's page fails.
func followedRoutes(t *testing.T) map[string]string {
	routes := map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}
	y := testYear
	for i, id := range subscribedArtists[:4] {
		routes["browse "+id] = followedArtistPage(t, i,
			[]int{y - 1, y, y - 2, y - 1, y, y - 3, y, y - 1},
			[]int{y, y - 1, y - 5, y, y - 1, y + 3, y, y - 1})
	}
	return routes
}

func shelfAt(s *Source, at time.Time) {
	s.discovery.now = func() time.Time { return at }
}

func TestNewFromFollowedArtistsListsRecentReleases(t *testing.T) {
	st := testenv.NewSteps(t)
	st.Step("every recent release once, this year's first")
	routes := followedRoutes(t)
	s, f := newShelfSource(t, routes, nil)
	shelfAt(s, time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC))

	shelf, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)

	assert.Equal(t, source.ShelfNewFromArtists, shelf.ID)
	require.Len(t, shelf.Items, 48, "four pages with twelve recent releases each; the failing page is skipped")
	seen := map[string]bool{}
	for _, it := range shelf.Items {
		require.Equal(t, "album", it.Type)
		a := it.Album
		assert.False(t, seen[a.ID], a.ID)
		seen[a.ID] = true
		assert.Contains(t, []int{testYear, testYear - 1}, a.Year, a.ID)
	}
	assert.Equal(t, "MPREb_a0_1", shelf.Items[0].Album.ID, "the first artist's first release of this year leads")
	assert.Equal(t, testYear-1, shelf.Items[len(shelf.Items)-1].Album.Year)
	onlyBrowse(t, f)

	st.Step("not an album credited to another artist")
	routes = followedRoutes(t)
	page := mustJSON(t, []byte(routes["browse "+subscribedArtists[0]])).(map[string]any)
	carousels := corePath(t, page, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents").([]any)
	for _, sec := range carousels {
		car, ok := sec.(map[string]any)["musicCarouselShelfRenderer"].(map[string]any)
		if !ok {
			continue
		}
		for _, it := range car["contents"].([]any) {
			row := it.(map[string]any)["musicTwoRowItemRenderer"].(map[string]any)
			if row["title"].(map[string]any)["runs"].([]any)[0].(map[string]any)["text"] != "MPREb_a0_0" {
				continue
			}
			year := row["subtitle"].(map[string]any)["runs"].([]any)[0]
			row["subtitle"] = map[string]any{"runs": []any{
				map[string]any{"text": "Someone Else", "navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{
					"browseId":                              "UCotherartist00000000000",
					"browseEndpointContextSupportedConfigs": map[string]any{"browseEndpointContextMusicConfig": map[string]any{"pageType": "MUSIC_PAGE_TYPE_ARTIST"}},
				}}},
				map[string]any{"text": " \u2022 "}, year,
			}}
		}
	}
	routes["browse "+subscribedArtists[0]] = discMarshal(t, page)
	s, _ = newShelfSource(t, routes, nil)
	shelfAt(s, time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC))

	shelf, err = s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)

	ids := discIDs(shelf.Items, func(it source.ShelfItem) string { return it.Album.ID })
	assert.NotContains(t, ids, "MPREb_a0_0", "an album credited to another artist is not the followed artist's release")
	assert.Contains(t, ids, "MPREb_a0_1")

	st.Step("Home picks from every recent release, not the first fifty")
	routes = followedRoutes(t)
	routes["browse "+subscribedArtists[4]] = followedArtistPage(t, 4, []int{testYear, testYear - 1, testYear}, []int{testYear - 1})
	s, _ = newShelfSource(t, routes, nil)
	shelfAt(s, time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC))

	shelf, err = s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)

	assert.Greater(t, len(shelf.Items), 50, "Home picks from every recent release, not the first fifty")
	assert.Contains(t, discIDs(shelf.Items, func(it source.ShelfItem) string { return it.Album.ID }), "MPREb_a4_0", "this year's release of the fifth artist is kept")

	st.Step("an error when every page fails")
	s, _ = newShelfSource(t, map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}, nil)
	_, err = s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	assert.Error(t, err)
}

func TestNewReleasesShelfListsTheAlbumsOfTheNewReleasesPage(t *testing.T) {
	s, _ := newShelfSource(t, map[string]string{"browse FEmusic_new_releases_albums": "new-releases.json"}, nil)

	shelf, err := s.HomeShelf(t.Context(), source.ShelfNewReleases)
	require.NoError(t, err)

	assert.Equal(t, source.ShelfNewReleases, shelf.ID)
	require.NotEmpty(t, shelf.Items)
	seen := map[string]bool{}
	for _, it := range shelf.Items {
		require.Equal(t, "album", it.Type)
		assert.False(t, seen[it.Album.ID], it.Album.ID)
		seen[it.Album.ID] = true
		assert.NotEmpty(t, it.Album.Artists, it.Album.Name)
	}
}

func TestNewFromFollowedArtistsTakesTurns(t *testing.T) {
	y := testYear
	for _, tc := range []struct {
		name  string
		pages [][2][]int // per followed artist: album years, single years
		at    time.Time  // zero: March
		want  []string
	}{
		{
			name:  "one artist's album and its singles don't crowd out the others",
			pages: [][2][]int{{{y}, {y, y, y, y, y, y}}, {{y - 1}, nil}, {nil, {y}}},
			want:  []string{"MPREb_a0_0", "MPREb_s2_0", "MPREb_s0_0", "MPREb_a1_0", "MPREb_s0_1", "MPREb_s0_2", "MPREb_s0_3", "MPREb_s0_4", "MPREb_s0_5"},
		},
		{
			name:  "a newer release leads among the first of each artist",
			pages: [][2][]int{{{y - 1}, {y - 1}}, {{y}, nil}},
			want:  []string{"MPREb_a1_0", "MPREb_a0_0", "MPREb_s0_0"},
		},
		{
			name:  "a single followed artist fills the shelf with all its recent releases",
			pages: [][2][]int{{{y - 1, y, y - 3}, {y, y - 1, y}}},
			want:  []string{"MPREb_a0_1", "MPREb_s0_0", "MPREb_s0_2", "MPREb_a0_0", "MPREb_s0_1"},
		},
		{
			name:  "last year's releases count through April",
			pages: [][2][]int{{{y - 1, y}, nil}},
			at:    time.Date(y, 4, 30, 12, 0, 0, 0, time.UTC),
			want:  []string{"MPREb_a0_1", "MPREb_a0_0"},
		},
		{
			name:  "and no longer in May",
			pages: [][2][]int{{{y - 1, y}, nil}},
			at:    time.Date(y, 5, 1, 12, 0, 0, 0, time.UTC),
			want:  []string{"MPREb_a0_1"},
		},
		{
			name:  "or in December",
			pages: [][2][]int{{{y - 1, y}, nil}},
			at:    time.Date(y, 12, 18, 12, 0, 0, 0, time.UTC),
			want:  []string{"MPREb_a0_1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}
			for i, p := range tc.pages {
				routes["browse "+subscribedArtists[i]] = followedArtistPage(t, i, p[0], p[1])
			}
			s, _ := newShelfSource(t, routes, nil)
			if tc.at.IsZero() {
				tc.at = time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC)
			}
			shelfAt(s, tc.at)

			shelf, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
			require.NoError(t, err)

			assert.Equal(t, tc.want, discIDs(shelf.Items, func(it source.ShelfItem) string { return it.Album.ID }))
		})
	}
}

func TestConcurrentRequestsShareOneNewFromArtistsBuild(t *testing.T) {
	const subs = "browse FEmusic_library_corpus_artists"
	release := make(chan struct{})
	arrived := make(chan string, 16)
	s, f := newShelfSource(t, followedRoutes(t), func(k string) {
		if k == subs {
			arrived <- k
			<-release
		}
	})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	shelfAt(s, time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC))

	firstCtx, cancelFirst := context.WithCancel(t.Context())
	firstErr := make(chan error, 1)
	go func() {
		_, err := s.HomeShelf(firstCtx, source.ShelfNewFromArtists)
		firstErr <- err
	}()
	waitFor(t, arrived)
	second := make(chan source.Shelf, 1)
	go func() {
		shelf, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
		assert.NoError(t, err)
		second <- shelf
	}()
	// A second build would ask for the subscriptions again; give it the
	// chance before the first one goes on.
	select {
	case <-arrived:
	case <-time.After(300 * time.Millisecond):
	}
	cancelFirst()
	assert.ErrorIs(t, waitFor(t, firstErr), context.Canceled)
	free()

	shelf := waitFor(t, second)
	assert.Len(t, shelf.Items, 48, "the cancelled caller didn't cancel the build")
	assert.Equal(t, 1, f.count(subs))
	for _, id := range subscribedArtists {
		assert.Equal(t, 1, f.count("browse "+id), id)
	}

	shelfAt(s, time.Date(testYear, 3, 1, 13, 0, 0, 0, time.UTC))
	_, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(subs), "kept for 2 hours")
	shelfAt(s, time.Date(testYear, 3, 1, 15, 0, 0, 0, time.UTC))
	old, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)
	assert.Len(t, old.Items, 48, "the old shelf comes back at once")
	assert.Eventually(t, func() bool { return f.count(subs) == 2 }, testenv.Wait, 10*time.Millisecond, "and is read again behind it")
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("nothing arrived")
		panic("unreachable")
	}
}

func countOf(keys []string, key string) int {
	n := 0
	for _, k := range keys {
		if k == key {
			n++
		}
	}
	return n
}
