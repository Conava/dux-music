package history

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// feed is a signed-in library whose followed artists can be checked. Each
// request takes a second.
type feed struct {
	source.Source
	id string

	mu      sync.Mutex
	follows []string
	pages   map[string][]source.Album
	// fail answers the next requests, listFail the list's.
	fail, listFail error
	calls          []call
	running, most  int
	refused        atomic.Bool
}

type call struct {
	what string
	at   time.Duration
}

var feedStart = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func newFeed(n int) *feed {
	f := &feed{id: "yt", pages: map[string][]source.Album{}}
	for i := range n {
		f.follows = append(f.follows, fmt.Sprintf("a%02d", i))
	}
	return f
}

func (f *feed) Library() source.Library { return source.Library{ID: f.id} }
func (f *feed) SignInRefused() bool     { return f.refused.Load() }

func (f *feed) ask(what string, fail *error) error {
	f.mu.Lock()
	f.calls = append(f.calls, call{what, time.Since(feedStart)})
	f.running++
	f.most = max(f.most, f.running)
	f.mu.Unlock()
	time.Sleep(time.Second)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running--
	return *fail
}

func (f *feed) FollowedArtists(context.Context) ([]source.Artist, error) {
	if err := f.ask("list", &f.listFail); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []source.Artist{}
	for _, id := range f.follows {
		out = append(out, source.Artist{Library: f.id, ID: id})
	}
	return out, nil
}

func (f *feed) ListedReleases(_ context.Context, artist string) ([]source.Album, error) {
	if err := f.ask(artist, &f.fail); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pages[artist], nil
}

func (f *feed) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// asked are the requests since from, without or with only the list reads.
func (f *feed) asked(from time.Duration) (artists []call, lists int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		switch {
		case c.at < from:
		case c.what == "list":
			lists++
		default:
			artists = append(artists, c)
		}
	}
	return artists, lists
}

func (f *feed) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type checking struct {
	*Checker
	store *Store
	rest  atomic.Bool
	stop  func()
}

// startChecker runs a checker over feeds until stop; path keeps the history.
func startChecker(t *testing.T, path string, resting bool, feeds ...source.Source) *checking {
	t.Helper()
	s, err := Open(context.Background(), path)
	require.NoError(t, err)
	c := &checking{store: s}
	c.rest.Store(resting)
	c.Checker = NewChecker(s, func(context.Context) ([]source.Source, error) { return feeds, nil }, c.rest.Load)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	c.stop = sync.OnceFunc(func() {
		cancel()
		<-done
		assert.NoError(t, s.Close())
	})
	t.Cleanup(c.stop)
	return c
}

func inBubble(t *testing.T, f func(t *testing.T, path string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.db")
	synctest.Test(t, func(t *testing.T) { f(t, path) })
}

func byArtist(calls []call) map[string][]time.Duration {
	out := map[string][]time.Duration{}
	for _, c := range calls {
		out[c.what] = append(out[c.what], c.at)
	}
	return out
}

const day = 24 * time.Hour

func TestEachFollowedArtistIsCheckedAboutOnceADayOneAtATime(t *testing.T) {
	for _, n := range []int{1, 10, 100} {
		t.Run(fmt.Sprint(n, " artists"), func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(n)
				startChecker(t, path, false, f)
				time.Sleep(30 * time.Second)
				assert.Zero(t, f.count(), "nothing right at the start")
				time.Sleep(6 * day)

				calls, lists := f.asked(0)
				gaps, hours := map[time.Duration]bool{}, map[int]int{}
				for i, c := range calls {
					if c.at >= day {
						hours[int(c.at/time.Hour)%24]++
					}
					if i > 0 {
						gap := c.at - calls[i-1].at
						least := 30 * time.Second
						if i <= 40 {
							least = 5 * time.Second
						}
						assert.GreaterOrEqual(t, gap, least, "no bursts")
						gaps[gap.Round(time.Second)] = true
					}
				}
				per := byArtist(calls)
				require.Len(t, per, n)
				for id, at := range per {
					assert.LessOrEqual(t, at[0], day, "%s within the first day", id)
					// Read together at first, they spread over the second day.
					assert.Less(t, at[1]-at[0], 2*day, "%s a second time", id)
					for i := 2; i < len(at); i++ {
						assert.InDelta(t, float64(day), float64(at[i]-at[i-1]), float64(4*time.Hour), "%s about daily", id)
					}
				}
				assert.LessOrEqual(t, lists, 7, "the list once a day")
				assert.Equal(t, 1, f.most)
				if n == 100 {
					assert.Greater(t, len(gaps), 20, "spread with jitter, not a fixed beat")
					assert.GreaterOrEqual(t, len(hours), 16, "over the day")
					for h, per := range hours {
						assert.LessOrEqual(t, per, 5*2*12, "hour %d", h)
					}
				}
			})
		})
	}
}

