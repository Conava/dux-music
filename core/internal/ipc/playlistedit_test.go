package ipc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// editedSource takes playlist edits and answers them with fail.
type editedSource struct {
	plainSource
	fail  error
	edit  source.PlaylistEdit
	move  [2]int
	reads int
	lists []source.Playlist
}

func (s *editedSource) CreatePlaylist(context.Context, string, []string) (source.Playlist, error) {
	return source.Playlist{}, nil
}

func (s *editedSource) UpdatePlaylist(_ context.Context, _ string, edit source.PlaylistEdit) error {
	s.edit = edit
	return s.fail
}

func (s *editedSource) MovePlaylistTrack(_ context.Context, _ string, from, to int, expect source.PlaylistRows) error {
	s.move, s.edit.Expect = [2]int{from, to}, expect
	return s.fail
}

func newEditRig(t *testing.T) (*Registry, *editedSource, <-chan map[string]string) {
	t.Helper()
	r, src, events, _ := newEditRigBus(t)
	return r, src, events
}

func newEditRigBus(t *testing.T) (*Registry, *editedSource, <-chan map[string]string, *Bus) {
	t.Helper()
	r, src, events, deps := newEditRigDeps(t)
	return r, src, events, deps.Bus
}

func newEditRigDeps(t *testing.T) (*Registry, *editedSource, <-chan map[string]string, *Deps) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	src := &editedSource{}
	src.lib = source.Library{ID: "p", Name: "P"}
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "edited", Name: "P", Enabled: true}))
	libs := library.NewManager(store, source.Registry{"edited": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r := NewRegistry()
	RegisterLibraries(r, deps)
	events := make(chan map[string]string, 8)
	deps.Bus.On(ctx, func(_ string, data any) { events <- data.(map[string]string) }, TopicPlaylists)
	return r, src, events, deps
}

// The rows a client expects reach the source; without them an edit is what it
// was before they existed, and a list that can't be read fails the edit.
func TestPlaylistEditsCarryTheRowsTheClientSaw(t *testing.T) {
	for name, tc := range map[string]struct {
		expect any
		want   source.PlaylistRows
		bad    bool
	}{
		"older client":        {nil, nil, false},
		"window":              {[]any{"4:a", "0:b:c", "9:"}, source.PlaylistRows{4: "a", 0: "b:c", 9: ""}, false},
		"cli, one row":        {"4:a", source.PlaylistRows{4: "a"}, false},
		"no position":         {[]any{"4:a", "a"}, nil, true},
		"negative position":   {"-1:a", nil, true},
		"not text":            {[]any{"4:a", 5.0}, nil, true},
		"not a list":          {map[string]any{"4": "a"}, nil, true},
		"two ids for one row": {[]any{"4:a", "4:b"}, nil, true},
	} {
		for method, params := range map[string]map[string]any{
			"playlists.update": {"remove": []any{4.0}},
			"playlists.move":   {"from": 4.0, "to": 1.0},
		} {
			t.Run(name+" "+method, func(t *testing.T) {
				r, src, _ := newEditRig(t)
				params := map[string]any{"library": "p", "id": "PL1", "remove": params["remove"], "from": params["from"], "to": params["to"]}
				if tc.expect != nil {
					params["expect"] = tc.expect
				}
				got := call(t, r, method, params)
				if tc.bad {
					assert.Contains(t, got.Error, "expect")
					assert.Nil(t, src.edit.RemoveIndexes, "nothing reached the source")
					assert.Zero(t, src.move)
					return
				}
				require.Empty(t, got.Error)
				assert.Equal(t, tc.want, src.edit.Expect)
				if method == "playlists.move" {
					assert.Equal(t, [2]int{4, 1}, src.move)
				} else {
					assert.Equal(t, []int{4}, src.edit.RemoveIndexes)
				}
			})
		}
	}
}

// A failed edit may have changed a part, and a refused one means that what
// the windows show is old: both are announced like one that worked. Only that
// one says how many tracks were removed, for which offline copies may go.
func TestEveryPlaylistEditIsAnnounced(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code string
	}{
		"worked":  {nil, ""},
		"failed":  {errors.New("stopped halfway"), ""},
		"refused": {source.ErrPlaylistChanged, "playlistChanged"},
	} {
		t.Run(name, func(t *testing.T) {
			r, src, events := newEditRig(t)
			src.fail = tc.err
			for _, method := range []string{"playlists.update", "playlists.move"} {
				got := call(t, r, method, map[string]any{"library": "p", "id": "PL1", "remove": []any{0.0}, "from": 0.0, "to": 1.0})
				assert.Equal(t, tc.err != nil, got.Error != "", method)
				assert.Equal(t, tc.code, got.Code, method)
				want := map[string]string{"library": "p", "id": "PL1"}
				if tc.err == nil && method == "playlists.update" {
					want["removed"] = "1"
				}
				select {
				case ev := <-events:
					assert.Equal(t, want, ev)
				case <-time.After(testenv.Wait):
					assert.Fail(t, "not announced", method)
				}
			}
		})
	}
}

// Folders drop what a server no longer lists, so only a list that was read is told.
func TestOnlyAReadPlaylistListIsTold(t *testing.T) {
	r, src, _, deps := newEditRigDeps(t)
	var told []string
	deps.PlaylistsListed = func(_ context.Context, lib string, ids []string) {
		for _, id := range ids {
			told = append(told, lib+":"+id)
		}
	}
	src.lists = []source.Playlist{{ID: "PL1"}, {ID: "PL2"}}

	src.fail = source.ErrNoConnection
	assert.NotEmpty(t, call(t, r, "playlists.list", map[string]any{"library": "p"}).Error)
	assert.Empty(t, told)

	src.fail = nil
	require.Empty(t, call(t, r, "playlists.list", map[string]any{"library": "p"}).Error)
	assert.Equal(t, []string{"p:PL1", "p:PL2"}, told)
}
