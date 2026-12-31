package ytmusic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// holding leaves the requests match picks unanswered until the client drops
// them, and counts both.
type holding struct {
	next  http.Handler
	match func(path string, body map[string]any) bool

	seen, held, dropped atomic.Int32
}

func (h *holding) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	h.seen.Add(1)
	if h.match(r.URL.Path, body) {
		h.held.Add(1)
		<-r.Context().Done()
		h.dropped.Add(1)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	h.next.ServeHTTP(w, r)
}

func holdingSource(t *testing.T, next http.Handler, match func(string, map[string]any) bool) (*Source, *holding) {
	t.Helper()
	h := &holding{next: next, match: match}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true},
		source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s, h
}

func TestClosingALibraryEndsTheReadsThatOutliveTheirRequest(t *testing.T) {
	continuation := func(_ string, body map[string]any) bool { return body["continuation"] != nil }
	for name, c := range map[string]struct {
		// routes name recorded responses, pages hold their own.
		routes map[string]string
		pages  map[string]string
		match  func(string, map[string]any) bool
		// start begins a read whose caller then gives up or is answered.
		start func(t *testing.T, ctx context.Context, s *Source)
	}{
		"a Home shelf": {
			match: func(_ string, body map[string]any) bool { return body["browseId"] == "FEmusic_new_releases_albums" },
			start: func(_ *testing.T, ctx context.Context, s *Source) {
				_, _ = s.HomeShelf(ctx, source.ShelfNewReleases)
			},
		},
		"the rest of a playlist": {
			pages: map[string]string{"browse VL" + ownID: longOwnPlaylist(t, "MORE")},
			match: continuation,
			start: func(_ *testing.T, ctx context.Context, s *Source) {
				_, _ = s.PlaylistFirst(ctx, ownID, false, func(source.Playlist, error) {})
			},
		},
		"the next search page": {
			routes: map[string]string{"search q " + searchFilters["tracks"]: "search-songs-page.json"},
			match:  continuation,
			start: func(_ *testing.T, ctx context.Context, s *Source) {
				s.SetHideAI(true)
				_, _ = s.CatalogSearchPage(ctx, "q", source.CatalogTracks, "")
			},
		},
		"an artist's songs": {
			routes: map[string]string{"browse " + realArtist: "artist.json"},
			match:  func(_ string, body map[string]any) bool { return body["browseId"] == "VL"+artistSongsID },
			start: func(_ *testing.T, ctx context.Context, s *Source) {
				_, _, _ = s.CatalogArtistSongs(ctx, realArtist, source.SortPlays, 0, 10)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			routes := map[string]string{}
			for k, file := range c.routes {
				routes[k] = discFixture(t, file)
			}
			maps.Copy(routes, c.pages)
			s, h := holdingSource(t, &discTube{routes: routes}, c.match)
			ctx, leave := context.WithCancel(t.Context())
			returned := make(chan struct{})
			go func() {
				defer close(returned)
				c.start(t, ctx, s)
			}()
			require.Eventually(t, func() bool { return h.held.Load() == 1 }, testenv.Wait, time.Millisecond)
			leave()
			<-returned
			assert.Zero(t, h.dropped.Load(), "the read goes on without its caller")

			require.NoError(t, s.Close())
			assert.Eventually(t, func() bool { return h.dropped.Load() == 1 }, testenv.Wait, time.Millisecond, "Close cuts it")

			late, cancel := context.WithTimeout(t.Context(), testenv.Wait)
			defer cancel()
			c.start(t, late, s)
			assert.NoError(t, late.Err(), "a read of a closed library ends, it doesn't hang")
		})
	}
}

