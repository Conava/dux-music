package history

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// listedOnce counts how often an artist's page was asked for since from.
func listedOnce(f *feed, artist string, from time.Duration) int {
	calls, _ := f.asked(from)
	return len(byArtist(calls)[artist])
}

func TestARateLimitPauseOutlivesARestartAndAnAccountChange(t *testing.T) {
	for _, tc := range []string{"restart", "account change"} {
		t.Run(tc, func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(3)
				f.fail = source.ErrRateLimited
				c := startChecker(t, path, false, f)
				time.Sleep(3 * time.Minute)
				require.Equal(t, 2, f.count(), "the list and one refused page")
				if tc == "restart" {
					c.stop()
					startChecker(t, path, false, f)
				} else {
					c.AccountChanged("yt")
				}
				time.Sleep(50 * time.Minute)
				assert.Equal(t, 2, f.count(), "still resting")
				time.Sleep(3 * time.Hour)
				assert.Greater(t, f.count(), 2)
			})
		})
	}
}

func TestOverdueArtistsAreCaughtUpAtTwentyAnHourAtMost(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(100)
		c := startChecker(t, path, false, f)
		for _, id := range f.follows {
			require.NoError(t, c.store.SeenReleases(context.Background(), "yt", id, nil))
		}
		c.stop()
		time.Sleep(5 * day)
		back := time.Since(feedStart)
		startChecker(t, path, false, f)
		time.Sleep(10 * time.Minute)
		early, _ := f.asked(back)
		assert.LessOrEqual(t, len(early), 3, "no burst for what is overdue")
		time.Sleep(3 * time.Hour)

		calls, _ := f.asked(back)
		assert.Greater(t, len(calls), 40)
		for i := 1; i < len(calls); i++ {
			assert.GreaterOrEqual(t, calls[i].at-calls[i-1].at, 3*time.Minute)
		}
		time.Sleep(day)
		calls, _ = f.asked(back)
		assert.Len(t, byArtist(calls), 100, "all are caught up")
	})
}
