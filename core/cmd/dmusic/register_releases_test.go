package main

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// followFeed is a library whose followed artists can be checked.
type followFeed struct {
	source.Source

	mu      sync.Mutex
	follows []string
	lists   int
	read    []string
}

func (*followFeed) Library() source.Library { return source.Library{ID: "yt"} }

func (f *followFeed) FollowedArtists(context.Context) ([]source.Artist, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	out := []source.Artist{}
	for _, id := range f.follows {
		out = append(out, source.Artist{ID: id})
	}
	return out, nil
}

func (f *followFeed) ListedReleases(_ context.Context, id string) ([]source.Album, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, id)
	return nil, nil
}

func (f *followFeed) seen() (lists int, read []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists, slices.Clone(f.read)
}

func TestReleaseChecksFollowTheDaemonsStateAndEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	synctest.Test(t, func(t *testing.T) {
		s, err := history.Open(context.Background(), path)
		require.NoError(t, err)
		defer s.Close()
		f := &followFeed{follows: []string{"ann"}}
		// The libraries are still being built.
		built := make(chan struct{})
		checker := history.NewChecker(s, func(ctx context.Context) ([]source.Source, error) {
			select {
			case <-built:
				return []source.Source{f}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}, func() bool { return false })
		bus := ipc.NewBus()
		answered := make(chan struct{})
		stop := runReleaseChecks(context.Background(), bus, checker, func(ctx context.Context, _ func(bool)) bool {
			select {
			case <-answered:
			case <-ctx.Done():
			}
			return false
		})

		time.Sleep(time.Hour)
		close(built)
		time.Sleep(time.Hour)
		lists, read := f.seen()
		assert.Zero(t, lists, "not before it is known whether the connection is metered")
		close(answered)
		time.Sleep(3 * time.Hour)
		_, read = f.seen()
		assert.Equal(t, []string{"ann"}, read)

		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "artist", "id": "bob", "favorite": true})
		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "artist", "id": "bob", "rating": 3})
		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "album", "id": "record", "favorite": true})
		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "artist", "id": "zed", "rating": 3})
		time.Sleep(3 * time.Hour)
		_, read = f.seen()
		assert.Equal(t, []string{"ann", "bob"}, read)

		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "artist", "ids": []string{"cy", "dee"}, "favorite": true})
		bus.Publish(ipc.TopicMarks, map[string]any{"library": "yt", "kind": "artist", "ids": []string{"dee"}, "favorite": false})
		time.Sleep(3 * time.Hour)
		_, read = f.seen()
		assert.Equal(t, []string{"ann", "bob", "cy"}, read)

		f.mu.Lock()
		f.follows = []string{"eve"}
		f.mu.Unlock()
		bus.Publish(library.TopicLibraries, map[string]any{"type": "accountChanged", "library": "yt"})
		time.Sleep(3 * time.Hour)
		lists, read = f.seen()
		assert.Equal(t, []string{"ann", "bob", "cy", "eve"}, read)
		assert.Equal(t, 2, lists)

		stop()
		synctest.Wait()
	})
}

func TestStoredReleasesComeFromTheHistoryOnceItIsOpen(t *testing.T) {
	ctx := context.Background()
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	store := releaseStore{prefs}
	before := historyStore.Swap(nil)
	t.Cleanup(func() { historyStore.Store(before) })

	require.NoError(t, store.SeenReleases(ctx, "yt", "ann", nil))
	checks, err := store.ReleaseChecks(ctx, "yt")
	require.NoError(t, err)
	assert.Empty(t, checks)

	s, err := history.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	defer s.Close()
	historyStore.Store(s)
	require.NoError(t, store.SeenReleases(ctx, "yt", "ann", nil))
	checks, err = store.ReleaseChecks(ctx, "yt")
	require.NoError(t, err)
	assert.Contains(t, checks, "ann")

	assert.Zero(t, store.StaleAfter(), "the checks keep them current")
	_, err = prefs.Set(map[string]any{"checkNewReleases": false})
	require.NoError(t, err)
	assert.Equal(t, 2*time.Hour, store.StaleAfter(), "without them Home does, as often as it rebuilds")
}

