package library

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func syncOff(t *testing.T, m *Manager, id string) {
	t.Helper()
	_, err := m.SetOptions(t.Context(), id, Options{SyncFavorites: boolPtr(false)})
	require.NoError(t, err)
}

// bareSnapshot is an offline copy that doesn't name its library.
type bareSnapshot struct{ fakeOffline }

func (o bareSnapshot) Snapshot(ctx context.Context, ref source.Ref) (source.Track, bool) {
	t, ok := o.fakeOffline.Snapshot(ctx, ref)
	t.Library = ""
	return t, ok
}