func TestARestartGoesOnWhereTheChecksStopped(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(12)
		c := startChecker(t, path, false, f)
		time.Sleep(23 * time.Hour)
		second := func() []call {
			calls, _ := f.asked(12 * time.Hour)
			return calls
		}
		for len(second()) < 5 {
			time.Sleep(time.Minute)
		}
		// A request is noted as it starts and takes a second; stopped in it, the
		// check is rightly lost.
		time.Sleep(2 * time.Second)
		c.stop()
		before := second()
		last := before[len(before)-1].at

		startChecker(t, path, false, f)
		time.Sleep(15 * time.Hour)
		calls := second()
		per := byArtist(calls)
		assert.GreaterOrEqual(t, calls[len(before)].at-last, 30*time.Minute, "the distance to the last check is kept")
		assert.Len(t, per, 12, "the rest followed")
		for id, at := range per {
			assert.Len(t, at, 1, "%s once", id)
		}
	})
}

// What an account that was just connected follows is read within minutes, and
// so is an artist followed later. The first reading of a long list slows down.
func TestAnAccountsArtistsAreReadSoonAfterItConnects(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		s := testenv.NewSteps(t)
		var libraries atomic.Pointer[[]source.Source]
		libraries.Store(&[]source.Source{})
		store, err := Open(context.Background(), path)
		require.NoError(s, err)
		var told atomic.Int32
		store.Released = func() { told.Add(1) }
		c := NewChecker(store, func(context.Context) ([]source.Source, error) { return *libraries.Load(), nil }, func() bool { return false })
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); c.Run(ctx) }()
		defer func() { cancel(); <-done; store.Close() }()
		time.Sleep(10 * time.Minute)

		s.Step("the account's artists, and what they released is told once")
		f := newFeed(12)
		f.pages["a03"] = albums(feedStart.Year(), "one", "two")
		libraries.Store(&[]source.Source{f})
		connected := time.Since(feedStart)
		c.Wake()
		time.Sleep(3 * time.Minute)
		calls, _ := f.asked(connected)
		assert.Len(s, byArtist(calls), 12)
		assert.Equal(s, int32(1), told.Load())

		s.Step("an artist followed after that")
		time.Sleep(time.Hour)
		f.set(func() { f.pages["new"] = albums(feedStart.Year(), "three") })
		followed := time.Since(feedStart)
		c.Follow("yt", "new", true)
		time.Sleep(10 * time.Second)
		assert.Equal(s, 1, listedOnce(f, "new", followed))
		assert.Equal(s, int32(2), told.Load())

		s.Step("the same releases again are no news")
		time.Sleep(2 * day)
		assert.Equal(s, int32(2), told.Load())

		s.Step("another account that follows many")
		f.set(func() {
			f.follows = nil
			for i := range 200 {
				f.follows = append(f.follows, fmt.Sprintf("b%03d", i))
			}
		})
		changed := time.Since(feedStart)
		c.AccountChanged("yt")
		time.Sleep(10 * time.Minute)
		calls, _ = f.asked(changed)
		assert.InDelta(s, 41, len(calls), 3, "forty at once")
		time.Sleep(2 * time.Hour)
		calls, _ = f.asked(changed)
		assert.InDelta(s, 80, len(calls), 10, "the others at up to 20 an hour")
	})
}

// What leaves nothing to ask, and what ends it.
func TestWithNothingToAskNothingIsAsked(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		set  func(*feed)
		most int
		days time.Duration
	}{
		{"a signed out library", 3, func(f *feed) { f.refused.Store(true) }, 0, 30},
		{"a refused sign-in ends the asking", 3, func(f *feed) { f.listFail = source.ErrSignInNeeded }, 2, 2},
		{"no library to check", 0, nil, 0, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(tc.n)
				var src source.Source = plain{}
				if tc.set != nil {
					tc.set(f)
					src = f
				}
				startChecker(t, path, false, src)
				time.Sleep(tc.days * day)
				synctest.Wait()
				assert.LessOrEqual(t, f.count(), tc.most)
			})
		})
	}
	t.Run("an empty list is read again a day later, a follow soon", func(t *testing.T) {
		inBubble(t, func(t *testing.T, path string) {
			f := newFeed(0)
			c := startChecker(t, path, false, f)
			time.Sleep(30 * day)
			c.Wake()
			synctest.Wait()
			time.Sleep(time.Hour)
			assert.Equal(t, 2, f.count(), "the list, and again when woken a day later")

			f.set(func() { f.follows = []string{"new"} })
			c.Follow("yt", "new", true)
			time.Sleep(time.Hour)
			calls, _ := f.asked(0)
			assert.Len(t, calls, 1, "a follow is checked soon")
		})
	})
	t.Run("a refused connection", func(t *testing.T) {
		inBubble(t, func(t *testing.T, path string) {
			g := &gatedFeed{feed: newFeed(3)}
			g.wait.Store(int64(time.Hour))
			startChecker(t, path, false, g)
			time.Sleep(3 * day)
			assert.Zero(t, g.count())
			g.wait.Store(0)
			time.Sleep(day + time.Hour)
			assert.Positive(t, g.count())
		})
	})
}

