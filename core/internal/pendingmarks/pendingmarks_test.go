package pendingmarks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fav(v bool) *bool { return &v }
func stars(v int) *int { return &v }

// What a server receives once it's back, and what still waits, after
// changes made while it was unreachable. The queue is reopened before the
// flush, as after a restart.
func TestQueuedMarksMergeAndFlush(t *testing.T) {
	refuse := errors.New("server error")
	tests := []struct {
		name    string
		changes []Change
		online  map[string]bool
		fail    error
		// during is added while the first change is being sent.
		during *Change
		sent   []Change
		left   []Change
	}{
		{
			name:    "latest favorite wins",
			changes: []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}, {Library: "s", Kind: "track", ID: "1", Favorite: fav(false)}},
			online:  map[string]bool{"s": true},
			sent:    []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(false)}},
		},
		{
			name:    "favorite and rating of one item merge",
			changes: []Change{{Library: "s", Kind: "album", ID: "a", Favorite: fav(true)}, {Library: "s", Kind: "album", ID: "a", Rating: stars(4)}},
			online:  map[string]bool{"s": true},
			sent:    []Change{{Library: "s", Kind: "album", ID: "a", Favorite: fav(true), Rating: stars(4)}},
		},
		{
			name:    "still offline waits",
			changes: []Change{{Library: "s", Kind: "track", ID: "1", Rating: stars(2)}},
			online:  map[string]bool{"s": false},
			left:    []Change{{Library: "s", Kind: "track", ID: "1", Rating: stars(2)}},
		},
		{
			name:    "removed library is dropped",
			changes: []Change{{Library: "gone", Kind: "track", ID: "1", Rating: stars(2)}},
			online:  map[string]bool{},
		},
		{
			name:    "refused change stays and counts the try",
			changes: []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
			online:  map[string]bool{"s": true},
			fail:    refuse,
			sent:    []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
			left:    []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true), Tries: 1}},
		},
		{
			name:    "server gone again counts no try",
			changes: []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
			online:  map[string]bool{"s": true},
			fail:    fmt.Errorf("%w: timeout", ErrUnreachable),
			sent:    []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
			left:    []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
		},
		{
			name:    "change made during the send goes right after",
			changes: []Change{{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}},
			online:  map[string]bool{"s": true},
			during:  &Change{Library: "s", Kind: "track", ID: "1", Favorite: fav(false)},
			sent: []Change{
				{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)},
				{Library: "s", Kind: "track", ID: "1", Favorite: fav(false)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			q := Open(path)
			for _, c := range tt.changes {
				require.NoError(t, q.Add(c))
			}
			q = Open(path)
			var sent []Change
			q.Flush(context.Background(), func() map[string]bool { return tt.online }, func(_ context.Context, c Change) error {
				if tt.during != nil && len(sent) == 0 {
					require.NoError(t, q.Add(*tt.during))
				}
				c.seq, c.favSeq, c.ratingSeq = 0, 0, 0
				sent = append(sent, c)
				return tt.fail
			})
			require.Equal(t, tt.sent, sent)
			var left []Change
			for _, c := range Open(path).items {
				c.seq, c.favSeq, c.ratingSeq = 0, 0, 0
				left = append(left, c)
			}
			require.Equal(t, tt.left, left)
		})
	}
}

// Marks belong to the account they were made with: after an account change
// none reach the new one, not even from a flush that is already running.
func TestDropLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	q := Open(path)
	for _, c := range []Change{
		{Library: "old", Kind: "track", ID: "1", Favorite: fav(true)},
		{Library: "old", Kind: "track", ID: "2", Favorite: fav(true)},
		{Library: "other", Kind: "track", ID: "3", Favorite: fav(true)},
	} {
		require.NoError(t, q.Add(c))
	}
	var sent []string
	q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"old": true} }, func(_ context.Context, c Change) error {
		sent = append(sent, c.ID)
		q.DropLibrary("old")
		return nil
	})
	require.Len(t, sent, 1)

	require.NoError(t, q.Add(Change{Library: "old", Kind: "track", ID: "4", Favorite: fav(true)}))
	q.DropLibrary("old")
	reopened := Open(path)
	require.False(t, reopened.Has("old", "track", "4"))
}

