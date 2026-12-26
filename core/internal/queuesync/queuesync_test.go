package queuesync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

type store struct {
	mu    sync.Mutex
	queue source.SavedQueue
	saves int
	fail  error
	// lost saves and then fails, as when the answer doesn't arrive.
	lost bool
	// held makes a save wait until it is closed.
	held chan struct{}
}

func (s *store) SavedQueue(context.Context) (source.SavedQueue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queue, s.fail
}

func (s *store) SaveQueue(_ context.Context, ids []string, current int, pos time.Duration) error {
	if s.held != nil {
		<-s.held
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	if s.fail != nil {
		return s.fail
	}
	s.queue = source.SavedQueue{Tracks: tracks("srv", ids...), Current: current, Position: pos, Changed: time.Now()}
	if s.lost {
		return errors.New("no answer")
	}
	return nil
}

func (s *store) read() (source.SavedQueue, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queue, s.saves
}

func tracks(lib string, ids ...string) []source.Track {
	out := make([]source.Track, len(ids))
	for i, id := range ids {
		out[i] = source.Track{Library: lib, ID: id, Title: "Title " + id, Artist: "Artist"}
	}
	return out
}

type played struct {
	tracks   []source.Track
	index    int
	position float64
}

type fakePlayer struct{ played []played }

func (p *fakePlayer) PlayFrom(_ context.Context, t []source.Track, i int, pos float64, _ player.Origin) error {
	p.played = append(p.played, played{t, i, pos})
	return nil
}

func newSync(t *testing.T, s *store, path string) (*Sync, *fakePlayer) {
	t.Helper()
	p := &fakePlayer{}
	return New(Config{Player: p, Path: path, Libraries: func() []library.QueueLibrary {
		return []library.QueueLibrary{{ID: "srv", Name: "Home", Store: s}}
	}}), p
}

// run runs q until the test ends, and waits for it: it writes into the test's
// folder, which is removed next.
func run(t *testing.T, q *Sync) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run(t.Context())
	}()
	t.Cleanup(func() { <-done })
}

// play tells the sync that the queue is at index, state and position seconds.
func play(q *Sync, state player.State, list []source.Track, index int, position float64) {
	items := make([]player.Item, len(list))
	for i, t := range list {
		items[i] = player.Item{UID: uint64(i + 1), Track: t}
	}
	q.Queue(player.QueueSnapshot{Index: index, Items: items})
	q.Status(player.Status{State: state, Index: index, Track: &list[index], Position: position})
}

func TestTheQueueIsSavedOnceSomethingPlayed(t *testing.T) {
	s := &store{}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	list := append(tracks("local", "x"), tracks("srv", "a", "b")...)

	// a queue restored after a start must not replace the server's
	play(q, player.StateStopped, list, 2, 30)
	q.Flush(t.Context())
	_, saves := s.read()
	assert.Zero(t, saves)

	play(q, player.StatePlaying, list, 2, 30)
	q.Flush(t.Context())
	got, saves := s.read()
	require.Equal(t, 1, saves)
	assert.Equal(t, []source.Track{tracks("srv", "a", "b")[0], tracks("srv", "a", "b")[1]}, got.Tracks, "the server's own tracks only")
	assert.Equal(t, 1, got.Current)
	assert.InDelta(t, 30, got.Position.Seconds(), 1)

	q.Flush(t.Context())
	_, saves = s.read()
	assert.Equal(t, 1, saves, "nothing changed")

	play(q, player.StatePaused, list, 2, 75)
	q.Flush(t.Context())
	got, _ = s.read()
	assert.InDelta(t, 75, got.Position.Seconds(), 1)

	// a seek sends only the position, and a stop keeps the place
	q.Position(player.Position{Position: 120})
	q.Status(player.Status{State: player.StateStopped, Index: 2, Track: &list[2]})
	q.Flush(t.Context())
	got, _ = s.read()
	assert.InDelta(t, 120, got.Position.Seconds(), 1)

	// a track of another library has no place in this server's queue
	play(q, player.StatePlaying, list, 0, 3)
	q.Flush(t.Context())
	_, saves = s.read()
	assert.Equal(t, 3, saves)
}

func TestRunSavesAfterAChangeAndWhilePlaying(t *testing.T) {
	s := &store{}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	q.settle, q.every = 10*time.Millisecond, 30*time.Millisecond
	run(t, q)
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	require.Eventually(t, func() bool { _, n := s.read(); return n >= 3 }, 5*time.Second, 5*time.Millisecond)
}