type plain struct{ source.Source }

func (plain) Library() source.Library { return source.Library{ID: "local"} }

// The list is read a day apart, so within hours only the app's own word can
// have changed who is checked. What came out meanwhile isn't new.
func TestAnUnfollowedArtistIsCheckedNoMore(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		s := testenv.NewSteps(t)
		year := feedStart.Year()
		f := newFeed(3)
		f.pages["a02"] = albums(year, "one")
		f.pages["a00"] = albums(0, "first")
		c := startChecker(t, path, false, f)
		time.Sleep(time.Hour)
		_, lists := f.asked(0)
		require.Equal(s, 1, lists)

		s.Step("what a check finds is stored")
		f.set(func() { f.pages["a00"] = albums(0, "second", "first") })
		time.Sleep(2 * day)
		assert.Equal(s, []string{"second"}, newIDs(t, c.store, "a00"))

		s.Step("an unfollowed artist is left alone")
		c.Follow("yt", "a02", false)
		f.set(func() { f.follows = []string{"a00", "a01"} })
		from := time.Since(feedStart)
		time.Sleep(3 * day)
		assert.Zero(s, listedOnce(f, "a02", from))

		s.Step("followed again it is read, with nothing new")
		f.set(func() {
			f.follows = []string{"a00", "a01", "a02"}
			f.pages["a02"] = albums(year, "one", "two")
		})
		from = time.Since(feedStart)
		c.Follow("yt", "a02", true)
		time.Sleep(time.Hour)
		assert.Equal(s, 1, listedOnce(f, "a02", from))
		assert.Empty(s, newIDs(t, c.store, "a02"))
	})
}

// A follow or unfollow the account doesn't hear of counts for the checks too.
func TestFollowsKeptInTheAppOverrideTheList(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(2)
		c := startChecker(t, path, true, f)
		c.store.Local = func(context.Context, string) ([]string, []string, error) {
			return []string{"lo"}, []string{"a01"}, nil
		}
		c.rest.Store(false)
		c.Wake()
		time.Sleep(6 * time.Hour)

		calls, _ := f.asked(0)
		per := byArtist(calls)
		assert.ElementsMatch(t, []string{"a00", "lo"}, slices.Collect(maps.Keys(per)))
		ids, err := c.store.Followed(context.Background(), "yt")
		require.NoError(t, err)
		assert.Equal(t, []string{"a00", "lo"}, ids)
	})
}

func TestOffOrOnAMeteredConnectionNothingIsAsked(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(3)
		c := startChecker(t, path, true, f)
		time.Sleep(3 * day)
		assert.Zero(t, f.count())

		c.rest.Store(false)
		c.Wake()
		time.Sleep(day)
		assert.Positive(t, f.count())

		c.rest.Store(true)
		c.Wake()
		synctest.Wait()
		time.Sleep(time.Minute)
		n := f.count()
		time.Sleep(3 * day)
		assert.Equal(t, n, f.count())
	})
}

// HeldFor as a source says how long its service asked to wait.
type held time.Duration

func (held) Error() string            { return "held" }
func (held) Unwrap() error            { return source.ErrRateLimited }
func (h held) HeldFor() time.Duration { return time.Duration(h) }

