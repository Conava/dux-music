package ytmusic

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// kindTube serves a home feed per language. A route is a recording or a JSON
// body; English requests try en first, and replies in other languages are
// rewritten by localize.
type kindTube struct {
	routes, en map[string]string
	localize   *strings.Replacer

	mu sync.Mutex
	// failEn answers English requests with an error, holdEn keeps them back.
	failEn bool
	holdEn chan struct{}
	// hold keeps back the request of another language with this key.
	hold     string
	holdDone chan struct{}
	bodies   []map[string]any
	signed   []bool
}

func (k *kindTube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	hl := hlOf(body)
	key := (&discTube{}).key(strings.TrimPrefix(r.URL.Path, "/youtubei/v1/"), body)
	k.mu.Lock()
	k.bodies = append(k.bodies, body)
	k.signed = append(k.signed, r.Header.Get("Authorization") != "")
	fail, hold := k.failEn, k.holdEn
	if hl != "en" && key == k.hold {
		hold = k.holdDone
	}
	route, ok := k.routes[key]
	if e, has := k.en[key]; has && hl == "en" {
		route, ok = e, true
	}
	k.mu.Unlock()
	if hold != nil && (hl == "en" || key == k.hold) {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	if hl == "en" && fail {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	data := []byte(route)
	if !strings.HasPrefix(route, "{") {
		data, _ = os.ReadFile(filepath.Join("testdata", route))
	}
	if hl != "en" && k.localize != nil {
		data = []byte(k.localize.Replace(string(data)))
	}
	_, _ = w.Write(data)
}

func hlOf(body map[string]any) string {
	c, _ := body["context"].(map[string]any)
	cl, _ := c["client"].(map[string]any)
	hl, _ := cl["hl"].(string)
	return hl
}

// english counts the requests made in English.
func (k *kindTube) english() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := 0
	for _, b := range k.bodies {
		if hlOf(b) == "en" {
			n++
		}
	}
	return n
}

// set changes what the fake answers while requests may still be running.
func (k *kindTube) set(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

type kindClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *kindClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *kindClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func kindDiscovery(t *testing.T, k *kindTube, lang, cookies string) (*discovery, *kindClock) {
	t.Helper()
	srv := httptest.NewServer(k)
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Base: srv.URL, Lang: lang, Rate: testRate, Cookies: cookies})
	require.NoError(t, err)
	d := newDiscovery(c, nil)
	t.Cleanup(func() { d.work.Close(testenv.Wait) })
	clock := &kindClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	d.now = clock.now
	d.refGrace = testenv.Wait
	return d, clock
}

type testShelf struct {
	title, strapline, browseID, pageType string
	// items are playlist ids, what the shelves of two languages share.
	items []string
}

func testRuns(text string) map[string]any {
	return map[string]any{"runs": []any{map[string]any{"text": text}}}
}

func testBrowse(id, pageType string) map[string]any {
	return map[string]any{"browseEndpoint": map[string]any{"browseId": id,
		"browseEndpointContextSupportedConfigs": map[string]any{"browseEndpointContextMusicConfig": map[string]any{"pageType": pageType}}}}
}

// homeJSON is a home feed in the recordings' shape.
func homeJSON(t *testing.T, shelves ...testShelf) string {
	t.Helper()
	var sections []any
	for _, s := range shelves {
		title := testRuns(s.title)
		if s.browseID != "" {
			title["runs"].([]any)[0].(map[string]any)["navigationEndpoint"] = testBrowse(s.browseID, s.pageType)
		}
		header := map[string]any{"title": title}
		if s.strapline != "" {
			header["strapline"] = testRuns(s.strapline)
		}
		var items []any
		for _, id := range s.items {
			items = append(items, map[string]any{"musicTwoRowItemRenderer": map[string]any{
				"title": testRuns("List " + id), "navigationEndpoint": testBrowse("VL"+id, "MUSIC_PAGE_TYPE_PLAYLIST")}})
		}
		sections = append(sections, map[string]any{"musicCarouselShelfRenderer": map[string]any{
			"header": map[string]any{"musicCarouselShelfBasicHeaderRenderer": header}, "contents": items}})
	}
	return discMarshal(t, map[string]any{"contents": map[string]any{"sectionListRenderer": map[string]any{"contents": sections}}})
}

func shelfKindList(shelves []source.Shelf) []string {
	return discIDs(shelves, func(s source.Shelf) string { return s.Kind })
}