func TestAnotherDevicesQueueIsOfferedAndTaken(t *testing.T) {
	list := tracks("srv", "a", "b", "c")
	other := func(current int, pos time.Duration, changed time.Time) source.SavedQueue {
		return source.SavedQueue{Tracks: list, Current: current, Position: pos, Changed: changed}
	}
	path := filepath.Join(t.TempDir(), "q.json")
	s := &store{}
	q, _ := newSync(t, s, path)
	offer, err := q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer, "nothing saved")

	play(q, player.StatePlaying, list, 0, 10)
	q.Flush(t.Context())
	q, p := newSync(t, s, path)
	offer, err = q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer, "what this device saved itself, also after a restart")

	s.queue = other(2, 42*time.Second, time.Now().Add(time.Minute))
	offer, err = q.Offer(t.Context())
	require.NoError(t, err)
	require.NotNil(t, offer)
	assert.Equal(t, &Offer{Library: "srv", LibraryName: "Home", Track: list[2], Index: 2, Count: 3, Position: 42}, offer)
	assert.Empty(t, p.played, "an offer plays nothing")

	require.NoError(t, q.Take(t.Context(), "srv"))
	assert.Equal(t, []played{{list, 2, 42}}, p.played)
	offer, err = q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer, "taken")

	s.queue = other(1, time.Second, time.Now().Add(-time.Hour))
	offer, err = q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer, "older than what played here")

	assert.Error(t, q.Take(t.Context(), "nope"))
}

func TestAServerThatFailsOffersNothing(t *testing.T) {
	s := &store{fail: errors.New("down")}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	offer, err := q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer)
	assert.Error(t, q.Take(t.Context(), "srv"))
}

func TestOwnQueueIsNotOfferedWhenTheAnswerWasLost(t *testing.T) {
	s := &store{}
	path := filepath.Join(t.TempDir(), "q.json")
	q, _ := newSync(t, s, path)
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	q.Flush(t.Context())
	s.lost = true
	play(q, player.StatePaused, tracks("srv", "a"), 0, 80)
	q.Flush(t.Context())
	offer, err := q.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer)
	// also after a restart
	again, _ := newSync(t, s, path)
	offer, err = again.Offer(t.Context())
	require.NoError(t, err)
	assert.Nil(t, offer)
}

func TestQuittingWhilePlayingSavesWhereItIs(t *testing.T) {
	s := &store{}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	q.Flush(t.Context())
	q.Close(t.Context())
	_, saves := s.read()
	assert.Equal(t, 2, saves)
}

func TestNoPeriodicSaveOnAMeteredConnection(t *testing.T) {
	s := &store{}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	q.cfg.Metered = func() bool { return true }
	q.settle, q.every = 10*time.Millisecond, 20*time.Millisecond
	run(t, q)
	saves := func() int { _, n := s.read(); return n }
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	require.Eventually(t, func() bool { return saves() == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Never(t, func() bool { return saves() > 1 }, 200*time.Millisecond, 10*time.Millisecond)
	play(q, player.StatePaused, tracks("srv", "a"), 0, 2)
	require.Eventually(t, func() bool { return saves() == 2 }, 5*time.Second, 5*time.Millisecond)
}

func TestASlowSaveHoldsNobodyWhoGivesUp(t *testing.T) {
	s := &store{held: make(chan struct{})}
	q, _ := newSync(t, s, filepath.Join(t.TempDir(), "q.json"))
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	first := make(chan struct{})
	go func() {
		defer close(first)
		q.Flush(context.Background())
	}()
	require.Eventually(t, func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		return q.due.IsZero()
	}, 5*time.Second, time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Close(ctx)
	}()
	select {
	case <-done:
		assert.Less(t, time.Since(start), 2*time.Second)
	case <-time.After(3 * time.Second):
		t.Error("closing waits for another save")
	}
	close(s.held)
	<-first
	<-done
}

func TestARemovedLibraryIsForgotten(t *testing.T) {
	s := &store{}
	path := filepath.Join(t.TempDir(), "q.json")
	q, _ := newSync(t, s, path)
	play(q, player.StatePlaying, tracks("srv", "a"), 0, 1)
	q.Flush(t.Context())
	q.Forget("srv")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "srv")
}
