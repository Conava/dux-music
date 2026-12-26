package playlists

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/local"
)

// knownSource knows every track asked for.
type knownSource struct{ *linkSource }

func (s knownSource) Track(_ context.Context, id string) (source.Track, error) {
	return source.Track{Library: s.lib.ID, ID: id, Title: id}, nil
}

// knownRig is a service with the library "a" of knownSource.
func knownRig(t *testing.T) (*Service, context.Context) {
	ctx := context.Background()
	svc, _ := linkRig(t)
	lib := source.Library{ID: "a", Kind: "known", Name: "A", Enabled: true}
	require.NoError(t, svc.Libraries.Store().AddLibrary(ctx, lib))
	svc.Libraries = library.NewManager(svc.Libraries.Store(), source.Registry{"known": func(l source.Library, _ source.Env) (source.Source, error) {
		return knownSource{&linkSource{lib: l}}, nil
	}}, source.Env{}, local.Files{})
	t.Cleanup(svc.Libraries.Close)
	require.NoError(t, svc.Libraries.Load(ctx))
	return svc, ctx
}

func TestOnlyEditsByHandAreReactions(t *testing.T) {
	ctx := context.Background()
	refs := func(ids ...string) []source.Ref {
		var out []source.Ref
		for _, id := range ids {
			out = append(out, source.Ref{Library: "a", ID: id})
		}
		return out
	}
	svc, _ := knownRig(t)
	var got []ipc.PlaylistChange
	svc.Publish = func(topic string, data any) {
		if topic != ipc.TopicReaction {
			return
		}
		c := data.(ipc.PlaylistChange)
		assert.NotZero(t, c.Told)
		c.Told = time.Time{}
		got = append(got, c)
	}
	told := func(want ...ipc.PlaylistChange) {
		t.Helper()
		assert.Equal(t, want, got)
		got = nil
	}

	p, err := svc.Create(ctx, "new", refs("x", "y"), "")
	require.NoError(t, err)
	told(ipc.PlaylistChange{Added: true, Tracks: refs("x", "y")})
	require.NoError(t, svc.Add(ctx, p.ID, refs("z"), 0, "", ""))
	told(ipc.PlaylistChange{Added: true, Tracks: refs("z")})
	require.NoError(t, svc.Remove(ctx, p.ID, []int{0, 2}))
	told(ipc.PlaylistChange{Tracks: refs("z", "y")})

	require.Error(t, svc.Remove(ctx, p.ID, []int{5}))
	_, err = svc.Create(ctx, "empty", nil, "")
	require.NoError(t, err)
	_, err = svc.Duplicate(ctx, "", p.ID, "copy")
	require.NoError(t, err)
	require.NoError(t, svc.Move(ctx, p.ID, 0, 0))
	_, err = svc.Import(ctx, write(t, "Road.csv", "Title,Artist,Album,URL\nT,A,,"+watch+"x\n"), "")
	require.NoError(t, err)
	svc.Wait()
	require.NoError(t, svc.Delete(ctx, p.ID))
	told()
}

// The queue saved through the window and a removal taken back are no adds by
// hand.
func TestTheWindowSaysWhatIsNoEditByHand(t *testing.T) {
	ctx := context.Background()
	svc, _ := knownRig(t)
	var got []string
	svc.Publish = func(topic string, data any) {
		if c, ok := data.(ipc.PlaylistChange); ok {
			got = append(got, fmt.Sprintf("added=%t undo=%t %d", c.Added, c.Undo, len(c.Tracks)))
		}
	}
	call := func(method string, params map[string]any) {
		t.Helper()
		server, client := net.Pipe()
		defer server.Close()
		defer client.Close()
		go handle(ctx, duxipc.NewConnWriter(server), ipc.Request{ID: 1, Method: method, Params: params}, svc)
		var reply struct {
			Error string `json:"error"`
		}
		require.NoError(t, json.NewDecoder(client).Decode(&reply))
		require.Empty(t, reply.Error)
	}
	track := []any{map[string]any{"library": "a", "id": "x"}}
	call("localPlaylists.create", map[string]any{"name": "saved", "tracks": track, "reason": "queue"})
	all, err := svc.Store.List(ctx)
	require.NoError(t, err)
	id := all[0].ID
	// the queue saved into a playlist that has the track: the person chose to add it
	call("localPlaylists.add", map[string]any{"id": id, "tracks": track, "reason": "queue", "duplicates": "add"})
	assert.Empty(t, got)
	call("localPlaylists.remove", map[string]any{"id": id, "positions": []any{0.0}})
	call("localPlaylists.add", map[string]any{"id": id, "tracks": track, "reason": "undo"})
	assert.Equal(t, []string{"added=false undo=false 1", "added=true undo=true 1"}, got)
}

// An add from another client between a removal and its record must neither
// crash nor record another track.
func TestRemovingRecordsWhatItRemovedWhileOthersAdd(t *testing.T) {
	ctx := context.Background()
	svc, _ := knownRig(t)
	var mu sync.Mutex
	var removed []source.Ref
	svc.Publish = func(topic string, data any) {
		if c, ok := data.(ipc.PlaylistChange); ok && !c.Added {
			mu.Lock()
			defer mu.Unlock()
			removed = append(removed, c.Tracks...)
		}
	}
	for range 300 {
		p, err := svc.Create(ctx, "p", []source.Ref{{Library: "a", ID: "x"}}, "")
		require.NoError(t, err)
		removed = nil
		var wg sync.WaitGroup
		var rerr error
		wg.Go(func() {
			require.NoError(t, svc.Store.Add(ctx, p.ID, []source.Track{{Library: "a", ID: "y", Title: "y"}}, -1))
		})
		wg.Go(func() { rerr = svc.Remove(ctx, p.ID, []int{1}) })
		wg.Wait()
		if rerr == nil {
			require.Equal(t, []source.Ref{{Library: "a", ID: "y"}}, removed)
		}
		require.NoError(t, svc.Delete(ctx, p.ID))
	}
}
