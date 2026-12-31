package jellyfin

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestWhatAFailedStreamMeans(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"the file is gone":   {404, "Error processing request.", source.ErrFileMissing},
		"an unknown item":    {404, `{"title":"Not Found","status":404}`, nil},
		"the server crashed": {500, "Error processing request.", nil},
		"a page":             {200, "<html></html>", nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := (&Source{}).StreamReply(context.Background(), "1", c.status, []byte(c.body))
			if c.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, c.want)
		})
	}
}

// A server that counts no songs lost them, unless the app never had any.
func TestAnEmptiedServerIsSaidToBeSo(t *testing.T) {
	for name, stored := range map[string]bool{"songs stored": true, "a new library": false} {
		t.Run(name, func(t *testing.T) {
			count := 0
			s, _ := catalogSource(t, func(url.Values) string {
				return fmt.Sprintf(`{"Items":[],"TotalRecordCount":%d}`, count)
			})
			s.stored = func() bool { return stored }
			stream := func() error {
				return s.StreamReply(context.Background(), "1", 404, []byte("Error processing request."))
			}
			assert.ErrorIs(t, stream(), source.ErrFileMissing, "no word from the index yet")

			_, _, err := s.CatalogChanged(context.Background(), "")

			if !stored {
				assert.NoError(t, err)
				assert.False(t, s.Empty())
				return
			}
			assert.ErrorIs(t, err, source.ErrNoMusic)
			assert.ErrorIs(t, stream(), source.ErrNoMusic)
			count = 3
			_, _, err = s.CatalogChanged(context.Background(), "")
			assert.NoError(t, err)
			assert.False(t, s.Empty())
		})
	}
}
