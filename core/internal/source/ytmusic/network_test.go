package ytmusic

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A muted server still confirms what it is sent, unlike a dead path.
func init() { link.Unsent = testenv.Muted }

// After a change of network the pooled connections are silent. Whatever the
// source asks for next has to come back within seconds all the same.
func TestEveryRequestOutlivesItsConnection(t *testing.T) {
	t.Parallel()
	calls := map[string]func(s *Source, base string, n int) error{
		"browse": func(s *Source, _ string, _ int) error {
			_, err := s.client.Browse(t.Context(), "FEmusic_home", "")
			return err
		},
		"search": func(s *Source, _ string, _ int) error { _, err := s.client.Search(t.Context(), "x", ""); return err },
		"cover": func(s *Source, base string, n int) error {
			_, err := s.Cover(t.Context(), base+"/cover", 100+n)
			return err
		},
		"stream": func(s *Source, _ string, n int) error {
			_, err := s.StreamURL(source.WithUrgency(t.Context(), source.Due), []string{"AAAAAAAAAAA", "BBBBBBBBBBB"}[n])
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *httptest.Server
			srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch path, _, _ := strings.Cut(r.URL.Path, "="); path {
				case "/cover":
					_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
				case "/sw.js_data":
					http.NotFound(w, r)
				case "/youtubei/v1/player":
					_, _ = w.Write([]byte(`{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"itag":251,"mimeType":"audio/webm; codecs=\"opus\"","contentLength":"9","url":"` + srv.URL + `/videoplayback?clen=9"}]}}`))
				default:
					_, _ = w.Write(coreWithLoggedIn(`{"contents":{}}`))
				}
			}))
			conns := &testenv.MuteListener{Listener: srv.Listener}
			srv.Listener = conns
			srv.Start()
			t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
			s := coreSource(t, &coreServer{Server: srv})
			require.NoError(t, call(s, srv.URL, 0))
			require.Positive(t, conns.Mute())
			start := time.Now()
			require.NoError(t, call(s, srv.URL, 1))
			assert.Less(t, time.Since(start), 10*time.Second)
		})
	}
}

// A 429 to one call is an answer to all of them: until the wait is over the
// others fail at once and send nothing.
func TestARateLimitIsSharedByTheWholeLibrary(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	s := coreSource(t, &coreServer{Server: srv})
	_, err := s.Cover(t.Context(), srv.URL+"/cover", 100)
	require.Error(t, err)
	require.EqualValues(t, 1, hits.Load())

	_, err = s.client.Browse(t.Context(), "FEmusic_home", "")
	assert.ErrorIs(t, err, source.ErrRateLimited)
	_, err = s.StreamURL(t.Context(), "AAAAAAAAAAA")
	assert.ErrorIs(t, err, source.ErrRateLimited)
	assert.EqualValues(t, 1, hits.Load())

	// Saving the library again builds a new source.
	_, err = coreSource(t, &coreServer{Server: srv}).client.Browse(t.Context(), "FEmusic_home", "")
	assert.ErrorIs(t, err, source.ErrRateLimited)
	assert.EqualValues(t, 1, hits.Load())
}
