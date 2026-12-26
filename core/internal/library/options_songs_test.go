package library

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

type songSource struct {
	plainSource
	on *[]bool
}

func (s songSource) SetPreferSongs(on bool) { *s.on = append(*s.on, on) }

func TestPreferringSongsIsOnUntilTheLibraryTurnsItOff(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "songs", Name: "YT", Enabled: true, Config: map[string]any{}}))
	var told []bool
	registry := source.Registry{"songs": func(l source.Library, _ source.Env) (source.Source, error) {
		return songSource{plainSource{l}, &told}, nil
	}}
	open := func() (*Manager, *bool) {
		m := NewManager(store, registry, source.Env{Secrets: noSecrets{}})
		t.Cleanup(m.Close)
		require.NoError(t, m.Load(ctx))
		m.awaitAll(ctx)
		infos, err := m.List(ctx)
		require.NoError(t, err)
		return m, infos[len(infos)-1].PreferSongs
	}

	m, on := open()
	assert.Equal(t, boolPtr(true), on)
	_, err = m.Update(ctx, "yt", "", map[string]any{source.ConfigPreferSongs: false}, nil)
	require.Error(t, err, "it is an option of the running source, not an edit")
	_, err = m.SetOptions(ctx, "yt", Options{PreferSongs: boolPtr(false)})
	require.NoError(t, err)
	assert.Equal(t, []bool{true, false}, told)

	_, on = open()
	assert.Equal(t, boolPtr(false), on, "it survives a restart")
	assert.Equal(t, []bool{true, false, false}, told)
}
