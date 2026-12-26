package pendingmarks

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Conava/dux-music/core/internal/testenv"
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

// A flush started while another one sends returns only after the changes
// queued before it went out, the one added during the first flush too.
func TestASecondFlushWaitsForTheRunningOne(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	require.NoError(t, q.Add(Change{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}))
	online := map[string]bool{"s": true}
	entered, release := make(chan struct{}), make(chan struct{})
	first := make(chan struct{})
	go func() {
		defer close(first)
		q.Flush(context.Background(), func() map[string]bool { return online }, func(context.Context, Change) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	require.NoError(t, q.Add(Change{Library: "s", Kind: "track", ID: "2", Favorite: fav(true)}))

	// Library t appears while the second flush waits and gets a change.
	var tAdded atomic.Bool
	var sent []string
	second := make(chan struct{})
	go func() {
		defer close(second)
		q.Flush(context.Background(), func() map[string]bool {
			return map[string]bool{"s": true, "t": tAdded.Load()}
		}, func(_ context.Context, c Change) error {
			sent = append(sent, c.ID)
			return nil
		})
	}()
	select {
	case <-second:
		t.Fatal("the second flush returned while the first was sending")
	case <-time.After(50 * time.Millisecond):
	}
	require.NoError(t, q.Add(Change{Library: "t", Kind: "track", ID: "3", Favorite: fav(true)}))
	tAdded.Store(true)
	close(release)
	<-first
	<-second
	require.ElementsMatch(t, []string{"2", "3"}, sent)
	require.Zero(t, q.Len())
}

// Waiting for a running flush ends with the caller's context.
func TestAWaitingFlushStopsWithItsContext(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	require.NoError(t, q.Add(Change{Library: "s", Kind: "track", ID: "1", Favorite: fav(true)}))
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	go q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
		close(entered)
		<-release
		return nil
	})
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	q.Flush(ctx, func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
		called = true
		return nil
	})
	require.False(t, called)
}

func TestPacedChangesGoSlowlyAndSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	q := Open(path)
	var owed []Change
	for i := range maxItems + 5 {
		owed = append(owed, Change{Library: "l", Kind: "track", ID: strconv.Itoa(i), Dislike: true})
	}
	q.AddPaced(owed)
	require.NoError(t, q.Add(Change{Library: "l", Kind: "track", ID: "heart", Favorite: fav(true)}), "catching up takes no room")

	q = Open(path)
	require.Equal(t, maxItems+6, q.Len())
	online := func() map[string]bool { return map[string]bool{"l": true} }
	var sent []Change
	q.Flush(context.Background(), online, func(_ context.Context, c Change) error {
		sent = append(sent, c)
		return nil
	})
	require.Len(t, sent, 1, "only what the user changed goes at once")

	q.Every = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var at []time.Time
	q.FlushPaced(ctx, online, func(context.Context, Change) error {
		at = append(at, time.Now())
		if len(at) == 3 {
			return errors.New("refused")
		}
		return nil
	})
	require.Len(t, at, 3, "a refusal stops the run")
	assert.GreaterOrEqual(t, at[2].Sub(at[0]), 2*q.Every)
	assert.Equal(t, maxItems+3, Open(path).Len(), "the rest goes on from here later")
}

// A refusal stops a paced run, which goes on by itself while anything is owed.
func TestPacedChangesGoOnAfterARefusal(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	q.Every, q.Again = 0, time.Millisecond
	q.AddPaced([]Change{{Library: "s", Kind: "track", ID: "1", Dislike: true}})
	var tries atomic.Int32
	q.FlushPaced(t.Context(), func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
		if tries.Add(1) == 1 {
			return ErrUnreachable
		}
		return nil
	})
	require.Eventually(t, func() bool { return q.Len() == 0 }, testenv.Wait, time.Millisecond)
	require.EqualValues(t, 2, tries.Load())
}
