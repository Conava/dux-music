package lyrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// dux-go doesn't say where it keeps an answer, so the kept lyrics rest on the
// same naming: a lookup must find what is written there.
func TestCacheEntriesAreNamedAsDuxGoNamesThem(t *testing.T) {
	dir := t.TempDir()
	client := duxlyrics.New(duxlyrics.Options{CacheDir: dir})
	for _, id := range []duxlyrics.Provider{duxlyrics.LRCLIB, duxlyrics.BetterLyrics} {
		req := duxlyrics.Request{Artist: " The  Band", Title: "A Song ", Album: "Rec", Duration: 200600 * time.Millisecond,
			Providers: []duxlyrics.Provider{id}, CacheOnly: true}
		path := filepath.Join(dir, cacheEntry(id, req))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		data, err := json.Marshal(map[string]any{"v": 7, "fetched": time.Now().Unix(), "source": id, "plain": "words"})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0o600))

		res, err := client.Lookup(context.Background(), req)
		require.NoError(t, err)
		assert.True(t, res.Found && res.Cached, "%s: dux-go looks elsewhere", id)
	}
}

// Keeping a track keeps its own cache entries, those from an earlier play
// too, and nothing another lookup wrote meanwhile.
func TestKeepingATrackKeepsItsOwnEntries(t *testing.T) {
	s := quietService(t, t.TempDir(), func(string, any) {}, nil)
	s.cfg.HasSubscriber = func(string) bool { return false }
	track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
	s.Stored(context.Background(), track)
	other := filepath.Join(s.cacheDir(), "zz", "zz-another.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0o755))
	require.NoError(t, os.WriteFile(other, []byte("{}"), 0o600))
	kept := func() []string {
		got, err := filepath.Glob(filepath.Join(s.keptDir(), "*", "*", "*.json"))
		require.NoError(t, err)
		return got
	}
	require.Len(t, kept(), 1, "the server's answer")
	require.NoError(t, os.RemoveAll(s.keptDir()))

	s.Stored(context.Background(), track)

	assert.Len(t, kept(), 1, "answered from the cache this time")
}
