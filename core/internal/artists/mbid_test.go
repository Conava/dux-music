package artists

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An id is taken only for a sure match, and a busy MusicBrainz is an error
// rather than "no such artist".
func TestMusicBrainzIDByName(t *testing.T) {
	web := &fakeWeb{hits: map[string]int{}}
	srv := httptest.NewServer(web)
	defer srv.Close()
	s := New(Config{CacheDir: t.TempDir()})
	s.online.ep.MusicBrainz, s.online.mbGap = srv.URL, 0
	ctx := context.Background()
	always := func() bool { return true }

	for name, want := range map[string]string{"Known": "mb-known", "Unknown": ""} {
		got, err := s.MusicBrainzID(ctx, name, always)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}
	web.setDown(true)
	_, err := s.MusicBrainzID(ctx, "Known", always)
	assert.Error(t, err)
}

// The switch is asked after the wait for MusicBrainz' rate limit, so a name
// queued before it went off isn't sent.
func TestANameNoLongerAllowedIsNotSent(t *testing.T) {
	web := &fakeWeb{hits: map[string]int{}}
	srv := httptest.NewServer(web)
	defer srv.Close()
	s := New(Config{CacheDir: t.TempDir()})
	s.online.ep.MusicBrainz = srv.URL
	s.online.mbNext = s.online.now().Add(200 * time.Millisecond)
	var off atomic.Bool
	time.AfterFunc(20*time.Millisecond, func() { off.Store(true) })

	got, err := s.MusicBrainzID(context.Background(), "Known", func() bool { return !off.Load() })
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, web.hits)
}

// Several artists are asked about at once. Of namesakes the one most people
// tagged counts, and a name is matched however it is spelled.
func TestGenresOfSeveralArtists(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		_, _ = w.Write([]byte(`{"artists": [
			{"name": "Sefa", "tags": [{"name": "folk", "count": 1}]},
			{"name": "Måneskin", "tags": [{"name": "italian", "count": 2}, {"name": "rock", "count": 9}, {"name": "disputed", "count": 0}]},
			{"name": "Sefa", "tags": [{"name": "frenchcore", "count": 3}]},
			{"name": "Someone Else", "tags": [{"name": "jazz", "count": 50}]}]}`))
	}))
	defer srv.Close()
	s := New(Config{CacheDir: t.TempDir()})
	s.online.ep.MusicBrainz, s.online.mbGap = srv.URL, 0

	got, err := s.Genres(t.Context(), []string{"Maneskin", `Se"fa`, "Nobody"}, func() bool { return true })
	require.NoError(t, err)
	assert.Equal(t, `artist:("Maneskin" OR "Sefa" OR "Nobody")`, query)
	assert.Equal(t, map[string][]string{"Maneskin": {"rock", "italian"}}, got)

	query = ""
	got, err = s.Genres(t.Context(), []string{"Sefa"}, func() bool { return false })
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, query, "nothing is sent")
	got, err = s.Genres(t.Context(), []string{"Sefa"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"frenchcore"}, got["Sefa"])
}