func TestAServiceThatLimitsOrRefusesIsLeftAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		// min and max bound the wait before the first and before a later retry.
		first, later [2]time.Duration
	}{
		{"rate limit", source.ErrRateLimited, [2]time.Duration{time.Hour, 90 * time.Minute}, [2]time.Duration{8 * time.Hour, 25 * time.Hour}},
		{"bot check", source.ErrBotCheck, [2]time.Duration{time.Hour, 90 * time.Minute}, [2]time.Duration{8 * time.Hour, 25 * time.Hour}},
		{"a delay far too long", held(1000 * day), [2]time.Duration{day, 25 * time.Hour}, [2]time.Duration{day, 25 * time.Hour}},
		{"offline", source.ErrNoConnection, [2]time.Duration{5 * time.Minute, 50 * time.Minute}, [2]time.Duration{time.Hour, 90 * time.Minute}},
		{"a server error", errors.New("status 500"), [2]time.Duration{5 * time.Minute, 90 * time.Minute}, [2]time.Duration{8 * time.Hour, 25 * time.Hour}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(30)
				f.fail = tc.err
				startChecker(t, path, false, f)
				time.Sleep(12 * day)
				calls, _ := f.asked(0)
				require.Greater(t, len(calls), 6)
				wait := calls[1].at - calls[0].at
				assert.True(t, wait >= tc.first[0] && wait <= tc.first[1], "first wait %s", wait)
				wait = calls[len(calls)-1].at - calls[len(calls)-2].at
				assert.True(t, wait >= tc.later[0] && wait <= tc.later[1], "later wait %s", wait)

				from := time.Since(feedStart)
				f.set(func() { f.fail = nil })
				time.Sleep(3 * day)
				after, _ := f.asked(from)
				assert.Len(t, byArtist(after), 30, "they go on once it answers again")
			})
		})
	}
}

func TestOneArtistThatFailsDoesNotBlockTheOthers(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		// most tries of the failing artist in a day.
		most int
	}{
		{"its page is gone", source.ErrNotFound, 2},
		{"it always times out", context.DeadlineExceeded, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(3)
				c := startChecker(t, path, false, &broken{feed: f, id: "a00", err: tc.err})
				for _, id := range f.follows[1:] {
					require.NoError(t, c.store.SeenReleases(context.Background(), "yt", id, nil))
				}
				time.Sleep(3 * day)
				assert.NotZero(t, listedOnce(f, "a01", 0))
				assert.NotZero(t, listedOnce(f, "a02", 0))
				assert.LessOrEqual(t, listedOnce(f, "a00", day), 2*tc.most, "not at once again")
			})
		})
	}
}

// broken is a feed with one artist whose page fails.
type broken struct {
	*feed
	id  string
	err error
}

func (b *broken) ListedReleases(ctx context.Context, artist string) ([]source.Album, error) {
	out, err := b.feed.ListedReleases(ctx, artist)
	if artist == b.id {
		return nil, b.err
	}
	return out, err
}

func TestAnotherAccountsArtistsReplaceTheOldOnes(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		f := newFeed(3)
		c := startChecker(t, path, false, f)
		time.Sleep(12 * time.Hour)
		f.set(func() { f.follows = []string{"b00", "b01"} })
		c.AccountChanged("yt")
		from := time.Since(feedStart)
		time.Sleep(3 * time.Hour)
		calls, lists := f.asked(from)
		var ids []string
		for id := range byArtist(calls) {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		assert.Equal(t, []string{"b00", "b01"}, ids)
		assert.Positive(t, lists)
	})
}

func TestARebuiltSourceReadsItsListAnew(t *testing.T) {
	inBubble(t, func(t *testing.T, path string) {
		old, new_ := newFeed(2), newFeed(0)
		new_.follows = []string{"b00"}
		var cur atomic.Pointer[feed]
		cur.Store(old)
		s, err := Open(context.Background(), path)
		require.NoError(t, err)
		c := NewChecker(s, func(context.Context) ([]source.Source, error) { return []source.Source{cur.Load()}, nil }, func() bool { return false })
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); c.Run(ctx) }()
		time.Sleep(day)
		cur.Store(new_)
		c.Wake()
		time.Sleep(day)
		calls, _ := new_.asked(0)
		assert.NotEmpty(t, calls)
		assert.Contains(t, byArtist(calls), "b00")
		cancel()
		<-done
		require.NoError(t, s.Close())
	})
}

// gatedFeed is a feed whose service can refuse the connection.
type gatedFeed struct {
	*feed
	wait atomic.Int64
}

func (g *gatedFeed) StreamsWait() time.Duration { return time.Duration(g.wait.Load()) }

func TestAnotherNetworkEndsThePauseForNoConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		goes bool
	}{
		{"offline", source.ErrNoConnection, true},
		{"rate limited", source.ErrRateLimited, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, path string) {
				f := newFeed(3)
				f.listFail = tc.err
				c := startChecker(t, path, false, f)
				// Long enough for the pause to be at its longest so far.
				time.Sleep(40 * time.Minute)
				n := f.count()
				require.Positive(t, n)
				f.set(func() { f.listFail = nil })
				c.NetworkChanged()
				time.Sleep(time.Minute)
				assert.Equal(t, tc.goes, f.count() > n)
			})
		})
	}
}
