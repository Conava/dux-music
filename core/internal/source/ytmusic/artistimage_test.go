package ytmusic

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// pictureHost stands in for YouTube's picture hosts.
type pictureHost struct {
	img   []byte
	mu    sync.Mutex
	asked []string
	// dead are addresses that are gone, down makes every request fail.
	dead string
	down bool
	// refuse answers 403, as a host that limits requests.
	refuse bool
}

func (p *pictureHost) set(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

func (p *pictureHost) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	p.asked = append(p.asked, r.URL.String())
	dead, down, refuse := p.dead, p.down, p.refuse
	p.mu.Unlock()
	status := http.StatusOK
	switch {
	case down:
		status = http.StatusServiceUnavailable
	case refuse:
		status = http.StatusForbidden
	case dead != "" && strings.Contains(r.URL.Path, dead):
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(p.img)), Request: r}, nil
}

// pictureRig is one run of the daemon: a library over a database and a cover
// cache that outlast it, and the service's picture host.
type pictureRig struct {
	s     *Source
	tube  *discTube
	host  *pictureHost
	store *library.Store
	stop  func()
	// status answers these browse keys with an HTTP error.
	status sync.Map
}

func newPictureRig(t *testing.T, dir string, routes map[string]string, hold func(string)) *pictureRig {
	t.Helper()
	tube := &discTube{routes: routes, gate: hold}
	r := &pictureRig{tube: tube}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		k := tube.key(strings.TrimPrefix(req.URL.Path, "/youtubei/v1/"), body)
		if code, ok := r.status.Load(k); ok {
			http.Error(w, "no", code.(int))
			return
		}
		req.Body = io.NopCloser(bytes.NewReader(raw))
		tube.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	store, err := library.Open(t.Context(), filepath.Join(dir, "library.db"))
	require.NoError(t, err)
	lib := source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true,
		Config: map[string]any{source.ConfigAnonymous: true}}
	if libs, err := store.Libraries(t.Context()); assert.NoError(t, err) && len(libs) == 0 {
		require.NoError(t, store.AddLibrary(t.Context(), lib))
	}
	s, err := build(lib, source.Env{CacheDir: dir, Pictures: store}, srv.URL)
	require.NoError(t, err)
	r.s, r.store, r.host = s, store, &pictureHost{img: coreImage(t)}
	s.covers.Transport = r.host
	r.stop = sync.OnceFunc(func() {
		assert.NoError(t, s.Close())
		assert.NoError(t, store.Close())
		conns.Delete(srv.URL)
	})
	t.Cleanup(r.stop)
	return r
}

func artistPageJSON(picture string) string {
	thumb := ""
	if picture != "" {
		thumb = `,"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"` + picture + `","width":540,"height":225}]}}}`
	}
	return `{"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"Some Artist"}]}` + thumb + `}}}`
}

func TestAnArtistsPictureIsReadFromItsPage(t *testing.T) {
	const picture = "https://lh3.googleusercontent.com/face=w540-h225-p-l90-rj"
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	r := newPictureRig(t, t.TempDir(), map[string]string{
		"browse UCface":    artistPageJSON(picture),
		"browse UCplain":   artistPageJSON(""),
		"browse UCforeign": artistPageJSON("https://evil.example/face"),
		"browse UCodd":     `{"contents":{}}`,
	}, func(k string) {
		if k == "browse UCface" {
			<-release
		}
	})
	t.Cleanup(open)
	asks := r.tube.count

	var wg sync.WaitGroup
	paths, errs := [2]string{}, [2]error{}
	for i := range paths {
		wg.Go(func() { paths[i], errs[i] = r.s.ArtistImage(t.Context(), "UCface") })
	}
	require.Eventually(t, func() bool { return asks("browse UCface") > 0 }, testenv.Wait, time.Millisecond)
	assert.Never(t, func() bool { return asks("browse UCface") > 1 }, 100*time.Millisecond, time.Millisecond)
	open()
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, paths[0], paths[1])
	data, err := os.ReadFile(paths[0])
	require.NoError(t, err)
	assert.Equal(t, r.host.img, data)
	_, err = r.s.ArtistImage(t.Context(), "UCface")
	require.NoError(t, err)
	assert.Equal(t, 1, asks("browse UCface"), "the page is read once")
	assert.Equal(t, []string{"https://lh3.googleusercontent.com/face=w544-h544-l90-rj"}, r.host.asked)

	for _, c := range []struct {
		name, id string
		pages    int
	}{
		{"a page without a picture is remembered", "UCplain", 1},
		{"so is an artist without a page", "UCgone", 1},
		{"a picture on another host is not fetched", "UCforeign", 1},
		{"a page that wasn't understood is read again", "UCodd", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			for range 2 {
				_, err := r.s.ArtistImage(t.Context(), c.id)
				require.Error(t, err)
			}
			assert.Equal(t, c.pages, asks("browse "+c.id))
		})
	}
	assert.Len(t, r.host.asked, 1)
}