// One flush sends at a time: a second one returns only after what was queued
// before it went out, unless its context ends first.
func TestFlushesTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		q := Open(filepath.Join(s.TempDir(), FileName))
		track := func(lib, id string) Change { return Change{Library: lib, Kind: "track", ID: id, Favorite: fav(true)} }
		require.NoError(s, q.Add(track("s", "1")))

		s.Step("a flush is stuck sending")
		release := make(chan struct{})
		go q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
			<-release
			return nil
		})
		synctest.Wait()
		require.NoError(s, q.Add(track("s", "2")))

		s.Step("a waiting flush ends with its context")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		q.Flush(ctx, func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
			s.Error("sent after the context ended")
			return nil
		})

		s.Step("a second flush waits, and looks at the libraries only on its turn")
		var tAdded, returned atomic.Bool
		var sent []string
		go func() {
			q.Flush(context.Background(), func() map[string]bool {
				return map[string]bool{"s": true, "t": tAdded.Load()}
			}, func(_ context.Context, c Change) error {
				sent = append(sent, c.ID)
				return nil
			})
			returned.Store(true)
		}()
		synctest.Wait()
		require.False(s, returned.Load())
		require.NoError(s, q.Add(track("t", "3")))
		tAdded.Store(true)

		s.Step("both have gone out when it returns")
		close(release)
		synctest.Wait()
		require.True(s, returned.Load())
		require.ElementsMatch(s, []string{"2", "3"}, sent)
		require.Zero(s, q.Len())
	})
}

func TestPacedChangesGoSlowlyAndOnAfterARefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testenv.NewSteps(t)
		path := filepath.Join(s.TempDir(), FileName)
		q := Open(path)
		online := func() map[string]bool { return map[string]bool{"l": true} }

		s.Step("catching up takes no room from what the user changes")
		var owed []Change
		for i := range maxItems + 5 {
			owed = append(owed, Change{Library: "l", Kind: "track", ID: strconv.Itoa(i), Dislike: true})
		}
		q.AddPaced(owed)
		require.NoError(s, q.Add(Change{Library: "l", Kind: "track", ID: "heart", Favorite: fav(true)}))
		q = Open(path)
		require.Equal(s, maxItems+6, q.Len())

		s.Step("only what the user changed goes at once")
		var sent []string
		q.Flush(context.Background(), online, func(_ context.Context, c Change) error {
			sent = append(sent, c.ID)
			return nil
		})
		require.Equal(s, []string{"heart"}, sent)

		s.Step("a paced run sends one at a time and stops at a refusal")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		// The later runs come on their own goroutine.
		var mu sync.Mutex
		var at []time.Duration
		times := func() []time.Duration {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(at)
		}
		q.FlushPaced(ctx, online, func(context.Context, Change) error {
			mu.Lock()
			defer mu.Unlock()
			at = append(at, time.Since(start))
			if len(at) >= 3 {
				return ErrUnreachable
			}
			return nil
		})
		require.Equal(s, []time.Duration{0, q.Every, 2 * q.Every}, times())
		require.Equal(s, maxItems+3, Open(path).Len(), "the rest is kept for later")

		s.Step("it goes on by itself while anything is owed")
		time.Sleep(q.Again + 4*q.Every)
		synctest.Wait()
		require.Len(s, times(), 3+1, "one more, which failed again")
		assert.Equal(s, q.Again+3*q.Every, times()[3])
	})
}

// What goes to a server directly and what is queued for it don't overtake each
// other.
func TestAChangeSentDirectlyReplacesOnlyOlderQueuedOnes(t *testing.T) {
	s := testenv.NewSteps(t)
	path := filepath.Join(s.TempDir(), FileName)
	q := Open(path)
	release, ok := q.Take("s", "track", "1")
	require.True(s, ok)

	s.Step("a taken item is left to whoever has it")
	_, again := q.Take("s", "track", "1")
	assert.False(s, again)
	assert.True(s, q.Taken("s", "track", "1"))
	since := q.Seq()
	require.NoError(s, q.Add(Change{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}))
	online := func() map[string]bool { return map[string]bool{"s": true} }
	q.Flush(context.Background(), online, func(context.Context, Change) error {
		s.Error("sent beside the request under way")
		return nil
	})
	release()
	assert.False(s, q.Taken("s", "track", "1"))

	s.Step("what was queued during the request stays")
	favorite, rating := q.Newer("s", "track", "1", since)
	assert.Equal(s, []bool{true, false}, []bool{favorite, rating})
	q.Sent("s", "track", "1", true, true, since)
	require.True(s, Open(path).Has("s", "track", "1"))

	s.Step("what the request replaced goes")
	q.Sent("s", "track", "1", true, true, q.Seq())
	require.False(s, Open(path).Has("s", "track", "1"))
}

func TestAChangeAServerKeepsRefusingIsGivenUp(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	var gaveUp []string
	q.GaveUp = func(c Change) { gaveUp = append(gaveUp, c.ID) }
	require.NoError(t, q.Add(Change{Library: "s", Kind: "track", ID: "1", Rating: stars(1)}))
	tries := 0
	for range maxTries + 1 {
		q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
			tries++
			return errors.New("refused")
		})
	}
	assert.Equal(t, maxTries, tries)
	assert.Equal(t, []string{"1"}, gaveUp)
	assert.Zero(t, q.Len())
}

