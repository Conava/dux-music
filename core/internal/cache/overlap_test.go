package cache

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// inBackground runs f and returns a channel that closes when it is done.
func inBackground(f func()) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	return done
}

func wait(t testing.TB, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(testenv.Wait):
		require.FailNow(t, "still running")
	}
}

// atLock waits until the goroutine that runs the Cache method waits for a mutex.
func atLock(t testing.TB, method string) {
	t.Helper()
	require.Eventually(t, func() bool {
		buf := make([]byte, 1<<20)
		for g := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			head, frames, _ := strings.Cut(g, "\n")
			if strings.Contains(head, "sync.Mutex.Lock") && strings.Contains(frames, "(*Cache)."+method+"(") {
				return true
			}
		}
		return false
	}, testenv.Wait, time.Millisecond)
}

func (e *env) covers(t testing.TB, key string) []string {
	t.Helper()
	ids, err := column(context.Background(), e.c.db, "SELECT id FROM covers WHERE rule = ?", key)
	require.NoError(t, err)
	return ids
}

// The queue moves on as soon as a copy ahead is complete, so the ranking that
// starts then runs beside the storing of that copy.
func TestARankingDoesNotLetGoOfACopyStoredMeanwhile(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, played(Limit{Songs: 10}))
	e.play(t, "b")

	e.c.exMu.Lock()
	done := inBackground(func() { e.c.refresh(ctx, e.lib, false) })
	atLock(t, "refresh")
	for _, q := range []string{
		"INSERT INTO entries (library_id, id, file, size, added, used, track, played) VALUES (?, 'd', '', 40, 0, 0, '{}', unixepoch())",
		"INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'd', 'played', 0)",
	} {
		_, err := e.c.db.Exec(q, e.lib)
		require.NoError(t, err)
	}
	e.c.exMu.Unlock()
	wait(t, done)

	assert.ElementsMatch(t, []string{"b", "d"}, cached(t, e.c))
	assert.ElementsMatch(t, []string{"b", "d"}, e.covers(t, KindPlayed))
}

// A pass that read the rules before one changed uses the rule as it is now.
func TestARankingUsesTheRulesOfNow(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name string
		edit func(e *env) error
		held []string
	}{
		{"a raised limit", func(e *env) error {
			return e.c.UpdateRule(ctx, e.lib, KindPlayed, "", &Limit{Songs: 5}, nil)
		}, []string{"a", "d"}},
		{"a removed rule", func(e *env) error {
			return e.c.RemoveRule(ctx, e.lib, Rule{Kind: KindPlayed})
		}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			// The album keeps a, whether or not it counts as played.
			e.setRules(t, album("A1"), played(Limit{Songs: 1}))
			e.sync(t)
			e.play(t, "a")
			e.setRules(t, album("A1"), played(Limit{Songs: 1}), Rule{Kind: KindMostPlayed, Limit: &Limit{Songs: 1}})
			reading, read := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			e.c.cfg.MostPlayed = func(context.Context) ([]source.Track, error) {
				if calls.Add(1) == 1 {
					close(reading)
					<-read
				}
				return nil, nil
			}
			done := inBackground(func() { e.c.refresh(ctx, e.lib, true) })
			wait(t, reading)
			require.NoError(t, tt.edit(e))
			e.play(t, "d")
			// A pass the edit started must not repair what this one does.
			e.c.work.Wait()
			close(read)
			wait(t, done)

			assert.ElementsMatch(t, tt.held, e.covers(t, KindPlayed))
		})
	}
}

// A copy that is kept while something deletes it either stays whole or is gone
// and fetched again, never a row without its file.
func TestKeepingACopyWhileItIsDeleted(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, played(Limit{Songs: 10}))
	e.play(t, "a")
	e.c.limit = 1

	// Holds up every write to the index, but no reading.
	tx, err := e.c.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	done := inBackground(func() { assert.NoError(t, e.c.evict(ctx, source.Ref{}, false)) })
	time.Sleep(200 * time.Millisecond)
	_, err = tx.Exec("INSERT INTO covers (library_id, id, rule, static) VALUES (?, 'a', ?, 1)", e.lib, keptKey)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	wait(t, done)

	require.Equal(t, []string{"a"}, cached(t, e.c))
	has, _ := e.c.Has(ctx, e.ref("a"))
	assert.True(t, has, "its file is gone")
}

// A rule that changes its scope hands its copies to its new key before it is
// saved.
func TestStaleCoverageSparesARuleBeingSaved(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, played(Limit{Songs: 10}))
	e.play(t, "a")
	moved := played(Limit{Songs: 10})

	var done chan struct{}
	require.NoError(t, e.c.editRules(func([]Rule) ([]Rule, error) {
		_, err := e.c.db.Exec("UPDATE covers SET rule = ?", moved.key())
		done = inBackground(func() { assert.NoError(t, e.c.dropStale(ctx, e.lib)) })
		select {
		case <-done:
		case <-time.After(200 * time.Millisecond):
		}
		return []Rule{moved}, err
	}))
	wait(t, done)

	assert.Equal(t, []string{"a"}, e.covers(t, moved.key()))
}
