package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The counting of Jellyfin 10.8 to 10.11: a playback start counts a play, so
// does a stop without a position unless it says it failed, and so does marking
// the item played with a date. A progress report only sets what plays now.
func TestAPlayCountsOnceOnTheServer(t *testing.T) {
	for name, reportedNow := range map[string]bool{"reported while it played": true, "sent from the queue later": false} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			s := newSource(t, f, memSecrets{"jf/password": ""})
			_, err := s.Album(context.Background(), albumID) // signs in
			require.NoError(t, err)
			var mu sync.Mutex
			count, nowPlaying := 0, ""
			inner := f.Config.Handler
			f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					ItemID        string `json:"ItemId"`
					Failed        bool
					PositionTicks *int64
				}
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/Sessions/Playing", "/Sessions/Playing/Progress", "/Sessions/Playing/Stopped":
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				}
				switch r.URL.Path {
				case "/Sessions/Playing":
					count, nowPlaying = count+1, body.ItemID
				case "/Sessions/Playing/Progress":
					nowPlaying = body.ItemID
				case "/Sessions/Playing/Stopped":
					nowPlaying = ""
					if !body.Failed && body.PositionTicks == nil {
						count++
					}
				case "/Users/" + userID + "/PlayedItems/a1":
					if r.URL.Query().Get("DatePlayed") != "" {
						count++
					}
				default:
					inner.ServeHTTP(w, r)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})

			if reportedNow {
				require.NoError(t, s.NowPlaying(context.Background(), "a1"))
				assert.Equal(t, "a1", nowPlaying)
			}
			require.NoError(t, s.Scrobble(context.Background(), "a1", time.Unix(0, 0)))

			assert.Equal(t, 1, count)
			assert.Empty(t, nowPlaying, "the session ended")
		})
	}
}
