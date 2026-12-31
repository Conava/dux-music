package ipc

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// sharedSource has one playlist the account follows.
type sharedSource struct{ plainSource }

func (s *sharedSource) Playlists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{{ID: "PL1", ReadOnly: true}}, nil
}

func (s *sharedSource) Playlist(_ context.Context, id string) (source.Playlist, error) {
	return source.Playlist{ID: id, ReadOnly: true, Tracks: []source.Track{{Library: "p", ID: "x"}}}, nil
}

func TestAServerPlaylistSaysWhenItsTracksCameIn(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	src := &sharedSource{}
	src.lib = source.Library{ID: "p", Name: "P"}
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "shared", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"shared": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterLibraries(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})

	at := func(id string) int64 {
		got := call(t, r, "playlists.get", map[string]any{"library": "p", "id": id})
		require.Empty(t, got.Error)
		data, err := json.Marshal(got.Result)
		require.NoError(t, err)
		var p source.Playlist
		require.NoError(t, json.Unmarshal(data, &p))
		require.Len(t, p.Tracks, 1)
		return p.Tracks[0].PlaylistAddedAt
	}
	require.Empty(t, call(t, r, "playlists.list", map[string]any{"library": "p"}).Error)
	assert.NotZero(t, at("PL1"))
	assert.Zero(t, at("mix"), "only opened, not in the account's list")
}

// keptSource has one own playlist that takes edits.
type keptSource struct {
	plainSource
	mu  sync.Mutex
	ids []string
	// hold, once set, keeps the next read's answer back until it is closed;
	// held says that the read has the list.
	hold, held chan struct{}
}

func (s *keptSource) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.mu.Lock()
	p := source.Playlist{ID: id}
	for _, x := range s.ids {
		p.Tracks = append(p.Tracks, source.Track{Library: "p", ID: x})
	}
	hold, held := s.hold, s.held
	s.hold = nil
	s.mu.Unlock()
	if hold != nil {
		close(held)
		<-hold
	}
	return p, nil
}

func (s *keptSource) Playlists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{{ID: "PL1"}}, nil
}

func (s *keptSource) CreatePlaylist(context.Context, string, []string) (source.Playlist, error) {
	return source.Playlist{}, nil
}

func (s *keptSource) UpdatePlaylist(_ context.Context, _ string, edit source.PlaylistEdit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range edit.RemoveIndexes {
		s.ids = slices.Delete(s.ids, i, i+1)
	}
	s.ids = append(s.ids, edit.Add...)
	return nil
}

func TestUndoingARemovalFromAServerPlaylistKeepsTheDate(t *testing.T) {
	ctx := context.Background()
	path := dbPath(t)
	store, err := library.Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	src := &keptSource{ids: []string{"x", "y"}}
	src.lib = source.Library{ID: "p", Name: "P"}
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "kept", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"kept": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterLibraries(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	at := func() (out []int64) {
		got := call(t, r, "playlists.get", map[string]any{"library": "p", "id": "PL1"})
		require.Empty(t, got.Error)
		data, err := json.Marshal(got.Result)
		require.NoError(t, err)
		var p source.Playlist
		require.NoError(t, json.Unmarshal(data, &p))
		for _, x := range p.Tracks {
			out = append(out, x.PlaylistAddedAt)
		}
		return out
	}
	edit := func(params map[string]any) {
		params["library"], params["id"] = "p", "PL1"
		require.Empty(t, call(t, r, "playlists.update", params).Error)
	}
	at()
	_, err = db.ExecContext(ctx, "UPDATE playlist_added SET seen = 100 WHERE track_id <> ''")
	require.NoError(t, err)
	edit(map[string]any{"remove": []any{1.0}})
	assert.Equal(t, []int64{100}, at())
	edit(map[string]any{"add": []any{"y"}, "reason": "undo"})
	assert.Equal(t, []int64{100, 100}, at())

	// the reload after a removal answers only once the undo is through
	edit(map[string]any{"remove": []any{1.0}})
	hold, held, late := make(chan struct{}), make(chan struct{}), make(chan reply, 1)
	src.mu.Lock()
	src.hold, src.held = hold, held
	src.mu.Unlock()
	go func() { late <- call(t, r, "playlists.get", map[string]any{"library": "p", "id": "PL1"}) }()
	<-held
	edit(map[string]any{"add": []any{"y"}, "reason": "undo"})
	close(hold)
	require.Empty(t, (<-late).Error)
	assert.Equal(t, []int64{100, 100}, at())

	edit(map[string]any{"remove": []any{1.0}})
	at()
	edit(map[string]any{"add": []any{"y"}})
	assert.Greater(t, at()[1], int64(100), "added again by hand")

	_, err = db.ExecContext(ctx, "UPDATE playlist_added SET seen = 100 WHERE track_id <> ''")
	require.NoError(t, err)
	edit(map[string]any{"remove": []any{1.0}})
	edit(map[string]any{"add": []any{"y"}, "reason": "undo"})
	src.mu.Lock()
	src.ids = []string{"x"} // removed elsewhere
	src.mu.Unlock()
	at()
	edit(map[string]any{"add": []any{"y"}})
	assert.Greater(t, at()[1], int64(100), "added by hand after an undo")
}
