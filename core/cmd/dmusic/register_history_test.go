package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// What the player published as the daemon shut down is stored before the
// history closes, and a play is announced when it counts.
func TestTheRunningListenIsStoredAtShutdown(t *testing.T) {
	ctx := context.Background()
	s, err := history.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	defer s.Close()
	bus := ipc.NewBus()
	announced := 0
	stopCounting := bus.Keep(func(string, any) { announced++ }, history.Topic)
	stop := recordListening(bus, s)

	track := source.Track{Library: "l", ID: "a", Duration: 100}
	listen := player.Listen{Seq: 1, Track: track, Start: time.Now().Add(-time.Minute).Unix(), Heard: 50, Counted: true}
	bus.Publish(player.TopicListen, listen)
	listen.Heard, listen.End = 70, player.EndQuit
	bus.Publish(player.TopicListen, listen)
	stop()
	stopCounting()

	plays, err := s.List(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, plays, 1)
	stats, err := s.Stats(ctx, 366)
	require.NoError(t, err)
	assert.Equal(t, 1, announced)
	assert.Equal(t, int64(70), stats.Listened, "completed by the listen's end")
}

// Playlist edits by hand reach the history.
func TestPlaylistEditsAreStored(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := history.Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	bus := ipc.NewBus()
	stop := recordListening(bus, s)
	bus.Publish(ipc.TopicReaction, ipc.PlaylistChange{Added: true, Tracks: []source.Ref{{Library: "l", ID: "a"}}, Told: time.Now()})
	bus.Publish(player.TopicTurnedDown, player.TurnedDown{Track: source.Track{Library: "l", ID: "b"}, Told: time.Now()})
	stop()

	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	var n int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM reactions WHERE what = 'playlist' AND value = 1 AND id = 'a'").Scan(&n))
	assert.Equal(t, 1, n)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM suggestions WHERE shelf = 'autoplay' AND rejected = 1 AND id = 'b'").Scan(&n))
	assert.Equal(t, 1, n, "a turned down autoplay pick")
}

// A failed write is tried again, a bounded number of times, and only once
// when the daemon shuts down.
func TestAFailedWriteIsTriedAgain(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
		stopping bool
		tries    int
		failed   bool
		takes    time.Duration
	}{
		{name: "it works the third time", failures: 2, tries: 3, takes: 2 * recordPause},
		{name: "it never works", failures: 100, tries: recordTries, failed: true, takes: (recordTries - 1) * recordPause},
		{name: "shutting down", failures: 100, stopping: true, tries: 1, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stopping := make(chan struct{})
				if tc.stopping {
					close(stopping)
				}
				tries, start := 0, time.Now()
				err := retry(context.Background(), stopping, func(context.Context) error {
					if tries++; tries <= tc.failures {
						return errors.New("locked")
					}
					return nil
				})
				assert.Equal(t, tc.tries, tries)
				assert.Equal(t, tc.failed, err != nil)
				assert.Equal(t, tc.takes, time.Since(start))
			})
		})
	}
}

// A listen that can't be written is written once it can.
func TestAListenOutlastsAStuckHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := history.Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	defer db.Close()
	pause := recordPause
	recordPause = 200 * time.Millisecond
	defer func() { recordPause = pause }()
	bus := ipc.NewBus()
	stop := recordListening(bus, s)
	defer stop()

	_, err = db.ExecContext(ctx, "ALTER TABLE listens RENAME TO away")
	require.NoError(t, err)
	bus.Publish(player.TopicListen, player.Listen{Seq: 1, Track: source.Track{Library: "l", ID: "a"}, Start: 1_800_000_000, Heard: 50, Counted: true, End: player.EndNext})
	time.Sleep(recordPause / 2)
	_, err = db.ExecContext(ctx, "ALTER TABLE away RENAME TO listens")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		plays, err := s.List(ctx, 10, 0)
		return err == nil && len(plays) == 1
	}, testenv.Wait, 10*time.Millisecond)
}

// A history that stays locked holds up the shutdown for one deadline, however
// much is pending.
func TestAStuckHistoryDoesNotHoldUpTheShutdown(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := history.Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	defer db.Close()
	lock, err := db.Conn(ctx)
	require.NoError(t, err)
	defer lock.Close()
	_, err = lock.ExecContext(ctx, "BEGIN IMMEDIATE")
	require.NoError(t, err)

	bus := ipc.NewBus()
	stop := recordListening(bus, s)
	for i := range 4 {
		bus.Publish(player.TopicListen, player.Listen{Seq: uint64(i + 1), Track: source.Track{Library: "l", ID: "a"}, Start: 1_800_000_000, Heard: 50, End: player.EndNext})
	}
	// the second write then starts just before the deadline of the shutdown
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	stop()
	assert.Less(t, time.Since(start), 7*time.Second, "quitDaemon waits 10 s")
	_, err = lock.ExecContext(ctx, "ROLLBACK")
	require.NoError(t, err)
}

// A play told before the history was deleted is neither stored nor announced.
func TestADroppedListenIsNotAnnounced(t *testing.T) {
	ctx := context.Background()
	s, err := history.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	defer s.Close()
	bus := ipc.NewBus()
	announced := 0
	stopCounting := bus.Keep(func(string, any) { announced++ }, history.Topic)
	told := time.Now()
	require.NoError(t, s.Clear(ctx))

	stop := recordListening(bus, s)
	bus.Publish(player.TopicListen, player.Listen{Seq: 1, Track: source.Track{Library: "l", ID: "a"}, Start: told.Unix(), Heard: 50, Counted: true, Told: told})
	stop()
	stopCounting()
	assert.Zero(t, announced)
}