func TestAPictureSeenInASearchComesWithoutARequestAfterARestart(t *testing.T) {
	const id = "UClYV6hHlupm_S_ObS1W-DYw"
	dir := t.TempDir()
	first := newPictureRig(t, dir, map[string]string{"search daft punk": "search-all.json"}, nil)
	_, err := first.s.CatalogSearch(t.Context(), "daft punk", 5)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, ok := first.store.ArtistPicture(t.Context(), "yt", id)
		return ok
	}, testenv.Wait, time.Millisecond)
	first.stop()

	second := newPictureRig(t, dir, nil, nil)
	path, err := second.s.ArtistImage(t.Context(), id)
	require.NoError(t, err)
	assert.Zero(t, second.tube.count("browse "+id), "the page isn't asked")
	require.Len(t, second.host.asked, 1)
	assert.Contains(t, second.host.asked[0], "/U-SAmNOu4TynE818gLCfKsuHZ0U5YNEtO9mrjSI9WCCKERs98LzrCal5kajBBTQNwdcisoB2Bn-pHp4=w544")
	second.stop()

	third := newPictureRig(t, dir, nil, nil)
	third.host.down = true
	again, err := third.s.ArtistImage(t.Context(), id)
	require.NoError(t, err)
	assert.Equal(t, path, again)
	assert.Empty(t, third.host.asked, "once shown, it comes from disk")
}

func TestADeadPictureAddressIsReadAgainFromThePage(t *testing.T) {
	r := newPictureRig(t, t.TempDir(), map[string]string{
		"browse UCmoved": artistPageJSON("https://lh3.googleusercontent.com/new"),
		"browse UCdead":  artistPageJSON("https://lh3.googleusercontent.com/dead"),
	}, nil)
	r.host.dead = "/dead"
	require.NoError(t, r.store.NotePictures(t.Context(), "yt", map[string]string{
		"UCmoved": "https://lh3.googleusercontent.com/dead", "UCdead": "https://lh3.googleusercontent.com/dead"}))

	_, err := r.s.ArtistImage(t.Context(), "UCmoved")
	require.NoError(t, err)
	url, ok := r.store.ArtistPicture(t.Context(), "yt", "UCmoved")
	assert.True(t, ok)
	assert.Equal(t, "https://lh3.googleusercontent.com/new", url)

	for range 2 {
		_, err = r.s.ArtistImage(t.Context(), "UCdead")
		require.ErrorIs(t, err, source.ErrNotFound)
	}
	assert.Equal(t, 1, r.tube.count("browse UCdead"), "a page with only the dead address has no picture")

	r.host.down = true
	require.NoError(t, r.store.NotePictures(t.Context(), "yt", map[string]string{"UCbusy": "https://lh3.googleusercontent.com/busy"}))
	_, err = r.s.ArtistImage(t.Context(), "UCbusy")
	require.Error(t, err)
	_, ok = r.store.ArtistPicture(t.Context(), "yt", "UCbusy")
	assert.True(t, ok, "a passing failure drops nothing")
	assert.Zero(t, r.tube.count("browse UCbusy"))
}

func TestOnlyAddressesACoverComesFromAreNoted(t *testing.T) {
	r := newPictureRig(t, t.TempDir(), map[string]string{
		"browse UCband": `{"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"Band"}]},"thumbnail":{"thumbnails":[{"url":"https://evil.example/band","width":10}]}}},"contents":{"sectionListRenderer":{"contents":[]}}}`,
		"browse UCgood": `{"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"Good"}]},"thumbnail":{"thumbnails":[{"url":"https://lh3.googleusercontent.com/good","width":10}]}}},"contents":{"sectionListRenderer":{"contents":[]}}}`,
	}, nil)
	for _, id := range []string{"UCband", "UCgood"} {
		_, err := r.s.CatalogArtist(t.Context(), id)
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool {
		_, ok := r.store.ArtistPicture(t.Context(), "yt", "UCgood")
		return ok
	}, testenv.Wait, time.Millisecond, "an artist's page notes its picture")
	_, ok := r.store.ArtistPicture(t.Context(), "yt", "UCband")
	assert.False(t, ok)
}

func TestAnAnonymousLibraryFindsArtistPicturesToo(t *testing.T) {
	s, _ := newShelfSource(t, nil, nil)
	assert.Implements(t, (*source.ArtistImager)(nil), newAnonymous(s))
}

// noted is the address stored for an artist once writes have settled.
func (r *pictureRig) noted(t *testing.T, id string) string {
	t.Helper()
	require.Eventually(t, func() bool {
		r.s.noteMu.Lock()
		defer r.s.noteMu.Unlock()
		return r.s.noted == nil
	}, testenv.Wait, time.Millisecond)
	url, ok := r.store.ArtistPicture(t.Context(), "yt", id)
	if !ok {
		return "(nothing)"
	}
	return url
}

func (r *pictureRig) note(t *testing.T, id, url string) {
	t.Helper()
	require.NoError(t, r.store.NotePictures(t.Context(), "yt", map[string]string{id: url}))
}

