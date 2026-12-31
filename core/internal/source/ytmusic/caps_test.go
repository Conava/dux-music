package ytmusic

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestABuiltSourceListsEveryCapabilityOfItsParts(t *testing.T) {
	st := testenv.NewSteps(t)
	s := coreSource(t, newCoreServer(t))

	st.Step("a signed-in library reports every capability")
	assert.ElementsMatch(st, []string{
		source.CapBrowse, source.CapCover, source.CapScan, source.CapPing,
		source.CapPlaylists, source.CapPlaylistEdit, source.CapPlaylistReorder, source.CapPlaylistDelete, source.CapPlaylistVisible, source.CapPlaylistInvite,
		source.CapFavorites, source.CapDetails, source.CapLyrics,
		source.CapOnlineCatalog, source.CapRecommendations, source.CapExplore, source.CapRadio,
		source.CapSaveFiles, source.CapSaveFormat, source.CapArtistReleases, source.CapCatalogPages, source.CapHomeShelves,
		source.CapArtistSongs, source.CapSubscribe, source.CapShareLinks, source.CapReportPlays,
	}, source.Capabilities(s))

	st.Step("the embedded parts stamp their results with the library")
	require.Equal(st, "yt", s.writer.library)
	require.Equal(st, "yt", s.discovery.library)

	st.Step("built without secrets it still has its parts")
	src, err := Factory(source.Library{ID: "probe", Kind: Kind, Name: "probe"}, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = src.Close() })
	assert.Contains(t, source.Capabilities(src), source.CapOnlineCatalog)
	spec, ok := src.(source.SessionSignIn)
	require.True(t, ok)
	assert.Equal(t, "https://music.youtube.com", spec.Session().SignInURL)

	st.Step("the manager lists the kind and its sign-in spec")
	store, err := library.Open(st.Context(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	m := library.NewManager(store, source.Registry{Kind: Factory}, source.Env{CacheDir: t.TempDir()})

	assert.Equal(t, []string{Kind}, m.Kinds())
	assert.Equal(t, []string{Kind}, m.SessionKinds())
	session, ok := m.SessionSpec(Kind)
	require.True(t, ok)
	assert.Equal(t, []string{"SAPISID"}, session.Required)
}

func TestAnExpiredSessionReachesTheManagerAsSignInExpired(t *testing.T) {
	srv := newCoreServer(t)
	t.Setenv("DMUSIC_YTMUSIC_BASE", srv.URL)
	store, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	secrets := &coreSecrets{vals: map[string]string{}}
	m := library.NewManager(store, source.Registry{Kind: Factory}, source.Env{Secrets: secrets, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	lib, err := m.Add(t.Context(), Kind, "Music", map[string]any{"url": accountURL, "username": "Test Account"},
		map[string]string{source.SecretCookies: "SID=s; SAPISID=abc"})
	require.NoError(t, err)

	srv.mu.Lock()
	srv.account = []byte(coreSignedOut)
	srv.mu.Unlock()
	info, err := m.Retry(t.Context(), lib.ID)
	require.NoError(t, err)

	assert.False(t, info.Available)
	assert.Equal(t, library.CodeSignInExpired, info.ErrorCode)
	assert.Equal(t, "Test Account", info.Config["username"])
}
