package ipc

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// shelf is a server that has dropped the track "gone" and counts its lookups.
type shelf struct {
	lib   source.Library
	mu    sync.Mutex
	asked []string
}

func (s *shelf) Library() source.Library { return s.lib }
func (s *shelf) Track(_ context.Context, id string) (source.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id)
	if id == "gone" {
		return source.Track{}, source.ErrNotFound
	}
	return source.Track{Library: s.lib.ID, ID: id}, nil
}
func (s *shelf) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *shelf) Close() error                                      { return nil }

// A deleted track in a batch is left out without asking for the others again.
func TestADeletedTrackCostsNoSecondLookups(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	server := &shelf{lib: source.Library{ID: "srv"}}
	libs := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return server, nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))

	refs := []source.Ref{{Library: "srv", ID: "a"}, {Library: "srv", ID: "gone"}, {Library: "srv", ID: "b"}}
	tracks, skipped := resolveEach(ctx, Deps{Libraries: libs}, refs)

	var ids []string
	for _, tr := range tracks {
		ids = append(ids, tr.ID)
	}
	assert.Equal(t, []string{"a", "b"}, ids)
	assert.Equal(t, 1, skipped)
	assert.ElementsMatch(t, []string{"a", "gone", "b"}, server.asked)
}
