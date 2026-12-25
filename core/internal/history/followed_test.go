package history

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// listedOnce counts how often an artist's page was asked for since from.
func listedOnce(f *feed, artist string, from time.Duration) int {
	calls, _ := f.asked(from)
	return len(byArtist(calls)[artist])
}

func TestWhatComesOutWhileAnArtistIsNotFollowedIsNotNew(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		year := feedStart.Year()
		f := newFeed(2)
		f.pages["a00"] = albums(year, "one")
		c := startChecker(t, path, false, f)
		time.Sleep(time.Hour)
		f.set(func() { f.follows = []string{"a01"} })
		c.Follow("yt", "a00", false)
		time.Sleep(3 * day)
		f.set(func() {
			f.follows = []string{"a00", "a01"}
			f.pages["a00"] = albums(year, "one", "two")
		})
		c.Follow("yt", "a00", true)
		time.Sleep(time.Hour)

		assert.Equal(t, 2, listedOnce(f, "a00", 0), "read again")
		assert.Empty(t, newIDs(t, c.store, "a00"))
	})
}

func TestWhatALongPauseInTheChecksMissedIsNotNew(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  []string
	}{
		{"a week", 7 * day, []string{"two"}},
		{"two months", 60 * day, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storeAt(t, june)
			require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "one")))
			s.now = func() time.Time { return june.Add(tc.after) }
			require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "one", "two")))
			assert.ElementsMatch(t, tc.want, newIDs(t, s, "ann"))
		})
	}
}

func TestAnArtistThatAlwaysTimesOutDoesNotHoldUpTheOthers(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(3)
		s := &stuck{feed: f, artist: "a00"}
		c := startChecker(t, path, false, s)
		require.NoError(t, c.store.SeenReleases(context.Background(), "yt", "a01", nil))
		require.NoError(t, c.store.SeenReleases(context.Background(), "yt", "a02", nil))
		time.Sleep(3 * day)

		assert.NotZero(t, listedOnce(f, "a01", 0))
		assert.NotZero(t, listedOnce(f, "a02", 0))
		assert.LessOrEqual(t, listedOnce(f, "a00", day), 8, "a day between tries")
	})
}

type stuck struct {
	*feed
	artist string
}

func (s *stuck) ListedReleases(ctx context.Context, artist string) ([]source.Album, error) {
	albums, err := s.feed.ListedReleases(ctx, artist)
	if artist == s.artist {
		return nil, context.DeadlineExceeded
	}
	return albums, err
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
		time.Sleep(3 * time.Hour)

		calls, _ := f.asked(back)
		assert.Greater(t, len(calls), 40)
		for i := 1; i < len(calls); i++ {
			assert.GreaterOrEqual(t, calls[i].at-calls[i-1].at, 3*time.Minute)
		}
	})
}

func TestAnEmptyFollowedListIsReadAgainADayLater(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(0)
		c := startChecker(t, path, false, f)
		time.Sleep(time.Hour)
		f.set(func() { f.follows = []string{"ann"} })
		time.Sleep(day)
		c.Wake()
		time.Sleep(time.Hour)

		assert.Equal(t, 1, listedOnce(f, "ann", 0))
	})
}
