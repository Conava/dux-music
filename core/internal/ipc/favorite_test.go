package ipc

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// A heart set from inside the daemon reaches the server and is announced
// like marks.setFavorite.
func TestSetFavoriteSendsAndAnnounces(t *testing.T) {
	deps, server := likeDeps(t)
	events := make(chan map[string]any, 1)
	deps.Bus.On(deps.Ctx, func(_ string, data any) { events <- data.(map[string]any) }, TopicMarks)
	var reactions atomic.Int32
	deps.Bus.On(deps.Ctx, func(string, any) { reactions.Add(1) }, TopicReaction)

	require.NoError(t, SetFavorite(deps.Ctx, deps, "srv", source.ItemArtist, "a1"))
	assert.Equal(t, []string{"artist:a1:true"}, server.likes())
	select {
	case e := <-events:
		assert.Equal(t, map[string]any{"library": "srv", "kind": "artist", "id": "a1", "favorite": true}, e)
	case <-time.After(testenv.Wait):
		t.Fatal("no marks event")
	}
	assert.Never(t, func() bool { return reactions.Load() > 0 }, 50*time.Millisecond, time.Millisecond, "not the user's own heart")
	assert.Error(t, SetFavorite(deps.Ctx, deps, "gone", source.ItemArtist, "a1"))
}