func recommend(t *testing.T, d *discovery) []source.Shelf {
	t.Helper()
	shelves, err := d.Recommendations(t.Context())
	require.NoError(t, err)
	return shelves
}

func TestShelfKindsOfTheEnglishFeed(t *testing.T) {
	artist := func(title, strapline string) testShelf {
		return testShelf{title: title, strapline: strapline, browseID: "UC" + shelfSlug(title+strapline), pageType: "MUSIC_PAGE_TYPE_ARTIST"}
	}
	titled := func(title string) testShelf { return testShelf{title: title} }
	cases := []struct {
		shelf testShelf
		kind  string
	}{
		{titled("Quick picks"), "quick-picks"},
		{titled("Listen again"), "listen-again"},
		{titled("Listen again"), "listen-again"},
		{titled("Keep listening"), "keep-listening"},
		{titled("Song mixes"), "song-mixes"},
		{titled("Your daily discover"), "your-daily-discover"},
		{titled("Trending songs for you"), "trending-songs-for-you"},
		{titled("Albums for you"), "albums-for-you"},
		{titled("Forgotten favorites"), "forgotten-favorites"},
		{titled("Forgotten favourites"), "forgotten-favorites"},
		{titled("Long listens"), "long-listens"},
		{titled("Covers and remixes"), "covers-and-remixes"},
		{titled("From the community"), "from-the-community"},
		{titled("Recaps"), "recaps"},
		{testShelf{title: "Recaps", browseID: "UCrecaps", pageType: "MUSIC_PAGE_TYPE_USER_CHANNEL"}, "recaps"},
		{artist("Recaps", ""), "recaps"},
		{titled("Today's biggest hits"), "today-s-biggest-hits"},
		{titled("Today’s biggest hits"), "today-s-biggest-hits"},
		{titled("Throwback"), "throwback"},
		{testShelf{title: "Throwback", strapline: "CLASSICS"}, "throwback"},
		{titled("Listen together"), "listen-together"},
		{titled("Music videos for you"), "music-videos-for-you"},
		{titled("Live performances"), "live-performances"},
		{titled("Because you listened to Air"), "because"},
		{titled("Because you like Air"), "because"},
		{artist("Air", "BECAUSE YOU LIKED"), "because"},
		{titled("Similar to Air"), "similar"},
		{artist("Air", "SIMILAR TO"), "similar"},
		{artist("Air", "MORE FROM"), "more-from"},
		{artist("Air", ""), "artist"},
		{testShelf{title: "Some channel", browseID: "UCuser", pageType: "MUSIC_PAGE_TYPE_USER_CHANNEL"}, "some-channel"},
		{testShelf{title: "New releases", browseID: "FEmusic_new_releases_albums"}, "FEmusic_new_releases_albums"},
		{testShelf{title: "Mixed for you", browseID: "FEmusic_mixed_for_you"}, "FEmusic_mixed_for_you"},
		{testShelf{}, ""},
	}
	var feed []testShelf
	for i, c := range cases {
		c.shelf.items = []string{"PL" + strconv.Itoa(i)}
		feed = append(feed, c.shelf)
	}
	k := &kindTube{routes: map[string]string{"browse FEmusic_home": homeJSON(t, feed...)}}
	d, _ := kindDiscovery(t, k, "en", "")
	shelves := recommend(t, d)
	require.Len(t, shelves, len(cases))
	for i, c := range cases {
		t.Run(strings.TrimSpace(c.shelf.strapline+" "+c.shelf.title+" "+c.shelf.pageType), func(t *testing.T) {
			assert.Equal(t, c.kind, shelves[i].Kind)
			assert.Equal(t, c.shelf.strapline, shelves[i].Strapline)
		})
	}
	assert.Len(t, k.bodies, 1, "the English feed is its own reference")
}

var recordedHome = map[string]string{
	"browse FEmusic_home":                           "home-signed.json",
	"browse continuation CONT-home-signed-1":        "home-signed-cont.json",
	"browse continuation CONT-home-signed-cont-1":   "home-signed-cont-2.json",
	"browse continuation CONT-home-signed-cont-2-1": "{}",
}

var germanHome = strings.NewReplacer(
	`"Song mixes"`, `"Songmixe"`, `"Forgotten favorites"`, `"Vergessene Favoriten"`, `"Listen together"`, `"Gemeinsam hören"`,
	`"STATION"`, `"SENDER"`, `"New releases"`, `"Neuerscheinungen"`, `"Your daily discover"`, `"Deine Entdeckungen"`,
	`"Home Text 116"`, `"Stimmungen"`, `"Recaps"`, `"Rückblicke"`, `"Shows for you"`, `"Sendungen"`, `"From the community"`, `"Aus der Community"`,
)

