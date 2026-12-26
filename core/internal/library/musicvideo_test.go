package library

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// knowsNothing is a source that tells videos from songs and has seen neither.
type knowsNothing struct{ plainSource }

func (knowsNothing) MusicVideo(string) bool { return false }

func TestASyncedRowSaysThatATrackIsAMusicVideo(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "videos", Name: "YT", Enabled: true}))
	m := NewManager(store, source.Registry{"videos": func(l source.Library, _ source.Env) (source.Source, error) { return knowsNothing{plainSource{l}}, nil }},
		source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	require.NoError(t, store.AddServerTrack(ctx, "yt", source.Track{ID: "video", Title: "V", Video: true}))
	require.NoError(t, store.AddServerTrack(ctx, "yt", source.Track{ID: "song", Title: "S"}))

	// a copy from a playlist or the history doesn't carry the kind
	assert.True(t, m.MusicVideo(ctx, source.Track{Library: "yt", ID: "video"}))
	assert.False(t, m.MusicVideo(ctx, source.Track{Library: "yt", ID: "song"}))
	row, err := store.Track(ctx, "yt", "video")
	require.NoError(t, err)
	assert.True(t, row.Video, "listed rows carry it too")
}
