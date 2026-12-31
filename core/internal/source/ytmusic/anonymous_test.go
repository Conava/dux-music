package ytmusic

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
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

// sessionWatch is a server that answers from fixtures and remembers every
// request that carried a session.
type sessionWatch struct {
	*httptest.Server
	mu       sync.Mutex
	requests int
	signed   []string
}

func newSessionWatch(t *testing.T) *sessionWatch {
	t.Helper()
	w := &sessionWatch{}
	w.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.requests++
		if r.Header.Get("Authorization") != "" || strings.Contains(r.Header.Get("Cookie"), "SAPISID") ||
			strings.Contains(r.Header.Get("Cookie"), "SID=") {
			w.signed = append(w.signed, r.URL.Path)
		}
		w.mu.Unlock()
		file := map[string]string{"/youtubei/v1/search": "search-all.json", "/youtubei/v1/browse": "album.json",
			"/youtubei/v1/next": "next-radio.json"}[r.URL.Path]
		if file == "" {
			http.NotFound(rw, r)
			return
		}
		_, _ = rw.Write(coreFixture(t, file))
	}))
	t.Cleanup(w.Close)
	return w
}

func anonymousSource(t *testing.T, srv *sessionWatch) source.Source {
	t.Helper()
	t.Setenv("DMUSIC_YTMUSIC_BASE", srv.URL)
	// A session left in the keyring must not matter.
	secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
	src, err := Factory(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true,
		Config: map[string]any{source.ConfigAnonymous: true}}, source.Env{Secrets: secrets, CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = src.Close() })
	return src
}

func TestAnAnonymousLibraryOffersOnlyWhatNeedsNoAccount(t *testing.T) {
	t.Run("it reports no capability that needs an account", func(t *testing.T) {
		src := anonymousSource(t, newSessionWatch(t))

		assert.ElementsMatch(t, []string{
			source.CapPing, source.CapCover, source.CapDetails, source.CapLyrics, source.CapSaveFiles, source.CapSaveFormat,
			source.CapFavorites, source.CapOnlineCatalog, source.CapRecommendations, source.CapExplore,
			source.CapRadio, source.CapCatalogPages, source.CapArtistReleases, source.CapArtistSongs, source.CapShareLinks,
		}, source.Capabilities(src))
		_, syncs := src.(source.CatalogSync)
		_, ownPlaylists := src.(source.Playlists)
		_, favorites := src.(source.Favorites)
		_, reportsSignIn := src.(source.SignInReporter)
		assert.False(t, syncs || ownPlaylists || favorites || reportsSignIn)
	})
	t.Run("it needs no keyring", func(t *testing.T) {
		t.Setenv("DMUSIC_YTMUSIC_BASE", "")
		src, err := Factory(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true,
			Config: map[string]any{source.ConfigAnonymous: true}}, source.Env{Secrets: &coreBrokenSecrets{}, CacheDir: t.TempDir()})
		require.NoError(t, err)
		_ = src.Close()
	})
}

func TestAnonymousCallsNeverCarryTheSession(t *testing.T) {
	srv := newSessionWatch(t)
	src := anonymousSource(t, srv)
	ctx := t.Context()

	_, err := src.(source.Pinger).Ping(ctx)
	require.NoError(t, err)
	res, err := src.(source.OnlineCatalog).CatalogSearch(ctx, "daft punk", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, res.Tracks)
	_, err = src.(source.OnlineCatalog).CatalogAlbum(ctx, "MPREb_K8qWMWVqXGi")
	require.NoError(t, err)
	_, err = src.(source.Radio).Radio(ctx, "IluRBvnYMoY", 3)
	require.NoError(t, err)

	srv.mu.Lock()
	defer srv.mu.Unlock()
	assert.Positive(t, srv.requests)
	assert.Empty(t, srv.signed, "requests that carried the stored session")
}

func anonymousManager(t *testing.T, srv *coreServer) (*library.Manager, *coreSecrets) {
	t.Helper()
	t.Setenv("DMUSIC_YTMUSIC_BASE", srv.URL)
	store, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	secrets := &coreSecrets{vals: map[string]string{}}
	m := library.NewManager(store, source.Registry{Kind: Factory}, source.Env{Secrets: secrets, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	return m, secrets
}

func favoriteIDs(t *testing.T, m *library.Manager) []string {
	t.Helper()
	res, err := m.Favorites(t.Context())
	require.NoError(t, err)
	var ids []string
	for _, tr := range res.Tracks {
		ids = append(ids, tr.ID)
	}
	return ids
}

func TestAnAnonymousLibraryKeepsItsHeartsInTheAppAndSignsInWithoutLosingThem(t *testing.T) {
	srv := coreLibraryServer(t)
	srv.account = coreFixture(t, "account.json")
	m, secrets := anonymousManager(t, srv)
	ctx := t.Context()

	lib, err := m.Add(ctx, Kind, "YouTube Music", map[string]any{"url": accountURL, source.ConfigAnonymous: true}, nil)
	require.NoError(t, err)
	assert.Empty(t, secrets.vals, "no session is stored")
	assert.Equal(t, false, lib.Config[source.ConfigSyncFavorites], "hearts stay in the app")
	info, err := m.Retry(ctx, lib.ID)
	require.NoError(t, err)
	assert.True(t, info.Available)
	assert.NotContains(t, info.Capabilities, source.CapScan)
	assert.Nil(t, info.SyncFavorites, "there is no service to sync with")
	assert.Zero(t, srv.count("account"))

	// A heart on a catalog track lands in the app's favorites only.
	src, err := m.Get(lib.ID)
	require.NoError(t, err)
	album, err := src.(source.OnlineCatalog).CatalogAlbum(ctx, coreSavedAlbumID)
	require.NoError(t, err)
	require.NotEmpty(t, album.Tracks)
	liked := album.Tracks[0].ID
	fav, err := m.FavoritesFor(lib.ID)
	require.NoError(t, err)
	require.NoError(t, fav.SetFavorite(ctx, source.ItemTrack, liked, true))
	yes := true
	m.MarkChanged(ctx, lib.ID, source.ItemTrack, liked, &yes, nil)
	require.Eventually(t, func() bool { return slices.Contains(favoriteIDs(t, m), liked) }, testenv.Wait, 20*time.Millisecond)
	assert.Zero(t, srv.count("like"), "nothing is sent")

	// Signing in turns the same library into the account's.
	_, err = m.Update(ctx, lib.ID, "", map[string]any{"username": "Test Account", "account": "Test Account", source.ConfigAnonymous: nil},
		map[string]string{source.SecretCookies: "SID=s; SAPISID=abc"})
	require.NoError(t, err)
	infos, err := m.List(ctx)
	require.NoError(t, err)
	require.Len(t, infos, 1)
	assert.Equal(t, lib.ID, infos[0].ID)
	assert.Contains(t, infos[0].Capabilities, source.CapScan)
	assert.Contains(t, infos[0].Capabilities, source.CapSubscribe)
	assert.NotContains(t, infos[0].Config, source.ConfigAnonymous)
	assert.Contains(t, favoriteIDs(t, m), liked, "the earlier heart stays")
	if on := infos[0].SyncFavorites; assert.NotNil(t, on) {
		assert.False(t, *on, "they are sent only when Sync favorites is turned on")
	}
}