// The title and kind of every shelf of the signed-in recordings.
var recordedKinds = []string{
	"song-mixes", "forgotten-favorites", "listen-together",
	"FEmusic_new_releases_albums", "your-daily-discover", "FEmusic_moods_and_genres_category",
	"recaps", "from-the-community",
}

func TestShelvesInAnotherLanguageTakeTheirKindsFromTheEnglishFeed(t *testing.T) {
	s := testenv.NewSteps(t)
	k := &kindTube{routes: recordedHome, localize: germanHome}
	d, clock := kindDiscovery(t, k, "de", "")

	s.Step("the first answer has the kinds of the English feed")
	got := recommend(t, d)
	require.Equal(s, recordedKinds, shelfKindList(got))
	assert.Equal(s, "Songmixe", got[0].Title)
	assert.Equal(s, "songmixe", got[0].ID, "ids stay as they were")
	assert.Equal(s, "SENDER", got[2].Strapline)
	read := k.english()
	assert.Positive(s, read)

	s.Step("known titles don't read the English feed again")
	clock.advance(time.Hour)
	assert.Equal(s, recordedKinds, shelfKindList(recommend(t, d)))
	assert.Equal(s, read, k.english())

	s.Step("another account or language starts with nothing")
	other, _ := kindDiscovery(t, k, "de", "")
	recommend(t, other)
	assert.Equal(s, 2*read, k.english())
}

func TestTheRecordedEnglishFeedHasTheSameKinds(t *testing.T) {
	d, _ := kindDiscovery(t, &kindTube{routes: recordedHome}, "en", "")
	assert.Equal(t, recordedKinds, shelfKindList(recommend(t, d)))
}

func TestShelvesAreMatchedToTheEnglishFeed(t *testing.T) {
	english := homeJSON(t,
		testShelf{title: "Quick picks", items: []string{"q1", "q2", "q3"}},
		testShelf{title: "Listen again", items: []string{"l1", "l2", "l3", "q1"}},
		testShelf{title: "Your own mixes", browseID: "VLmix", items: []string{"m1"}},
		testShelf{title: "Long listens", items: []string{"t1"}},
		testShelf{title: "Short listens", items: []string{"t1"}},
		testShelf{title: "Air", strapline: "SIMILAR TO", items: []string{"s1", "s2"}},
		testShelf{title: "Elsewhere", items: []string{"e1", "e2", "e3", "e4", "e5"}},
	)
	german := homeJSON(t,
		testShelf{title: "Nochmal", items: []string{"l3", "l2", "l1", "q1"}},
		testShelf{title: "Schnellauswahl", items: []string{"q1", "q3", "q2"}},
		testShelf{title: "Deine Mixe", browseID: "VLmix", items: []string{"other"}},
		testShelf{title: "Nicht dabei", items: []string{"x1"}},
		testShelf{title: "Kurz", items: []string{"t1"}},
		testShelf{title: "Air", strapline: "ÄHNLICH WIE", items: []string{"s2", "s1"}},
		testShelf{title: "Nur zufällig", items: []string{"e1", "n2", "n3", "n4", "n5"}},
	)
	k := &kindTube{routes: map[string]string{"browse FEmusic_home": german}, en: map[string]string{"browse FEmusic_home": english}}
	d, clock := kindDiscovery(t, k, "de", "")

	assert.Equal(t, []string{"listen-again", "quick-picks", "your-own-mixes", "", "short-listens", "similar", ""},
		shelfKindList(recommend(t, d)), "by browse id, then by shared items, with the position between equals")

	k.set(func() {
		k.routes["browse FEmusic_home"] = homeJSON(t, testShelf{title: "Justice", strapline: "ÄHNLICH WIE", items: []string{"j1"}})
	})
	clock.advance(48 * time.Hour)
	before := k.english()
	assert.Equal(t, []string{"similar"}, shelfKindList(recommend(t, d)), "the strapline names the kind whatever the subject")
	assert.Equal(t, before, k.english())
}

