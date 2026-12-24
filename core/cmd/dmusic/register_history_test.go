package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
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
