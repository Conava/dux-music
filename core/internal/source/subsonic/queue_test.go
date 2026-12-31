package subsonic

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func ok(payload string) string { return fmt.Sprintf(okEnvelope, payload) }

func extensions(names ...string) string {
	list := ""
	for i, n := range names {
		if i > 0 {
			list += ","
		}
		list += fmt.Sprintf(`{"name":%q,"versions":[1]}`, n)
	}
	return ok(`,"openSubsonicExtensions":[` + list + `]`)
}

const queueEntries = `"entry":[{"id":"a","title":"A"},{"id":"b","title":"B"}],"position":61500,"changed":"2026-12-26T09:00:00Z"`

// The saved queue is read by id or by place; none is an empty one, what the
// server says is clamped, and a server without one loses the capability.
func TestTheSavedQueueIsReadByIdOrByIndex(t *testing.T) {
	changed := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, extension, method, body string
		tracks, current               int
		position                      time.Duration
		changed                       time.Time
	}{
		{"by id", "songLyrics", "getPlayQueue", ok(`,"playQueue":{"current":"b",` + queueEntries + `}`), 2, 1, 61500 * time.Millisecond, changed},
		{"by index", "indexBasedQueue", "getPlayQueueByIndex", ok(`,"playQueueByIndex":{"currentIndex":1,` + queueEntries + `}`), 2, 1, 61500 * time.Millisecond, changed},
		{name: "nothing saved", method: "getPlayQueue", body: ok("")},
		{name: "not found", method: "getPlayQueue", body: `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":70,"message":"none"}}}`},
		{name: "hostile values", method: "getPlayQueue", body: ok(`,"playQueue":{"current":"zz","position":1e300,"changed":"yesterday","entry":[{"id":"a"}]}`), tracks: 1, position: 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, "demo", map[string]string{"ping": ok(""), "getOpenSubsonicExtensions": extensions(tc.extension), tc.method: tc.body})
			q, err := newSource(t, f, "demo").SavedQueue(context.Background())
			require.NoError(t, err)
			require.Len(t, q.Tracks, tc.tracks)
			if tc.tracks > 0 {
				assert.Equal(t, "nd", q.Tracks[0].Library)
			}
			assert.Equal(t, tc.current, q.Current)
			assert.Equal(t, tc.position, q.Position)
			assert.True(t, tc.changed.Equal(q.Changed), q.Changed)
		})
	}
	t.Run("a server without a queue", func(t *testing.T) {
		f := newFake(t, "demo", map[string]string{"ping": ok(""), "getOpenSubsonicExtensions": extensions()})
		s := newSource(t, f, "demo")
		require.Contains(t, source.Capabilities(s), source.CapPlayQueue)
		_, err := s.SavedQueue(context.Background())
		require.ErrorIs(t, err, ErrUnsupported)
		assert.NotContains(t, source.Capabilities(s), source.CapPlayQueue)
	})
}

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strconv.Itoa(i)
	}
	return out
}

func TestSavingSendsAStretchAroundTheCurrentTrack(t *testing.T) {
	for _, tc := range []struct {
		name, extension, method, verb string
		current, sent, first          int
	}{
		{name: "in the URL", method: "savePlayQueue", verb: http.MethodGet, current: 300, sent: 100, first: 280},
		{name: "as a form", extension: "formPost", method: "savePlayQueue", verb: http.MethodPost, current: 300, sent: 500, first: 280},
		{name: "at the end", extension: "formPost", method: "savePlayQueue", verb: http.MethodPost, current: 999, sent: 500, first: 500},
		{name: "by index", extension: "indexBasedQueue", method: "savePlayQueueByIndex", verb: http.MethodGet, current: 5, sent: 100, first: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, "demo", map[string]string{"ping": ok(""), "getOpenSubsonicExtensions": extensions(tc.extension), tc.method: ok("")})
			require.NoError(t, newSource(t, f, "demo").SaveQueue(context.Background(), numbered(1000), tc.current, 90*time.Second))
			q := f.query(tc.method)
			assert.Equal(t, tc.verb, f.verbs[tc.method])
			require.Len(t, q["id"], tc.sent)
			assert.Equal(t, strconv.Itoa(tc.first), q["id"][0])
			assert.Equal(t, "90000", q.Get("position"))
			if tc.method == "savePlayQueueByIndex" {
				assert.Equal(t, strconv.Itoa(tc.current-tc.first), q.Get("currentIndex"))
			} else {
				assert.Equal(t, strconv.Itoa(tc.current), q.Get("current"))
			}
		})
	}
}
