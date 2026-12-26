package ipc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// sharingSource is a server whose playlists can be shared.
type sharingSource struct {
	heldSource
	visibility string
	unlist     bool
	withdrawn  int
}

func (s *sharingSource) PlaylistVisibility(context.Context, string) (string, error) {
	return s.visibility, nil
}

func (s *sharingSource) SetPlaylistVisibility(_ context.Context, _, v string) error {
	s.visibility = v
	return nil
}

func (s *sharingSource) CreatePlaylistInvite(_ context.Context, _ string, unlist bool) (string, error) {
	s.unlist = unlist
	if s.visibility == source.VisibilityPrivate && !unlist {
		return "", source.CodeError{Code: "playlistPrivate", Message: "the playlist is private"}
	}
	return "https://music.youtube.com/invite", nil
}

func (s *sharingSource) WithdrawPlaylistInvite(context.Context, string) error {
	s.withdrawn++
	return nil
}

func newSharingRig(t *testing.T, src source.Source) *Registry {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "shared", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"shared": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterLibraries(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})
	return r
}

func TestSharingAServerPlaylist(t *testing.T) {
	src := &sharingSource{visibility: source.VisibilityPrivate}
	src.lib = source.Library{ID: "p", Name: "P"}
	r := newSharingRig(t, src)
	ask := func(method string, extra map[string]any) (map[string]any, string, string) {
		params := map[string]any{"library": "p", "id": "PL1"}
		for k, v := range extra {
			params[k] = v
		}
		got := call(t, r, method, params)
		var result map[string]any
		if got.Error == "" {
			require.NoError(t, json.Unmarshal(got.Result, &result))
		}
		return result, got.Code, got.Error
	}

	res, _, msg := ask("playlists.sharing", nil)
	require.Empty(t, msg)
	assert.Equal(t, map[string]any{"visibility": "private"}, res)

	res, code, _ := ask("playlists.createInvite", nil)
	assert.Equal(t, "playlistPrivate", code)
	assert.Nil(t, res)

	res, _, msg = ask("playlists.createInvite", map[string]any{"unlist": true})
	require.Empty(t, msg)
	assert.True(t, src.unlist)
	assert.Equal(t, map[string]any{"link": "https://music.youtube.com/invite"}, res)

	_, _, msg = ask("playlists.setVisibility", map[string]any{"visibility": "public"})
	require.Empty(t, msg)
	assert.Equal(t, "public", src.visibility)

	_, _, msg = ask("playlists.withdrawInvite", nil)
	require.Empty(t, msg)
	assert.Equal(t, 1, src.withdrawn)
}

func TestSharingWhereAServerCannot(t *testing.T) {
	src := &heldSource{}
	src.lib = source.Library{ID: "p", Name: "P"}
	r := newSharingRig(t, src)
	for _, method := range []string{"playlists.sharing", "playlists.setVisibility", "playlists.createInvite", "playlists.withdrawInvite"} {
		got := call(t, r, method, map[string]any{"library": "p", "id": "PL1", "visibility": "public"})
		assert.Contains(t, got.Error, "playlist", method)
		assert.NotEmpty(t, got.Error, method)
	}
}
