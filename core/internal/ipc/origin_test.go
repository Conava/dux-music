package ipc

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestTheOriginNamesItsShelf(t *testing.T) {
	for _, tc := range []struct {
		name, shelf string
		refused     bool
	}{
		{name: "none", shelf: ""},
		{name: "a home shelf", shelf: "recentlyAdded"},
		{name: "a service's shelf", shelf: "new-from-artists"},
		{name: "as long as it may be", shelf: strings.Repeat("a", 64)},
		{name: "too long", shelf: strings.Repeat("a", 65), refused: true},
		{name: "a title", shelf: "Recently added", refused: true},
		{name: "a path", shelf: "../x", refused: true},
		{name: "a control character", shelf: "a\nb", refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := map[string]any{"origin": map[string]any{"kind": "tracks", "shelf": tc.shelf}}
			o, _, err := originParam(p)
			shelf, serr := OriginShelf(p)
			if tc.refused {
				assert.Error(t, err)
				assert.Error(t, serr)
				return
			}
			require.NoError(t, err)
			require.NoError(t, serr)
			assert.Equal(t, player.Origin{Kind: "tracks", Shelf: tc.shelf}, o)
			assert.Equal(t, tc.shelf, shelf)
		})
	}
}

// A shuffle the daemon does keeps its own origin and takes the shelf.
func TestShuffleFromKeepsTheShelf(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock")})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, pl.SetRemote(ctx, silent{}, false))
	sh := library.Shuffle{Tracks: []source.Track{{Library: "l", ID: "a"}}, Origin: player.Origin{Kind: "favorites", Name: "Favorites"}}

	require.NoError(t, startShuffle(ctx, pl, sh, map[string]any{"origin": map[string]any{"kind": "tracks", "shelf": "speedDial"}}))
	q, err := pl.Queue(ctx)
	require.NoError(t, err)
	assert.Equal(t, player.Origin{Kind: "favorites", Name: "Favorites", Shelf: "speedDial"}, q.Origin)

	assert.Error(t, startShuffle(ctx, pl, sh, map[string]any{"origin": map[string]any{"kind": "tracks", "shelf": "no good"}}))
}

func (s *editedSource) Playlists(context.Context) ([]source.Playlist, error) { return s.lists, s.fail }

func (s *editedSource) Playlist(context.Context, string) (source.Playlist, error) {
	s.reads++
	return source.Playlist{Tracks: []source.Track{{Library: "p", ID: "x"}, {Library: "p", ID: "y"}, {Library: "p", ID: "z"}}}, nil
}

func TestEditsOfAServerPlaylistByHandAreReactions(t *testing.T) {
	refs := func(ids ...string) []source.Ref {
		var out []source.Ref
		for _, id := range ids {
			out = append(out, source.Ref{Library: "p", ID: id})
		}
		return out
	}
	added := func(ids ...string) PlaylistChange { return PlaylistChange{Added: true, Tracks: refs(ids...)} }
	removed := func(ids ...string) PlaylistChange { return PlaylistChange{Tracks: refs(ids...)} }
	for _, tc := range []struct {
		name, method string
		params       map[string]any
		fail         error
		want         []PlaylistChange
		reads        int
	}{
		{name: "tracks added", method: "playlists.update", params: map[string]any{"add": []any{"a", "b"}}, want: []PlaylistChange{added("a", "b")}, reads: 1},
		{name: "a new playlist with tracks", method: "playlists.create", params: map[string]any{"name": "n", "tracks": []any{"a"}}, want: []PlaylistChange{added("a")}},
		{name: "removed rows the window named", method: "playlists.update", params: map[string]any{"remove": []any{0.0, 2.0}, "expect": []any{"0:a", "2:c"}}, want: []PlaylistChange{removed("a", "c")}},
		{name: "removed rows without names are read first", method: "playlists.update", params: map[string]any{"remove": []any{1.0, 9.0}}, want: []PlaylistChange{removed("y")}, reads: 1},
		{name: "the queue saved as a playlist", method: "playlists.create", params: map[string]any{"name": "n", "tracks": []any{"a"}, "reason": "queue"}},
		{name: "the queue added to a playlist", method: "playlists.update", params: map[string]any{"add": []any{"a"}, "reason": "queue"}, reads: 1},
		{name: "a removal taken back", method: "playlists.update", params: map[string]any{"add": []any{"a"}, "reason": "undo"}, want: []PlaylistChange{{Added: true, Undo: true, Tracks: refs("a")}}},
		{name: "a rename", method: "playlists.update", params: map[string]any{"name": "n"}},
		{name: "a move", method: "playlists.move", params: map[string]any{"from": 0.0, "to": 1.0}},
		{name: "a failed edit", method: "playlists.update", params: map[string]any{"add": []any{"a"}}, fail: source.ErrPlaylistChanged, reads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, src, _, bus := newEditRigBus(t)
			src.fail = tc.fail
			var got []PlaylistChange
			drain := bus.Keep(func(_ string, data any) {
				c := data.(PlaylistChange)
				assert.NotZero(t, c.Told)
				c.Told = time.Time{}
				got = append(got, c)
			}, TopicReaction)
			tc.params["library"], tc.params["id"] = "p", "PL1"
			call(t, r, tc.method, tc.params)
			drain()
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.reads, src.reads)
		})
	}
}