func TestAFailingReferenceLeavesTheShelvesAndBacksOffBriefly(t *testing.T) {
	s := testenv.NewSteps(t)
	k := &kindTube{routes: recordedHome, localize: germanHome, failEn: true}
	d, clock := kindDiscovery(t, k, "de", "")
	refresh := func() []source.Shelf {
		got, err := d.Recommendations(source.WithRefresh(t.Context()))
		require.NoError(s, err)
		return got
	}

	s.Step("the shelves come without kinds")
	got := recommend(t, d)
	require.Len(s, got, len(recordedKinds))
	assert.Equal(s, "Songmixe", got[0].Title)
	assert.Empty(s, got[0].Kind)
	assert.Equal(s, "FEmusic_new_releases_albums", got[3].Kind, "browse ids need no reference")
	failed := k.english()

	s.Step("the reference isn't asked again at once")
	k.set(func() { k.failEn = false })
	clock.advance(4 * time.Minute)
	assert.Empty(s, refresh()[0].Kind)
	assert.Equal(s, failed, k.english())

	s.Step("a few minutes later it is")
	clock.advance(2 * time.Minute)
	assert.Equal(s, recordedKinds, shelfKindList(refresh()))
}

func TestAnUnmatchedTitleWaitsByItself(t *testing.T) {
	s := testenv.NewSteps(t)
	lonely := testShelf{title: "Nur hier", items: []string{"a"}}
	fresh := testShelf{title: "Neu", items: []string{"n"}}
	k := &kindTube{
		routes: map[string]string{"browse FEmusic_home": homeJSON(t, lonely)},
		en:     map[string]string{"browse FEmusic_home": homeJSON(t, testShelf{title: "Fresh", items: []string{"n"}})},
	}
	d, clock := kindDiscovery(t, k, "de", "")

	s.Step("a title the reference lacks stays without a kind")
	assert.Equal(s, []string{""}, shelfKindList(recommend(t, d)))
	require.Equal(s, 1, k.english())

	s.Step("it isn't read for again right away")
	clock.advance(11 * time.Minute)
	assert.Equal(s, []string{""}, shelfKindList(recommend(t, d)))
	assert.Equal(s, 1, k.english())

	s.Step("another unknown title is read for at once")
	k.set(func() { k.routes["browse FEmusic_home"] = homeJSON(t, lonely, fresh) })
	clock.advance(11 * time.Minute)
	assert.Equal(s, []string{"", "fresh"}, shelfKindList(recommend(t, d)))
	assert.Equal(s, 2, k.english())

	s.Step("after a pause the unmatched one is tried again")
	k.set(func() {
		k.en["browse FEmusic_home"] = homeJSON(t, testShelf{title: "Only there", items: []string{"a"}})
	})
	clock.advance(31 * time.Minute)
	assert.Equal(s, []string{"only-there", "fresh"}, shelfKindList(recommend(t, d)))
	assert.Equal(s, 3, k.english())
}

func TestReferenceReadsAreCappedPerDay(t *testing.T) {
	k := &kindTube{
		routes: map[string]string{},
		en:     map[string]string{"browse FEmusic_home": homeJSON(t, testShelf{title: "Fresh", items: []string{"n"}})},
	}
	d, clock := kindDiscovery(t, k, "de", "")
	next := func(i int) []source.Shelf {
		k.set(func() {
			k.routes["browse FEmusic_home"] = homeJSON(t, testShelf{title: "Titel " + strconv.Itoa(i), items: []string{"n"}})
		})
		clock.advance(11 * time.Minute)
		return recommend(t, d)
	}
	for i := range maxDailyReferenceReads {
		assert.Equal(t, []string{"fresh"}, shelfKindList(next(i)))
	}
	assert.Equal(t, []string{""}, shelfKindList(next(100)), "successful reads count too")
	assert.Equal(t, maxDailyReferenceReads, k.english())

	clock.advance(24 * time.Hour)
	assert.Equal(t, []string{"fresh"}, shelfKindList(next(101)))
}

func TestASlowReferenceDoesNotHoldTheShelvesBack(t *testing.T) {
	hold := make(chan struct{})
	k := &kindTube{routes: recordedHome, localize: germanHome, holdEn: hold}
	d, _ := kindDiscovery(t, k, "de", "")
	d.refGrace = time.Millisecond

	got := recommend(t, d)
	require.Len(t, got, len(recordedKinds))
	assert.Empty(t, got[0].Kind)
	assert.Equal(t, []bool{true, true, true, false, true, false, true, true}, pendingList(got),
		"the shelves of the later pages too")

	close(hold)
	assert.Eventually(t, func() bool { return recommend(t, d)[0].Kind == "song-mixes" }, testenv.Wait, time.Millisecond,
		"the kinds arrive with a later answer, from the kept feed too")
}

