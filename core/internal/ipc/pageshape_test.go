package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

type shapeSource struct {
	plainSource
	page string
	err  error
}

func (s *shapeSource) PageShape(_ context.Context, page string) (string, error) {
	s.page = page
	return "shape of " + page, s.err
}

func newShapeRig(t testing.TB) (*Registry, *shapeSource) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	shaper := &shapeSource{plainSource: plainSource{lib: source.Library{ID: "s", Name: "S"}}}
	plain := &plainSource{lib: source.Library{ID: "p", Name: "P"}}
	byID := map[string]source.Source{"s": shaper, "p": plain}
	for id := range byID {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: "k", Name: id, Enabled: true}))
	}
	libs := library.NewManager(store, source.Registry{"k": func(lib source.Library, _ source.Env) (source.Source, error) { return byID[lib.ID], nil }}, source.Env{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	r := NewRegistry()
	RegisterDev(r, &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx})
	return r, shaper
}

func TestPageShape(t *testing.T) {
	s := testenv.NewSteps(t)
	r, shaper := newShapeRig(t)

	s.Step("the library is asked and the reply is its report")
	got := call(s, r, "dev.pageShape", map[string]any{"library": "s", "page": "mixes"})
	require.Empty(s, got.Error, got.raw)
	var out struct{ Report string }
	require.NoError(s, json.Unmarshal(got.Result, &out))
	assert.Equal(s, "shape of mixes", out.Report)
	assert.Equal(s, "mixes", shaper.page)

	s.Step("what it cannot answer is refused with the reason")
	shaper.err = errors.New("unknown page")
	for name, tc := range map[string]struct {
		params map[string]any
		want   string
	}{
		"no library":        {map[string]any{"page": "songs"}, "library is required"},
		"no page":           {map[string]any{"library": "s"}, "page is required"},
		"unsupported kind":  {map[string]any{"library": "p", "page": "songs"}, "does not support"},
		"the source failed": {map[string]any{"library": "s", "page": "x"}, "unknown page"},
	} {
		got := call(s, r, "dev.pageShape", tc.params)
		assert.Contains(s, got.Error, tc.want, "%s: %s", name, got.raw)
	}
}
