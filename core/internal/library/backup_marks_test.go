package library

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A backup keeps what tells a follow that an earlier version cleared from an
// unfollow made in the app.
func TestABackupKeepsClearedFollowsApartFromUnfollows(t *testing.T) {
	ctx := t.Context()
	on, off := true, false
	store := serverStore(t)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "cleared", &on, nil))
	_, err := store.ClearFavorites(ctx, "srv", false)
	require.NoError(t, err)
	require.NoError(t, store.SetMark(ctx, "srv", source.ItemArtist, "unfollowed", &off, nil))
	marks, err := store.Marks(ctx)
	require.NoError(t, err)
	data, err := json.Marshal(marks)
	require.NoError(t, err)
	var read []Mark
	require.NoError(t, json.Unmarshal(data, &read))

	restored := serverStore(t)
	require.NoError(t, restored.RestoreMarks(ctx, read, true))
	_, unfollowed, err := restored.LocalFollows(ctx, "srv")
	require.NoError(t, err)
	assert.Equal(t, []string{"unfollowed"}, unfollowed)
}