func TestTheReferenceIsThePlainHomeBrowseInEnglish(t *testing.T) {
	k := &kindTube{routes: recordedHome, localize: germanHome}
	d, _ := kindDiscovery(t, k, "de", "SID=s; SAPISID=abc")
	recommend(t, d)

	sent := map[string][]string{}
	for i, b := range k.bodies {
		assert.True(t, k.signed[i], "the feed is the account's")
		hl := hlOf(b)
		b["context"].(map[string]any)["client"].(map[string]any)["hl"] = ""
		var raw bytes.Buffer
		require.NoError(t, json.NewEncoder(&raw).Encode(b))
		sent[hl] = append(sent[hl], raw.String())
	}
	assert.Equal(t, sent["de"], sent["en"])
}

func pendingList(shelves []source.Shelf) []bool {
	out := make([]bool, len(shelves))
	for i, s := range shelves {
		out[i] = s.KindPending
	}
	return out
}

func TestAKindIsPendingOnlyWhileAReadMayFillIt(t *testing.T) {
	s := testenv.NewSteps(t)
	feed := homeJSON(t,
		testShelf{title: "Bekannt", items: []string{"a"}},
		testShelf{title: "Nur hier", items: []string{"x"}},
		testShelf{strapline: "OHNE TITEL", items: []string{"y"}},
		testShelf{title: "Neuheiten", browseID: "FEmusic_new_releases_albums", items: []string{"z"}},
	)
	hold := make(chan struct{})
	k := &kindTube{
		routes: map[string]string{"browse FEmusic_home": feed, "browse FEmusic_moods_and_genres_category abc": feed},
		en:     map[string]string{"browse FEmusic_home": homeJSON(t, testShelf{title: "Known", items: []string{"a"}})},
		holdEn: hold,
	}
	d, clock := kindDiscovery(t, k, "de", "")
	d.refGrace = time.Millisecond

	s.Step("pending while the read runs, for a titled shelf without a kind")
	got := recommend(t, d)
	assert.Equal(s, []bool{true, true, false, false}, pendingList(got))

	s.Step("a page that is kept never says so")
	category, err := d.ExploreCategory(t.Context(), "abc")
	require.NoError(s, err)
	assert.Equal(s, []bool{false, false, false, false}, pendingList(category))
	for _, sh := range category {
		assert.False(s, sh.KindUnknown)
	}

	s.Step("once the read is over, the kept feed doesn't either")
	close(hold)
	d.work.Wait()
	got = recommend(t, d)
	assert.Equal(s, []string{"known", "", "", "FEmusic_new_releases_albums"}, shelfKindList(got))
	assert.Equal(s, []bool{false, false, false, false}, pendingList(got))

	s.Step("nor while the unmatched title pauses")
	clock.advance(11 * time.Minute)
	assert.Equal(s, []bool{false, false, false, false}, pendingList(recommend(t, d)))
	assert.Equal(s, 1, k.english())
}

func TestNoKindIsPendingAfterAFailedReadOrPastTheCap(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(k *kindTube, d *discovery)
	}{
		{"failed", func(k *kindTube, _ *discovery) { k.failEn = true }},
		{"capped", func(_ *kindTube, d *discovery) {
			for range maxDailyReferenceReads {
				d.kinds.reads = append(d.kinds.reads, d.now())
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := &kindTube{routes: recordedHome, localize: germanHome}
			d, _ := kindDiscovery(t, k, "de", "")
			tt.setup(k, d)
			got := recommend(t, d)
			assert.Empty(t, got[0].Kind)
			assert.NotContains(t, pendingList(got), true)
		})
	}
}

// A refresh reads the feed again; whoever asks meanwhile gets the kept one.
func TestTheKeptFeedSaysPendingWhileARefreshReadsItsKinds(t *testing.T) {
	first := homeJSON(t, testShelf{title: "Bekannt", items: []string{"a"}})
	first = strings.Replace(first, `"sectionListRenderer":{`, `"sectionListRenderer":{"continuations":[{"nextContinuationData":{"continuation":"more"}}],`, 1)
	k := &kindTube{
		routes: map[string]string{"browse FEmusic_home": first, "browse continuation more": "{}"},
		failEn: true,
	}
	d, clock := kindDiscovery(t, k, "de", "")
	recommend(t, d)
	k.set(func() { k.failEn, k.hold, k.holdDone = false, "browse continuation more", make(chan struct{}) })
	clock.advance(6 * time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = d.Recommendations(source.WithRefresh(t.Context()))
	}()
	assert.Eventually(t, func() bool { return k.english() >= 2 }, testenv.Wait, time.Millisecond)

	assert.Equal(t, []bool{true}, pendingList(recommend(t, d)))
	close(k.holdDone)
	<-done
}

