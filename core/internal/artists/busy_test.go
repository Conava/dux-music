package artists

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A busy MusicBrainz is left alone for the time it names, or for a wait that
// doubles with each busy answer in a row.
func TestABusyMusicBrainzIsLeftAlone(t *testing.T) {
	var hits atomic.Int32
	var busy atomic.Bool
	var retryAfter atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if busy.Load() {
			if s := retryAfter.Load(); s > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(s)))
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	s := New(Config{Secrets: noSecrets{}, CacheDir: t.TempDir()})
	now := time.Unix(1_000_000, 0)
	s.online.now = func() time.Time { return now }
	s.online.mbGap = 0
	s.online.ep = Endpoints{MusicBrainz: srv.URL, CoverArt: srv.URL}

	albums := 0
	ask := func(after time.Duration) (sent bool, err error) {
		now = now.Add(after)
		albums++
		before := hits.Load()
		_, err = s.CoverURL(context.Background(), "Band", fmt.Sprint("Album ", albums))
		return hits.Load() > before, err
	}
	step := func(name string, after time.Duration, wantSent, wantErr bool) {
		t.Helper()
		sent, err := ask(after)
		assert.Equal(t, wantSent, sent, name)
		if wantErr {
			require.Error(t, err, name)
		} else {
			require.NoError(t, err, name)
		}
	}

	busy.Store(true)
	step("the first busy answer", 0, true, true)
	step("nothing is sent right after", time.Second, false, true)
	step("asked again after the wait", mbBackoff, true, true)
	step("the next wait is longer", mbBackoff, false, true)
	step("and ends", mbBackoff, true, true)

	retryAfter.Store(120)
	step("a named time", 4*mbBackoff, true, true)
	step("is kept", 119*time.Second, false, true)
	step("to its end", time.Second, true, true)

	retryAfter.Store(86400)
	step("an endless one", 120*time.Second+mbBackoffMax, true, true)
	busy.Store(false)
	step("is capped", mbBackoffMax, true, false)

	busy.Store(true)
	retryAfter.Store(0)
	step("after an answer", time.Second, true, true)
	step("the wait starts short again", mbBackoff, true, true)
}
