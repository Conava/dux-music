package ipc

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// emptiedLists is a server that finds its music gone as a playlist is asked for.
type emptiedLists struct {
	*syncServer
	gone atomic.Bool
}

func (s *emptiedLists) Playlists(context.Context) ([]source.Playlist, error) {
	s.gone.Store(true)
	return nil, source.ErrNoMusic
}

func (s *emptiedLists) Playlist(context.Context, string) (source.Playlist, error) {
	s.gone.Store(true)
	return source.Playlist{}, source.ErrNoMusic
}

func (s *emptiedLists) Notices() []source.Notice {
	if !s.gone.Load() {
		return nil
	}
	return []source.Notice{{Code: source.NoticeLibraryEmpty, Message: "no music"}}
}

// The page that found it out is not the only one that has to show it.
func TestAPlaylistThatFindsTheMusicGoneSaysSo(t *testing.T) {
	for _, method := range []string{"playlists.list", "playlists.get"} {
		t.Run(method, func(t *testing.T) {
			ctx := context.Background()
			store, err := library.Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
			server := &emptiedLists{syncServer: &syncServer{lib: source.Library{ID: "srv", Name: "Server"}}}
			libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
			t.Cleanup(libs.Close)
			require.NoError(t, libs.Load(ctx))
			_, err = libs.Get("srv")
			require.NoError(t, err)
			var changed atomic.Int32
			libs.SetPublish(func(_ string, data any) {
				if ev, ok := data.(map[string]any); ok && ev["type"] == "changed" {
					changed.Add(1)
				}
			})
			libs.PublishChanges(ctx)
			before := changed.Load()
			deps := Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
			a, b := net.Pipe()
			t.Cleanup(func() { a.Close(); b.Close() })
			done := make(chan struct{})
			go func() {
				defer close(done)
				handlePlaylists(ctx, duxipc.NewConnWriter(a), Request{ID: 1, Method: method, Params: map[string]any{"library": "srv", "id": "p"}}, deps)
			}()
			_, err = b.Read(make([]byte, 1<<16))
			require.NoError(t, err)
			<-done

			assert.Greater(t, changed.Load(), before, "the windows read the libraries again")
		})
	}
}