func TestOnlyAGoneAddressIsDead(t *testing.T) {
	const face = "https://lh3.googleusercontent.com/face"
	r := newPictureRig(t, t.TempDir(), map[string]string{"browse UCnew": artistPageJSON(face)}, nil)
	r.host.set(func() { r.host.refuse = true })

	r.note(t, "UCkept", face)
	_, err := r.s.ArtistImage(t.Context(), "UCkept")
	require.Error(t, err)
	assert.NotErrorIs(t, err, source.ErrNotFound, "a refusing host says nothing about the artist")
	assert.Equal(t, face, r.noted(t, "UCkept"))
	assert.Zero(t, r.tube.count("browse UCkept"))

	_, err = r.s.ArtistImage(t.Context(), "UCnew")
	require.Error(t, err)
	assert.Equal(t, face, r.noted(t, "UCnew"), "an address refused at first sight is kept")

	r.status.Store("browse UCbad", http.StatusBadRequest)
	_, err = r.s.ArtistImage(t.Context(), "UCbad")
	require.Error(t, err)
	assert.NotErrorIs(t, err, source.ErrNotFound)
	assert.Equal(t, "(nothing)", r.noted(t, "UCbad"), "only a 404 page means the artist has none")

	r.host.set(func() { r.host.refuse = false })
	_, err = r.s.ArtistImage(t.Context(), "UCkept")
	require.NoError(t, err)
}

// An artist's page shows a wide banner, lists and search answers the avatar.
func TestAPagesBannerNeverReplacesAnAvatar(t *testing.T) {
	const id = "UClYV6hHlupm_S_ObS1W-DYw"
	const banner = "https://lh3.googleusercontent.com/banner"
	page := `{"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"A"}]},"thumbnail":{"thumbnails":[{"url":"` + banner +
		`","width":10}]}}},"contents":{"sectionListRenderer":{"contents":[]}}}`
	routes := map[string]string{"search daft punk": "search-all.json", "browse " + id: page}
	for _, settled := range []bool{false, true} {
		r := newPictureRig(t, t.TempDir(), routes, nil)
		_, err := r.s.CatalogSearch(t.Context(), "daft punk", 5)
		require.NoError(t, err)
		if settled {
			r.noted(t, id)
		}
		_, err = r.s.CatalogArtist(t.Context(), id)
		require.NoError(t, err)
		assert.Contains(t, r.noted(t, id), "/U-SAmNOu4TynE818", "written before the page came: %v", settled)
		r.stop()
	}

	r := newPictureRig(t, t.TempDir(), routes, nil)
	r.note(t, id, "")
	_, err := r.s.CatalogArtist(t.Context(), id)
	require.NoError(t, err)
	assert.Equal(t, banner, r.noted(t, id), "a banner fills a gap")
	_, err = r.s.CatalogSearch(t.Context(), "daft punk", 5)
	require.NoError(t, err)
	assert.Contains(t, r.noted(t, id), "/U-SAmNOu4TynE818", "an avatar replaces it")
}

type waitingFormats struct{ formatResolver }

func (waitingFormats) StreamsWait() time.Duration { return time.Minute }

func TestARefusedConnectionReadsPagesOnlyForTheOpenOne(t *testing.T) {
	const face = "https://lh3.googleusercontent.com/face"
	r := newPictureRig(t, t.TempDir(), map[string]string{"browse UCface": artistPageJSON(face)}, nil)
	r.s.formats = waitingFormats{r.s.formats}

	_, err := r.s.ArtistImage(t.Context(), "UCface")
	require.ErrorIs(t, err, source.ErrRateLimited)
	assert.Zero(t, r.tube.count("browse UCface"))
	assert.Equal(t, "(nothing)", r.noted(t, "UCface"))

	r.note(t, "UCknown", face)
	_, err = r.s.ArtistImage(t.Context(), "UCknown")
	require.NoError(t, err, "a noted address needs no page")

	_, err = r.s.ArtistImage(source.WithPriority(t.Context(), source.PriorityForeground), "UCface")
	require.NoError(t, err)
	assert.Equal(t, 1, r.tube.count("browse UCface"))
}

func TestAReadPageNotesTheRelatedArtistsToo(t *testing.T) {
	related := `{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"Other"}]},"navigationEndpoint":{"browseEndpoint":{"browseId":"UCother","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ARTIST"}}}},` +
		`"thumbnailRenderer":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://lh3.googleusercontent.com/other","width":10}]}}}}}`
	page := strings.TrimSuffix(artistPageJSON("https://lh3.googleusercontent.com/face"), "}") +
		`,"contents":{"sectionListRenderer":{"contents":[{"musicCarouselShelfRenderer":{"contents":[` + related + `]}}]}}}`
	r := newPictureRig(t, t.TempDir(), map[string]string{"browse UCface": page}, nil)
	_, err := r.s.ArtistImage(t.Context(), "UCface")
	require.NoError(t, err)
	assert.Equal(t, "https://lh3.googleusercontent.com/other", r.noted(t, "UCother"))
}