func TestAnUnreadableQueueIsSetAsideNotOverwritten(t *testing.T) {
	for name, content := range map[string]string{"damaged": "{", "of another version": `{"version":2,"items":[]}`} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			require.NoError(t, Open(path).Add(Change{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}))
			kept, err := os.ReadFile(path + ".unreadable")
			require.NoError(t, err)
			assert.Equal(t, content, string(kept))
		})
	}
}

// Hearts the server refuses don't hold up the others, and how many it never
// took is said once.
func TestRefusedHeartsDontStopTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := Open(filepath.Join(t.TempDir(), FileName))
		var owed []Change
		for i := range 10 {
			owed = append(owed, Change{Library: "l", Kind: "track", ID: strconv.Itoa(i), Favorite: fav(true)})
		}
		require.NoError(t, q.AddPaced(owed))
		var refused []int
		q.Refused = func(_ string, n int) { refused = append(refused, n) }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sent := 0

		start := time.Now()
		q.FlushPaced(ctx, func() map[string]bool { return map[string]bool{"l": true} }, func(_ context.Context, c Change) error {
			if c.ID < "3" {
				return errors.New("refused")
			}
			sent++
			return nil
		})

		assert.Equal(t, 7, sent, "all others went out in the first run")
		assert.Equal(t, 10*q.Every, time.Since(start), "each tried once a run")
		time.Sleep(4 * 24 * time.Hour)
		synctest.Wait()
		assert.Zero(t, q.Len())
		assert.Equal(t, []int{3}, refused)
	})
}

// A server that refuses everything, though it answers, doesn't get the queue
// given up: a run ends after a few, and the pauses grow.
func TestAServerRefusingEverythingKeepsTheQueue(t *testing.T) {
	for name, waiting := range map[string]int{"a long queue": 20, "a short one": 2} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := Open(filepath.Join(t.TempDir(), FileName))
				var owed []Change
				for i := range waiting {
					owed = append(owed, Change{Library: "l", Kind: "track", ID: strconv.Itoa(i), Favorite: fav(true)})
				}
				require.NoError(t, q.AddPaced(owed))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				sends := 0

				q.FlushPaced(ctx, func() map[string]bool { return map[string]bool{"l": true} }, func(context.Context, Change) error {
					sends++
					return errors.New("HTTP 500")
				})
				time.Sleep(30 * time.Minute)
				synctest.Wait()

				assert.Equal(t, waiting, q.Len())
				assert.Equal(t, 3*min(waiting, refusalsInARow), sends, "runs after 0, 5 and 15 minutes")
			})
		})
	}
}

// However long a server refuses everything, a few waiting hearts keep their
// tries and are sent for at least every hour. A change the server takes, or its
// return, ends the pause.
func TestAnOutageKeepsFewHeartsAndItsPausesShort(t *testing.T) {
	for name, over := range map[string]func(t *testing.T, q *Queue, setOnline func(bool)){
		"a change that succeeds": func(t *testing.T, q *Queue, _ func(bool)) {
			require.NoError(t, q.Add(Change{Library: "l", Kind: "track", ID: "clicked", Favorite: fav(true)}))
			q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"l": true} }, func(context.Context, Change) error { return nil })
		},
		"the server comes back": func(t *testing.T, q *Queue, setOnline func(bool)) {
			setOnline(false)
			q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"l": false} }, nil)
			setOnline(true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := Open(filepath.Join(t.TempDir(), FileName))
				require.NoError(t, q.AddPaced([]Change{{Library: "l", Kind: "track", ID: "1", Favorite: fav(true)}}))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				// The paced runs come on their own goroutines.
				var mu sync.Mutex
				online := true
				var sends []time.Time
				sent := func() int {
					mu.Lock()
					defer mu.Unlock()
					return len(sends)
				}
				q.FlushPaced(ctx, func() map[string]bool {
					mu.Lock()
					defer mu.Unlock()
					return map[string]bool{"l": online}
				}, func(context.Context, Change) error {
					mu.Lock()
					defer mu.Unlock()
					sends = append(sends, time.Now())
					return errors.New("HTTP 500")
				})
				time.Sleep(12 * time.Hour)
				synctest.Wait()

				require.Equal(t, 1, q.Len())
				mu.Lock()
				for i := 1; i < len(sends); i++ {
					assert.LessOrEqual(t, sends[i].Sub(sends[i-1]), time.Hour+q.Again)
				}
				mu.Unlock()
				seen := sent()
				for sent() == seen {
					time.Sleep(time.Minute)
					synctest.Wait()
				}

				seen = sent()
				over(t, q, func(v bool) {
					mu.Lock()
					defer mu.Unlock()
					online = v
				})
				time.Sleep(q.Again + time.Minute)
				synctest.Wait()

				assert.Greater(t, sent(), seen)
			})
		})
	}
}
