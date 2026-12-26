package ipc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// heldSource is a server playlist that holds the tracks in has.
type heldSource struct {
	editedSource
	has     []string
	unread  error
	updates int
}

func (s *heldSource) Playlists(context.Context) ([]source.Playlist, error) { return nil, nil }

func (s *heldSource) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.reads++
	p := source.Playlist{Library: "p", ID: id}
	for _, t := range s.has {
		p.Tracks = append(p.Tracks, source.Track{Library: "p", ID: t})
	}
	return p, s.unread
}

func (s *heldSource) UpdatePlaylist(ctx context.Context, id string, edit source.PlaylistEdit) error {
	s.updates++
	return s.editedSource.UpdatePlaylist(ctx, id, edit)
}

func newHeldRig(t *testing.T) (*Registry, *heldSource) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	src := &heldSource{has: []string{"a", "b"}}
	src.lib = source.Library{ID: "p", Name: "P"}
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "held", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"held": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterLibraries(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})
	return r, src
}

func TestAddingWhatAServerPlaylistHas(t *testing.T) {
	const two = "2 of 3 tracks are already in the playlist"
	for name, tc := range map[string]struct {
		params    map[string]any
		sent      []string
		reads     int
		code, say string
	}{
		"refused, nothing sent": {params: map[string]any{"add": []any{"a", "c", "b"}}, reads: 1, code: "duplicates", say: two},
		"one song":              {params: map[string]any{"add": []any{"a"}}, reads: 1, code: "duplicates", say: "the track is already in the playlist"},
		"nothing doubled":       {params: map[string]any{"add": []any{"c", "d"}}, sent: []string{"c", "d"}, reads: 1},
		"add anyway, unread":    {params: map[string]any{"add": []any{"a", "c"}, "duplicates": "add"}, sent: []string{"a", "c"}},
		"skip them":             {params: map[string]any{"add": []any{"a", "c", "b"}, "duplicates": "skip"}, sent: []string{"c"}, reads: 1},
		"skip all of them":      {params: map[string]any{"add": []any{"a", "b"}, "duplicates": "skip"}, reads: 1},
		"a removal taken back":  {params: map[string]any{"add": []any{"a"}, "reason": "undo"}, sent: []string{"a"}},
		"removed in this edit":  {params: map[string]any{"add": []any{"a"}, "remove": []any{0.0}, "expect": []any{"0:a"}}, sent: []string{"a"}, reads: 1},
		"unknown choice":        {params: map[string]any{"add": []any{"c"}, "duplicates": "yes"}, say: `duplicates must be "add" or "skip"`},
	} {
		t.Run(name, func(t *testing.T) {
			r, src := newHeldRig(t)
			tc.params["library"], tc.params["id"] = "p", "PL1"
			got := call(t, r, "playlists.update", tc.params)
			assert.Equal(t, tc.code, got.Code)
			assert.Contains(t, got.Error, tc.say)
			assert.Equal(t, tc.say == "", got.Error == "", got.Error)
			assert.Equal(t, tc.sent, src.edit.Add)
			assert.Equal(t, tc.reads, src.reads, "reads")
			if tc.sent == nil {
				assert.Zero(t, src.updates, "nothing reached the server")
			}
		})
	}
}

func TestAnAddThatCannotBeCheckedSendsNothing(t *testing.T) {
	r, src := newHeldRig(t)
	src.unread = errors.New("no answer")
	got := call(t, r, "playlists.update", map[string]any{"library": "p", "id": "PL1", "add": []any{"c"}})
	assert.Contains(t, got.Error, "no answer")
	assert.Zero(t, src.updates)
}
