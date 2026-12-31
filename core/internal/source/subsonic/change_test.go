package subsonic

import (
	"net/http"
	"path"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

type marked struct {
	base http.RoundTripper
	seen map[string]bool
}

func (m marked) RoundTrip(r *http.Request) (*http.Response, error) {
	m.seen[path.Base(r.URL.Path)] = source.IsChange(r.Context())
	return m.base.RoundTrip(r)
}

// Subsonic writes with GET, so the connection is told which calls change
// something.
func TestCallsThatChangeSomethingAreMarked(t *testing.T) {
	f := newFake(t, "demo", map[string]string{"ping": ok(""), "getOpenSubsonicExtensions": extensions("songLyrics"), "scrobble": ok(""),
		"star": ok(""), "unstar": ok(""), "setRating": ok(""), "savePlayQueue": ok(""), "deletePlaylist": ok(""), "createPlaylist": ok(""),
		"updatePlaylist": ok(""), "getPlaylists": ok(`,"playlists":{}`)})
	s := newSource(t, f, "demo")
	seen := marked{f.Client().Transport, map[string]bool{}}
	s.client.http = &http.Client{Transport: seen}
	ctx := t.Context()
	require.NoError(t, s.Scrobble(ctx, "a", time.Now()))
	require.NoError(t, s.SetFavorite(ctx, "track", "a", true))
	require.NoError(t, s.SetFavorite(ctx, "track", "a", false))
	require.NoError(t, s.SetRating(ctx, "track", "a", 3))
	require.NoError(t, s.SaveQueue(ctx, []string{"a"}, 0, 0))
	require.NoError(t, s.DeletePlaylist(ctx, "p"))
	_, _ = s.CreatePlaylist(ctx, "n", []string{"a"})
	require.NoError(t, s.client.UpdatePlaylist(ctx, "p", nil, []string{"a"}, nil))
	_, err := s.Playlists(ctx)
	require.NoError(t, err)
	for _, method := range []string{"scrobble", "star", "unstar", "setRating", "savePlayQueue", "deletePlaylist", "createPlaylist", "updatePlaylist"} {
		assert.True(t, seen.seen[method], method)
	}
	assert.False(t, seen.seen["getPlaylists"])
}
