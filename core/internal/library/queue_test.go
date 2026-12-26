package library

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnlyALibraryThatSyncsItsQueueOffersAStore(t *testing.T) {
	s := newReached(t, "navidrome", false)
	m, _ := subsonicManager(t, s.URL)
	info := only(t, m)
	require.NotNil(t, info.SyncQueue)
	assert.True(t, *info.SyncQueue, "on unless turned off")
	stores := m.QueueStores()
	require.Len(t, stores, 1)
	assert.Equal(t, "srv", stores[0].ID)
	assert.Equal(t, "Server", stores[0].Name)

	off := false
	_, err := m.SetOptions(t.Context(), "srv", Options{SyncQueue: &off})
	require.NoError(t, err)
	assert.False(t, *only(t, m).SyncQueue)
	assert.Empty(t, m.QueueStores())

	require.NoError(t, m.SetEnabled(t.Context(), "srv", false))
	on := true
	_, err = m.SetOptions(t.Context(), "srv", Options{SyncQueue: &on})
	require.Error(t, err, "a disabled library has no source")
	assert.Empty(t, m.QueueStores())
}
