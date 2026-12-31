package ipc

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type remoteCopies struct{ plainSource }

func (remoteCopies) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }

func TestSongInSeveralLibraries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	for _, id := range []string{"a", "b"} {
		lib := source.Library{ID: id, Kind: "remote", Name: id, Enabled: true}
		require.NoError(t, store.AddLibrary(ctx, lib))
		require.NoError(t, store.AddServerTrack(ctx, id, source.Track{ID: "1", Title: "Tideline", Artist: "Velvet Harbour",
			Duration: 214, Format: "FLAC", Bitrate: map[string]int{"a": 900, "b": 1000}[id]}))
	}
	libs := library.NewManager(store, source.Registry{"remote": func(l source.Library, _ source.Env) (source.Source, error) {
		return &remoteCopies{plainSource{l}}, nil
	}}, source.Env{Meter: loudness.Find(false)})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	require.Eventually(t, func() bool { _, err := libs.Get("b"); _, err2 := libs.Get("a"); return err == nil && err2 == nil }, testenv.Wait, 10*time.Millisecond)
	dir := t.TempDir()
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), Resolver: libs})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	deps := &Deps{Bus: NewBus(), Settings: prefs, Libraries: libs, Player: pl, Ctx: ctx}
	r := NewRegistry()
	RegisterSettings(r, deps)
	RegisterCopies(r, deps)

	// plays is the library tracks.copies marks for the song of library a.
	plays := func() string {
		got := call(t, r, "tracks.copies", map[string]any{"library": "a", "id": "1"})
		require.Empty(t, got.Error)
		var out struct{ Copies []copyInfo }
		require.NoError(t, json.Unmarshal(got.Result, &out))
		require.Len(t, out.Copies, 2)
		for _, c := range out.Copies {
			if c.Plays {
				return c.Library
			}
		}
		return ""
	}
	assert.Equal(t, "b", plays(), "the higher bitrate")
	require.Empty(t, call(t, r, "tracks.pickCopy", map[string]any{"library": "a", "id": "1", "from": "a"}).Error)
	assert.Equal(t, "a", plays(), "the choice")
	require.Empty(t, call(t, r, "settings.set", map[string]any{"preferredLibrary": "b"}).Error)
	assert.Equal(t, "b", plays(), "a changed preference forgets the choice")
	assert.NotEmpty(t, call(t, r, "tracks.pickCopy", map[string]any{"library": "a", "id": "1", "from": "gone"}).Error)
	assert.NotEmpty(t, call(t, r, "settings.set", map[string]any{"preferredLibrary": 1}).Error)
}
