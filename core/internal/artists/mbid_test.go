package artists

import (
	"context"
	"net/http/httptest"
	"testing"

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

	for name, want := range map[string]string{"Known": "mb-known", "Unknown": ""} {
		got, err := s.MusicBrainzID(ctx, name)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}
	web.setDown(true)
	_, err := s.MusicBrainzID(ctx, "Known")
	assert.Error(t, err)
}