// filterServer is YouTube Music as far as the AI filter goes. A label request
// for hanging is left unanswered until it is dropped.
func filterServer(t *testing.T) (*httptest.Server, *holding) {
	t.Helper()
	h := &holding{
		match: func(_ string, body map[string]any) bool { return body["videoId"] == hangingTrack },
		next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == aiListPath {
				_, _ = w.Write([]byte(listText(listedArtist)))
				return
			}
			var body struct {
				VideoID string `json:"videoId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(`{"currentVideoEndpoint":{"watchEndpoint":{"videoId":"` + body.VideoID + `"}},"playerOverlays":{"playerOverlayRenderer":` + aiOverlay + `}}`))
		}),
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, h
}

const (
	labelledTrack = "labelled001"
	hangingTrack  = "hangingtrck"
)

func openFilters() (n int) {
	filters.Lock()
	defer filters.Unlock()
	return len(filters.byKey)
}

func TestTheAIFilterLivesAsLongAsALibraryUsesIt(t *testing.T) {
	s := testenv.NewSteps(t)
	srv, h := filterServer(t)
	env := source.Env{CacheDir: filepath.Join(t.TempDir(), "cache")}
	lib := source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true}
	open := openFilters()

	s.Step("saving a library builds the new source before the old one closes: they share the filter")
	old, err := build(lib, env, srv.URL)
	require.NoError(s, err)
	saved, err := build(lib, env, srv.URL)
	require.NoError(s, err)
	require.Same(s, old.hide.sharedFilter, saved.hide.sharedFilter)
	require.NoError(s, old.Close())
	require.NoError(s, old.Close(), "closing twice gives the filter up once")
	saved.hide.checks.Check(t.Context(), []string{labelledTrack}, testenv.Wait)
	assert.Equal(s, aifilter.AI, saved.hide.checks.Known(labelledTrack), "the filter still works")

	s.Step("the last Close ends the checks, writes the verdicts once and forgets the filter")
	saved.hide.checks.Prefetch([]string{hangingTrack})
	require.Eventually(s, func() bool { return h.held.Load() == 1 }, testenv.Wait, time.Millisecond)
	require.NoError(s, saved.Close())
	assert.Eventually(s, func() bool { return h.dropped.Load() == 1 }, testenv.Wait, time.Millisecond)
	assert.Equal(s, open, openFilters())
	assert.FileExists(s, filepath.Join(env.CacheDir, "aifilter", "labelled.txt"))

	s.Step("nothing brings a removed folder back")
	require.NoError(s, os.RemoveAll(env.CacheDir))
	before := h.seen.Load()
	saved.hide.checks.Prefetch([]string{"latertrack1"})
	saved.hide.checks.Flush()
	saved.SetHideAI(true)
	assert.Equal(s, before, h.seen.Load())
	assert.NoDirExists(s, env.CacheDir)
}

func TestTheDaemonsManagerClosesTheFilterAndSavingALibraryKeepsIt(t *testing.T) {
	s := testenv.NewSteps(t)
	srv, h := filterServer(t)
	t.Setenv("DMUSIC_YTMUSIC_BASE", srv.URL)
	store, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(s, err)
	t.Cleanup(func() { _ = store.Close() })
	m := library.NewManager(store, source.Registry{Kind: Factory}, source.Env{Secrets: &coreSecrets{vals: map[string]string{}}, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	open := openFilters()
	filterOf := func(id string) *sharedFilter {
		src, err := m.Get(id)
		require.NoError(s, err)
		return src.(*anonymous).hide.sharedFilter
	}

	s.Step("saving the library's settings keeps the running filter")
	lib, err := m.Add(t.Context(), Kind, "YouTube Music", map[string]any{"url": accountURL, source.ConfigAnonymous: true}, nil)
	require.NoError(s, err)
	running := filterOf(lib.ID)
	_, err = m.Update(t.Context(), lib.ID, "Renamed", nil, nil)
	require.NoError(s, err)
	assert.Same(s, running, filterOf(lib.ID))
	assert.Equal(s, open+1, openFilters(), "the probe of the save left none behind")

	s.Step("closing the manager, as the daemon does on its way out, closes it")
	running.checks.Prefetch([]string{hangingTrack})
	require.Eventually(s, func() bool { return h.held.Load() == 1 }, testenv.Wait, time.Millisecond)
	m.Close()
	assert.Eventually(s, func() bool { return h.dropped.Load() == 1 }, testenv.Wait, time.Millisecond)
	assert.Equal(s, open, openFilters())
}

func TestTheFollowedArtistsShelfLeavesKeptPagesAlone(t *testing.T) {
	s, f := newShelfSource(t, followedRoutes(t), nil)
	shelfAt(s, time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC))
	s.discovery.store("artist|visited", source.ArtistPage{})

	shelf, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)
	require.NotEmpty(t, shelf.Items)

	var kept []string
	for key := range s.discovery.cache {
		if strings.HasPrefix(key, "artist|") || strings.HasPrefix(key, "section|") {
			kept = append(kept, key)
		}
	}
	assert.Equal(t, []string{"artist|visited"}, kept)
	all, _ := f.requests()
	assert.Greater(t, len(all), 1, "the shelf did read the artists' pages")
}