func TestNoReleaseChecksOnAMeteredConnectionOrWithTheSettingOff(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		prefs, err := settings.Open(t.TempDir())
		require.NoError(t, err)
		_, err = prefs.Confirm()
		require.NoError(t, err)
		s, err := history.Open(context.Background(), filepath.Join(dir, "history.db"))
		require.NoError(t, err)
		defer s.Close()
		f := &followFeed{follows: []string{"ann"}}
		var metered atomic.Bool
		metered.Store(true)
		checker := newReleaseChecker(s, func(context.Context) ([]source.Source, error) { return []source.Source{f}, nil }, prefs, metered.Load)
		stop := runReleaseChecks(context.Background(), ipc.NewBus(), checker, func(context.Context, func(bool)) bool { return true })
		defer stop()

		time.Sleep(time.Hour)
		_, err = prefs.Set(map[string]any{"checkNewReleases": false})
		require.NoError(t, err)
		metered.Store(false)
		checker.Wake()
		time.Sleep(time.Hour)
		lists, _ := f.seen()
		assert.Zero(t, lists)

		_, err = prefs.Set(map[string]any{"checkNewReleases": true})
		require.NoError(t, err)
		checker.Wake()
		time.Sleep(time.Hour)
		_, read := f.seen()
		assert.Equal(t, []string{"ann"}, read)
	})
}

// slowFeed is in the middle of reading its list until it is called off, and
// takes a moment to give up.
type slowFeed struct {
	*followFeed
	ended atomic.Bool
}

func (f *slowFeed) FollowedArtists(ctx context.Context) ([]source.Artist, error) {
	<-ctx.Done()
	time.Sleep(time.Second)
	f.ended.Store(true)
	return nil, ctx.Err()
}

func TestStoppingWaitsForTheCheckInFlight(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, err := history.Open(context.Background(), filepath.Join(dir, "history.db"))
		require.NoError(t, err)
		defer s.Close()
		f := &slowFeed{followFeed: &followFeed{}}
		checker := history.NewChecker(s, func(context.Context) ([]source.Source, error) { return []source.Source{f}, nil }, func() bool { return false })
		stop := runReleaseChecks(context.Background(), ipc.NewBus(), checker, func(context.Context, func(bool)) bool { return true })
		time.Sleep(3 * time.Minute)

		stop()
		assert.True(t, f.ended.Load(), "nothing still runs when the history closes")
	})
}

func TestNoReleaseCheckBeforeTheServicesAreConfirmed(t *testing.T) {
	// Within the first minute and long after it.
	for _, after := range []time.Duration{10 * time.Second, time.Hour} {
		t.Run(after.String(), func(t *testing.T) { confirmAfter(t, after) })
	}
}

func confirmAfter(t *testing.T, after time.Duration) {
	dir := t.TempDir()
	prefsDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		prefs, err := settings.Open(prefsDir)
		require.NoError(t, err)
		s, err := history.Open(context.Background(), filepath.Join(dir, "history.db"))
		require.NoError(t, err)
		defer s.Close()
		f := &followFeed{follows: []string{"ann"}}
		checker := newReleaseChecker(s, func(context.Context) ([]source.Source, error) { return []source.Source{f}, nil }, prefs, func() bool { return false })
		bus := ipc.NewBus()
		stop := runReleaseChecks(context.Background(), bus, checker, func(context.Context, func(bool)) bool { return true })
		defer stop()

		time.Sleep(after)
		lists, _ := f.seen()
		assert.Zero(t, lists)

		_, err = prefs.Confirm()
		require.NoError(t, err)
		bus.Publish(ipc.TopicSettings, prefs.Get())
		time.Sleep(10 * time.Second)
		lists, _ = f.seen()
		assert.Equal(t, 1, lists, "at once")
	})
}