func TestAShelfWithoutAKindSaysWhetherItWasLookedUp(t *testing.T) {
	titled := testShelf{title: "Bekannt", items: []string{"a"}}
	matching := testShelf{title: "Known", items: []string{"a"}}
	other := testShelf{title: "Other", items: []string{"b"}}
	type state struct {
		kind             string
		pending, unknown bool
	}
	for _, tt := range []struct {
		name           string
		lang           string
		shelf, counter testShelf
		// setup prepares the fake and the discovery before the first answer,
		// then runs between it and the answer looked at.
		setup func(t *testing.T, k *kindTube, d *discovery)
		then  func(c *kindClock)
		want  state
	}{
		{name: "a read is running", setup: func(t *testing.T, k *kindTube, d *discovery) {
			k.holdEn, d.refGrace = make(chan struct{}), time.Millisecond
			t.Cleanup(func() { close(k.holdEn) })
		}, want: state{pending: true}},
		{name: "the read failed", setup: func(_ *testing.T, k *kindTube, _ *discovery) { k.failEn = true },
			want: state{unknown: true}},
		{name: "paused after a failure", setup: func(_ *testing.T, k *kindTube, _ *discovery) { k.failEn = true },
			then: func(c *kindClock) { c.advance(time.Minute) }, want: state{unknown: true}},
		{name: "past the day's reads", setup: func(_ *testing.T, _ *kindTube, d *discovery) {
			for range maxDailyReferenceReads {
				d.kinds.reads = append(d.kinds.reads, d.now())
			}
		}, want: state{unknown: true}},
		{name: "the kinds file isn't read yet", setup: func(t *testing.T, _ *kindTube, d *discovery) {
			path := filepath.Join(t.TempDir(), "k.json")
			require.NoError(t, syscall.Mkfifo(path, 0o600))
			d.kinds.keepIn(path, "mine", "de")
			d.loadWait = time.Millisecond
			t.Cleanup(func() {
				w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
				if assert.NoError(t, err) {
					_ = w.Close()
				}
			})
		}, want: state{unknown: true}},
		{name: "looked up without a match", counter: other},
		{name: "looked up without a match, pause over", counter: other,
			then: func(c *kindClock) { c.advance(unmatchedRetry + time.Minute) }},
		{name: "resolved", want: state{kind: "known"}},
		{name: "English", lang: "en", want: state{kind: "known"}},
		{name: "no title", shelf: testShelf{strapline: "OHNE TITEL", items: []string{"a"}},
			setup: func(_ *testing.T, k *kindTube, _ *discovery) { k.failEn = true }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.shelf.items == nil {
				tt.shelf = titled
			}
			if tt.counter.items == nil {
				tt.counter = matching
			}
			if tt.lang == "" {
				tt.lang = "de"
			}
			k := &kindTube{
				routes: map[string]string{
					"browse FEmusic_home":                          homeJSON(t, tt.shelf),
					"browse FEmusic_moods_and_genres_category abc": homeJSON(t, tt.shelf),
				},
				en: map[string]string{"browse FEmusic_home": homeJSON(t, tt.counter)},
			}
			d, clock := kindDiscovery(t, k, tt.lang, "")
			if tt.setup != nil {
				tt.setup(t, k, d)
			}
			got := recommend(t, d)
			if tt.then != nil {
				tt.then(clock)
				// the kept feed, before anything reads again
				d.mu.Lock()
				for key, e := range d.cache {
					e.at = d.now()
					d.cache[key] = e
				}
				d.mu.Unlock()
				got = recommend(t, d)
			}
			require.Len(t, got, 1)
			assert.Equal(t, tt.want, state{got[0].Kind, got[0].KindPending, got[0].KindUnknown})

			kept, err := d.ExploreCategory(t.Context(), "abc")
			require.NoError(t, err)
			assert.False(t, kept[0].KindPending || kept[0].KindUnknown, "a page that is kept says neither")
		})
	}
}
